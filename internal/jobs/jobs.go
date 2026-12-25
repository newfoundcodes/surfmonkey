// Package jobs implements an in-memory asynchronous job queue with worker
// pools, result retention and webhook callbacks.
package jobs

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/outbound"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/newfoundcodes/surfmonkey/internal/telemetry"
)

// Status of a job.
type Status string

// Job statuses.
const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCanceled  Status = "canceled"
)

// ErrorInfo describes a failure.
type ErrorInfo struct {
	Code    string `json:"code" doc:"Machine readable error code."`
	Message string `json:"message" doc:"Human readable message."`
	Details any    `json:"details,omitempty" doc:"Additional details."`
}

// Result is what a runner produces.
type Result struct {
	// JSON is a structured result.
	JSON json.RawMessage
	// Data is a binary result (screenshot, pdf, ...).
	Data        []byte
	ContentType string
	Extension   string
}

// Job is a unit of asynchronous work.
type Job struct {
	ID          string            `json:"id" doc:"Job id." example:"job_1a2b3c4d5e6f"`
	Type        string            `json:"type" doc:"Operation type (screenshot, pdf, content, automate, ...)." example:"screenshot"`
	Status      Status            `json:"status" doc:"Current status." enum:"queued,running,succeeded,failed,canceled"`
	Request     json.RawMessage   `json:"request,omitempty" doc:"Original request payload."`
	Result      json.RawMessage   `json:"result,omitempty" doc:"Structured result when the job produced JSON."`
	ResultType  string            `json:"resultContentType,omitempty" doc:"Content type of the binary result available at /result."`
	ResultSize  int               `json:"resultSize,omitempty" doc:"Size of the result in bytes."`
	Error       *ErrorInfo        `json:"error,omitempty" doc:"Failure details."`
	CallbackURL string            `json:"callbackUrl,omitempty" doc:"Webhook notified on completion."`
	Callback    *CallbackState    `json:"callback,omitempty" doc:"Webhook delivery state."`
	Metadata    map[string]string `json:"metadata,omitempty" doc:"Client supplied metadata."`
	Priority    int               `json:"priority,omitempty" doc:"Higher runs first."`
	NotBefore   *time.Time        `json:"notBefore,omitempty" doc:"Earliest start time."`
	Deadline    *time.Time        `json:"deadline,omitempty" doc:"The job fails with deadline_exceeded if it has not finished by then."`
	CreatedAt   time.Time         `json:"createdAt" doc:"Submission time."`
	StartedAt   *time.Time        `json:"startedAt,omitempty" doc:"Start time."`
	FinishedAt  *time.Time        `json:"finishedAt,omitempty" doc:"Completion time."`
	ExpiresAt   *time.Time        `json:"expiresAt,omitempty" doc:"When the job and its result are purged."`
	DurationMs  int64             `json:"durationMs,omitempty" doc:"Run time."`
	Attempt     int               `json:"attempt,omitempty" doc:"Execution attempt."`
	ResultURL   string            `json:"resultUrl,omitempty" doc:"Direct download link for the binary result when the result store can issue one (pre-signed object URL)."`
	ResultStore string            `json:"resultStore,omitempty" doc:"Backend holding the binary result (memory, dir, s3)."`
	// ResultExpired marks a succeeded job whose binary result is gone: it
	// lived in the memory result store of a process that has since restarted.
	ResultExpired bool `json:"resultExpired,omitempty" doc:"The binary result is no longer available (it was kept in memory by a server process that has restarted)."`
	// Interruptions counts how often a restart caught the job running; such
	// jobs are put back on the queue up to a small limit.
	Interruptions int `json:"interruptions,omitempty" doc:"How many times a server restart interrupted the job while it was running."`
	// Owner is the tenant that submitted the job; tenants only see their own.
	Owner string `json:"owner,omitempty" doc:"Tenant that submitted the job (security.tenants); absent for plain API keys."`
	// Node names the instance that accepted the job (server.nodeName); with
	// the memory result store the result can only be downloaded there.
	Node string `json:"node,omitempty" doc:"Instance that accepted the job (server.nodeName); the Surfmonkey-Node header carries the same value."`
	// Traceparent is the W3C trace context of the request that submitted
	// the job; the run and the webhook join that trace.
	Traceparent string `json:"traceparent,omitempty" doc:"W3C trace context of the submitting request; the job's run and its webhook delivery continue this trace."`

	cancel         context.CancelFunc
	interrupt      context.CancelFunc // stops the run and puts the job back on the queue
	extension      string
	callbackSecret string
	resultRef      string
	version        int64
}

// Hooks are observation points for metrics; every function may be nil.
// Started and Finished run with the queue lock held and must not call back
// into the queue.
type Hooks struct {
	// Started is called when a job leaves the queue; queued is how long it
	// waited.
	Started func(job *Job, queued time.Duration)
	// Finished is called when a job reaches a final state with its run time.
	Finished func(job *Job, ran time.Duration)
	// Webhook is called after each delivery attempt: outcome is delivered,
	// failed (will be retried) or gave_up.
	Webhook func(job *Job, attempt int, outcome string, took time.Duration)
}

// SetHooks installs observation hooks (metrics).
func (q *Queue) SetHooks(h Hooks) { q.hooks.Store(&h) }

func (q *Queue) hook() Hooks {
	if h := q.hooks.Load(); h != nil {
		return *h
	}
	return Hooks{}
}

// errInterrupted is the cancellation cause of a run that must be handed back
// to the queue (node shutdown in a cluster) rather than reported as canceled.
var errInterrupted = errors.New("job interrupted; requeued")

// CallbackState records webhook delivery.
type CallbackState struct {
	Attempts   int        `json:"attempts" doc:"Delivery attempts."`
	Delivered  bool       `json:"delivered" doc:"Webhook accepted the notification."`
	LastStatus int        `json:"lastStatus,omitempty" doc:"Last HTTP status."`
	LastError  string     `json:"lastError,omitempty" doc:"Last error."`
	LastAt     *time.Time `json:"lastAt,omitempty" doc:"Last attempt time."`
}

// Runner executes a job type.
type Runner func(ctx context.Context, job *Job) (*Result, error)

// CallbackChecker validates callback URLs.
type CallbackChecker func(ctx context.Context, url string) error

// Queue schedules jobs.
type Queue struct {
	cfg       config.JobsConfig
	node      string
	log       *slog.Logger
	runners   map[string]Runner
	check     CallbackChecker
	hooks     atomic.Pointer[Hooks]
	client    *http.Client
	userAgent string
	store     ResultStore
	presign   time.Duration

	mu      sync.RWMutex
	jobs    map[string]*Job
	pending []*Job
	wake    chan struct{}
	stop    chan struct{}
	wg      sync.WaitGroup
	running int
	stats   Stats
	started bool

	// lastCreated is the creation time of the newest job this process submitted.
	lastCreated time.Time

	persist       Store
	persistErrors atomic.Int64
	recovered     Recovered
	gate          func() error
	gateHeld      atomic.Bool
}

// Stats are queue counters.
type Stats struct {
	Submitted int64 `json:"submitted" doc:"Jobs submitted since start."`
	Succeeded int64 `json:"succeeded" doc:"Jobs that succeeded."`
	Failed    int64 `json:"failed" doc:"Jobs that failed."`
	Canceled  int64 `json:"canceled" doc:"Jobs canceled."`
	Queued    int   `json:"queued" doc:"Jobs waiting."`
	Running   int   `json:"running" doc:"Jobs executing."`
	Retained  int   `json:"retained" doc:"Jobs kept in memory."`
	Workers   int   `json:"workers" doc:"Worker goroutines."`
	Paused    bool  `json:"paused,omitempty" doc:"Workers are waiting because a resource guard is tripped; queued jobs start when it clears."`
	// Store and recovery describe persistence.
	Store         string     `json:"store,omitempty" doc:"Persistence backend of the job records (memory, sqlite)."`
	PersistErrors int64      `json:"persistErrors,omitempty" doc:"Writes to the persistence backend that failed since start."`
	Recovered     *Recovered `json:"recovered,omitempty" doc:"What was rebuilt from the persistence backend at start."`
	// Cluster describes the shared queue when jobs.queue.backend is redis.
	Cluster *ClusterStats `json:"cluster,omitempty" doc:"State of the shared Redis queue (jobs.queue.backend redis)."`
}

// New creates a queue.
func New(cfg config.JobsConfig, log *slog.Logger, check CallbackChecker, userAgent string) *Queue {
	if log == nil {
		log = slog.Default()
	}
	q := &Queue{
		cfg:       cfg,
		log:       log.With("component", "jobs"),
		runners:   map[string]Runner{},
		check:     check,
		userAgent: userAgent,
		store:     NewMemoryStore(),
		persist:   NewMemoryJobStore(),
		presign:   time.Hour,
		jobs:      map[string]*Job{},
		wake:      make(chan struct{}, 1),
		stop:      make(chan struct{}),
	}
	// A queue that was not given the connections of the server keeps its own.
	q.SetTransport(outbound.New(outbound.Options{}).Open())
	return q
}

// maxCallbackRedirects is how many redirects a delivery follows.
const maxCallbackRedirects = 10

// SetTransport sets what carries the webhooks. The server gives the queue the connections it shares with the
// fetches of PDF templates (see outbound.Pool). Call it before Start.
func (q *Queue) SetTransport(rt http.RoundTripper) {
	client := &http.Client{Timeout: q.cfg.CallbackTimeout.Std(), Transport: rt, CheckRedirect: q.checkRedirect}
	q.mu.Lock()
	q.client = client
	q.mu.Unlock()
}

// checkRedirect holds every hop of a delivery to what the target of the callback was held to when the job was
// submitted: a receiver that answers with a redirect to a host that is not allowed does not lead the delivery there.
func (q *Queue) checkRedirect(next *http.Request, via []*http.Request) error {
	if len(via) > maxCallbackRedirects {
		return fmt.Errorf("callback redirected more than %d times", maxCallbackRedirects)
	}
	if q.check != nil {
		if err := q.check(next.Context(), next.URL.String()); err != nil {
			return fmt.Errorf("callback redirect rejected: %w", err)
		}
	}
	return nil
}

// SetResultStore replaces the in-memory result store. presign is the
// lifetime of download links for stores that can issue them.
func (q *Queue) SetResultStore(store ResultStore, presign time.Duration) {
	if store == nil {
		return
	}
	q.mu.Lock()
	q.store = store
	if presign > 0 {
		q.presign = presign
	}
	q.mu.Unlock()
}

// ResultStoreName reports the active backend.
func (q *Queue) ResultStoreName() string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	return q.store.Name()
}

// SetNode records the instance name stamped on new jobs.
func (q *Queue) SetNode(name string) {
	q.mu.Lock()
	q.node = name
	q.mu.Unlock()
}

// SetGate installs a check consulted before a job is started. While it
// returns an error the workers wait (jobs stay queued) and Stats reports the
// reason as GateReason; it is how resource guards pause the queue.
func (q *Queue) SetGate(gate func() error) {
	q.mu.Lock()
	q.gate = gate
	q.mu.Unlock()
}

// Register adds a runner for a job type.
func (q *Queue) Register(typ string, r Runner) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.runners[typ] = r
}

// Types lists registered job types.
func (q *Queue) Types() []string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	out := make([]string, 0, len(q.runners))
	for t := range q.runners {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// Start restores persisted jobs and launches the workers.
func (q *Queue) Start() {
	q.mu.Lock()
	if q.started {
		q.mu.Unlock()
		return
	}
	q.started = true
	workers := q.cfg.Workers
	if workers <= 0 {
		workers = 1
	}
	q.mu.Unlock()
	rctx, rcancel := context.WithTimeout(context.Background(), time.Minute)
	rec, err := q.recover(rctx)
	rcancel()
	if err != nil {
		q.log.Error("could not restore persisted jobs; continuing with an empty queue", "error", err)
	}
	q.mu.Lock()
	q.recovered = rec
	q.mu.Unlock()
	for i := 0; i < workers; i++ {
		q.wg.Add(1)
		go q.worker()
	}
	q.wg.Add(1)
	go q.janitor()
}

// Stop cancels running jobs and waits for the workers.
func (q *Queue) Stop(ctx context.Context) {
	q.mu.Lock()
	if !q.started {
		q.mu.Unlock()
		return
	}
	select {
	case <-q.stop:
	default:
		close(q.stop)
	}
	for _, j := range q.jobs {
		if j.cancel != nil {
			j.cancel()
		}
	}
	q.mu.Unlock()
	done := make(chan struct{})
	go func() { q.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// SubmitOptions configure a submission.
type SubmitOptions struct {
	Type           string
	Request        json.RawMessage
	CallbackURL    string
	CallbackSecret string
	Metadata       map[string]string
	Priority       int
	NotBefore      *time.Time
	Deadline       *time.Time
	Owner          string
	Traceparent    string
}

// Submit enqueues a job.
func (q *Queue) Submit(ctx context.Context, o SubmitOptions) (*Job, error) {
	q.mu.RLock()
	queued := len(q.pending)
	q.mu.RUnlock()
	if q.cfg.QueueSize > 0 && queued >= q.cfg.QueueSize {
		return nil, ErrQueueFull
	}
	job, err := q.prepare(ctx, o)
	if err != nil {
		return nil, err
	}
	q.mu.Lock()
	q.jobs[job.ID] = job
	q.pending = append(q.pending, job)
	sort.SliceStable(q.pending, func(i, j int) bool { return q.pending[i].Priority > q.pending[j].Priority })
	q.stats.Submitted++
	// Snapshot while holding the lock: a worker may pick the job up as soon as
	// it is woken, and callers must never observe the live record.
	out := job.snapshot()
	rec := q.record(job)
	q.mu.Unlock()
	// Persist before waking a worker so a job that was acknowledged exists
	// after a restart even if the process dies right away.
	q.save(rec)
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return out, nil
}

// prepare validates a submission and builds the queued job document.
func (q *Queue) prepare(ctx context.Context, o SubmitOptions) (*Job, error) {
	q.mu.RLock()
	_, ok := q.runners[o.Type]
	q.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown job type %q", o.Type)
	}
	if o.CallbackURL != "" && q.check != nil {
		if err := q.check(ctx, o.CallbackURL); err != nil {
			return nil, fmt.Errorf("callback url rejected: %w", err)
		}
	}
	now := time.Now()
	if o.NotBefore != nil {
		if max := q.cfg.MaxDelay.Std(); max > 0 && o.NotBefore.Sub(now) > max {
			return nil, fmt.Errorf("notBefore is more than %s in the future", max)
		}
		if !o.NotBefore.After(now) {
			o.NotBefore = nil
		}
	}
	if o.Deadline != nil {
		if !o.Deadline.After(now) {
			return nil, errors.New("deadline is in the past")
		}
		if o.NotBefore != nil && !o.Deadline.After(*o.NotBefore) {
			return nil, errors.New("deadline must be after notBefore")
		}
	}
	return &Job{ID: "job_" + randomID(12), Type: o.Type, Status: StatusQueued, Request: o.Request, CallbackURL: o.CallbackURL, Metadata: o.Metadata, Priority: o.Priority, NotBefore: o.NotBefore, Deadline: o.Deadline, CreatedAt: q.created(now), Owner: o.Owner, Node: q.node, Traceparent: o.Traceparent, callbackSecret: o.CallbackSecret}, nil
}

// created returns the creation time of a new job. The clock of Windows steps in milliseconds, so jobs submitted
// back to back can read the same time; keeping the times apart makes "newest first" the order of submission.
func (q *Queue) created(now time.Time) time.Time {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !now.After(q.lastCreated) {
		now = q.lastCreated.Add(time.Nanosecond)
	}
	q.lastCreated = now
	return now
}

// ErrQueueFull is returned when the queue is at capacity.
var ErrQueueFull = errors.New("job queue is full")

// ErrNotFound is returned for unknown jobs.
var ErrNotFound = errors.New("job not found")

// Get returns a job snapshot.
func (q *Queue) Get(id string) (*Job, error) {
	q.mu.RLock()
	defer q.mu.RUnlock()
	j, ok := q.jobs[id]
	if !ok {
		return nil, ErrNotFound
	}
	return j.snapshot(), nil
}

// Result returns the binary result of a job.
func (q *Queue) Result(ctx context.Context, id string) ([]byte, string, string, error) {
	q.mu.RLock()
	j, ok := q.jobs[id]
	if !ok {
		q.mu.RUnlock()
		return nil, "", "", ErrNotFound
	}
	if j.Status != StatusSucceeded {
		status := j.Status
		q.mu.RUnlock()
		return nil, "", "", fmt.Errorf("job is %s", status)
	}
	if j.ResultExpired {
		q.mu.RUnlock()
		return nil, "", "", ErrResultMissing
	}
	if j.resultRef == "" {
		res, ct, ext := j.Result, "application/json", "json"
		q.mu.RUnlock()
		return res, ct, ext, nil
	}
	ref, ct, ext, store := j.resultRef, j.ResultType, j.extension, q.store
	q.mu.RUnlock()
	data, storedType, err := store.Get(ctx, ref)
	if err != nil {
		return nil, "", "", fmt.Errorf("load result: %w", err)
	}
	if storedType != "" && ct == "" {
		ct = storedType
	}
	return data, ct, ext, nil
}

// ResultURL returns a direct download link when the store supports it.
func (q *Queue) ResultURL(ctx context.Context, id string) (string, bool) {
	q.mu.RLock()
	j, ok := q.jobs[id]
	if !ok || j.resultRef == "" {
		q.mu.RUnlock()
		return "", false
	}
	ref, store, ttl := j.resultRef, q.store, q.presign
	q.mu.RUnlock()
	return store.URL(ctx, ref, ttl)
}

// List returns job snapshots, newest first.
func (q *Queue) List(status Status, typ string, limit int) []*Job {
	q.mu.RLock()
	defer q.mu.RUnlock()
	out := make([]*Job, 0, len(q.jobs))
	for _, j := range q.jobs {
		if status != "" && j.Status != status {
			continue
		}
		if typ != "" && j.Type != typ {
			continue
		}
		out = append(out, j.snapshot())
	}
	sort.Slice(out, func(i, k int) bool { return out[i].CreatedAt.After(out[k].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Cancel stops a queued or running job.
func (q *Queue) Cancel(id string) (*Job, error) {
	q.mu.Lock()
	j, ok := q.jobs[id]
	if !ok {
		q.mu.Unlock()
		return nil, ErrNotFound
	}
	var rec *Record
	var canceledSnapshot *Job
	switch j.Status {
	case StatusQueued:
		for i, p := range q.pending {
			if p == j {
				q.pending = append(q.pending[:i], q.pending[i+1:]...)
				break
			}
		}
		j.finish(StatusCanceled, nil, &ErrorInfo{Code: "canceled", Message: "job canceled before it started"}, q.cfg.Retention.Std())
		q.stats.Canceled++
		rec = q.record(j)
		if j.CallbackURL != "" {
			canceledSnapshot = j.snapshot()
		}
	case StatusRunning:
		if j.cancel != nil {
			j.cancel()
		}
	default:
		status := j.Status
		q.mu.Unlock()
		return nil, fmt.Errorf("job is already %s", status)
	}
	out := j.snapshot()
	q.mu.Unlock()
	q.save(rec)
	if canceledSnapshot != nil {
		q.wg.Add(1)
		go func() {
			defer q.wg.Done()
			q.deliver(j, canceledSnapshot)
		}()
	}
	return out, nil
}

// Delete removes a finished job and its result.
func (q *Queue) Delete(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, ok := q.jobs[id]
	if !ok {
		return ErrNotFound
	}
	if j.Status == StatusRunning {
		return errors.New("cannot delete a running job; cancel it first")
	}
	for i, p := range q.pending {
		if p == j {
			q.pending = append(q.pending[:i], q.pending[i+1:]...)
			break
		}
	}
	delete(q.jobs, id)
	if j.resultRef != "" {
		go q.dropResult(j.resultRef)
	}
	go q.forget(id)
	return nil
}

// dropResult deletes a stored result, logging failures.
func (q *Queue) dropResult(ref string) {
	q.mu.RLock()
	store := q.store
	q.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := store.Delete(ctx, ref); err != nil {
		q.log.Warn("could not delete stored job result", "ref", ref, "error", err)
	}
}

// Stats returns queue counters.
func (q *Queue) Stats() Stats {
	q.mu.RLock()
	defer q.mu.RUnlock()
	s := q.stats
	s.Queued = len(q.pending)
	s.Running = q.running
	s.Retained = len(q.jobs)
	s.Workers = q.cfg.Workers
	s.Paused = q.gateHeld.Load()
	s.Store = "memory"
	if q.persist != nil {
		s.Store = q.persist.Name()
	}
	s.PersistErrors = q.persistErrors.Load()
	if q.recovered.Loaded > 0 {
		r := q.recovered
		s.Recovered = &r
	}
	return s
}

func (q *Queue) worker() {
	defer q.wg.Done()
	for {
		// A stopping queue starts no new work; what is queued stays queued
		// (and persisted) for the next process.
		select {
		case <-q.stop:
			return
		default:
		}
		job := q.next()
		if job == nil {
			select {
			case <-q.stop:
				return
			case <-q.wake:
				continue
			case <-time.After(500 * time.Millisecond):
				continue
			}
		}
		q.run(job)
	}
}

// next picks the first runnable job: highest priority whose notBefore has
// passed. Jobs whose deadline passed while queued fail without running.
func (q *Queue) next() *Job {
	select {
	case <-q.stop:
		return nil
	default:
	}
	q.mu.RLock()
	gate := q.gate
	q.mu.RUnlock()
	if gate != nil {
		if err := gate(); err != nil {
			if q.gateHeld.CompareAndSwap(false, true) {
				q.log.Warn("job workers paused", "reason", err)
			}
			return nil
		}
		if q.gateHeld.CompareAndSwap(true, false) {
			q.log.Info("job workers resumed")
		}
	}
	q.mu.Lock()
	now := time.Now()
	var expired []*Job
	var job *Job
	kept := q.pending[:0]
	for _, p := range q.pending {
		switch {
		case job == nil && p.Deadline != nil && !p.Deadline.After(now):
			expired = append(expired, p)
			continue
		case job == nil && (p.NotBefore == nil || !p.NotBefore.After(now)):
			job = p
			continue
		}
		kept = append(kept, p)
	}
	q.pending = kept
	var snapshots []*Job
	var records []*Record
	for _, e := range expired {
		e.finish(StatusFailed, nil, &ErrorInfo{Code: "deadline_exceeded", Message: "deadline passed before the job started"}, q.cfg.Retention.Std())
		q.stats.Failed++
		records = append(records, q.record(e))
		if e.CallbackURL != "" {
			snapshots = append(snapshots, e.snapshot())
		} else {
			snapshots = append(snapshots, nil)
		}
	}
	if job != nil {
		job.Status = StatusRunning
		job.StartedAt = &now
		job.Attempt++
		q.running++
		records = append(records, q.record(job))
		if h := q.hook().Started; h != nil {
			queued := now.Sub(job.CreatedAt)
			if job.NotBefore != nil && job.NotBefore.After(job.CreatedAt) {
				queued = now.Sub(*job.NotBefore)
			}
			h(job, queued)
		}
	}
	q.mu.Unlock()
	for _, r := range records {
		q.save(r)
	}
	for i, snap := range snapshots {
		if snap == nil {
			continue
		}
		q.wg.Add(1)
		go func(job, snap *Job) {
			defer q.wg.Done()
			q.deliver(job, snap)
		}(expired[i], snap)
	}
	return job
}

func (q *Queue) run(job *Job) {
	// The run is a consumer span of the trace that submitted the job.
	traceCtx := telemetry.ContextWithTraceparent(context.Background(), job.Traceparent)
	traceCtx, span := telemetry.StartKind(traceCtx, telemetry.ScopeJobs, "job.run", trace.SpanKindConsumer,
		attribute.String("surfmonkey.job", job.ID), attribute.String("surfmonkey.job.type", job.Type), attribute.Int("surfmonkey.job.attempt", job.Attempt+1))
	base, cancelCause := context.WithCancelCause(traceCtx)
	ctx := base
	if job.Deadline != nil {
		var dcancel context.CancelFunc
		ctx, dcancel = context.WithDeadline(ctx, *job.Deadline)
		defer dcancel()
	}
	q.mu.Lock()
	job.cancel = func() { cancelCause(nil) }
	job.interrupt = func() { cancelCause(errInterrupted) }
	runner := q.runners[job.Type]
	q.mu.Unlock()
	defer cancelCause(nil)

	var res *Result
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("job panicked: %v", r)
			}
		}()
		res, err = runner(ctx, job)
	}()
	if res != nil {
		span.SetAttributes(attribute.Int("surfmonkey.result_bytes", len(res.Data)))
	}
	telemetry.End(span, err)

	// Persist binary results before publishing the final state so a client
	// that sees "succeeded" can fetch them.
	var resultRef string
	if err == nil && res != nil && len(res.Data) > 0 {
		q.mu.RLock()
		store := q.store
		max := q.cfg.MaxResultBytes
		q.mu.RUnlock()
		if max > 0 && int64(len(res.Data)+len(res.JSON)) > max {
			err = &storeError{code: "result_too_large", msg: fmt.Sprintf("result exceeds %d bytes", max)}
		} else {
			sctx, scancel := context.WithTimeout(context.Background(), 2*time.Minute)
			ref, perr := store.Put(sctx, job.ID, res.Data, res.ContentType, res.Extension)
			scancel()
			if perr != nil {
				err = &storeError{code: "result_store_error", msg: perr.Error()}
			} else {
				resultRef = ref
			}
		}
	}

	q.mu.Lock()
	q.running--
	retention := q.cfg.Retention.Std()
	if err != nil && errors.Is(context.Cause(ctx), errInterrupted) {
		// Handed back to the queue (node shutdown): not an outcome.
		job.Status = StatusQueued
		job.StartedAt = nil
		job.Interruptions++
		job.cancel, job.interrupt = nil, nil
		if resultRef != "" {
			go q.dropResult(resultRef)
		}
		rec := q.record(job)
		q.mu.Unlock()
		q.save(rec)
		return
	}
	switch {
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) && err != nil:
		job.finish(StatusCanceled, nil, &ErrorInfo{Code: "canceled", Message: "job canceled"}, retention)
		q.stats.Canceled++
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && err != nil:
		job.finish(StatusFailed, nil, &ErrorInfo{Code: "deadline_exceeded", Message: "deadline passed while the job was running"}, retention)
		q.stats.Failed++
	case err != nil:
		job.finish(StatusFailed, nil, toErrorInfo(err), retention)
		q.stats.Failed++
	default:
		if res != nil && q.cfg.MaxResultBytes > 0 && int64(len(res.JSON)) > q.cfg.MaxResultBytes {
			job.finish(StatusFailed, nil, &ErrorInfo{Code: "result_too_large", Message: fmt.Sprintf("result exceeds %d bytes", q.cfg.MaxResultBytes)}, retention)
			q.stats.Failed++
		} else {
			job.finish(StatusSucceeded, res, nil, retention)
			job.resultRef = resultRef
			job.ResultStore = q.store.Name()
			if resultRef != "" {
				if u, ok := q.store.URL(context.Background(), resultRef, q.presign); ok {
					job.ResultURL = u
				}
			}
			q.stats.Succeeded++
		}
	}
	if h := q.hook().Finished; h != nil {
		h(job, time.Duration(job.DurationMs)*time.Millisecond)
	}
	snapshot := job.snapshot()
	rec := q.record(job)
	q.mu.Unlock()
	q.save(rec)
	if job.CallbackURL != "" {
		q.deliver(job, snapshot)
	}
}

// storeError reports a result that could not be kept.
type storeError struct {
	code, msg string
}

func (e *storeError) Error() string     { return e.msg }
func (e *storeError) ErrorCode() string { return e.code }
func (e *storeError) ErrorDetails() any { return nil }

// ErrorCoder lets runners surface structured errors.
type ErrorCoder interface {
	error
	ErrorCode() string
	ErrorDetails() any
}

func toErrorInfo(err error) *ErrorInfo {
	var ec ErrorCoder
	if errors.As(err, &ec) {
		return &ErrorInfo{Code: ec.ErrorCode(), Message: err.Error(), Details: ec.ErrorDetails()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &ErrorInfo{Code: "timeout", Message: err.Error()}
	}
	// An error that says nothing of itself is the unexpected failure that the API calls it everywhere else.
	return &ErrorInfo{Code: "internal_error", Message: err.Error()}
}

func (j *Job) finish(status Status, res *Result, errInfo *ErrorInfo, retention time.Duration) {
	now := time.Now()
	j.Status = status
	j.FinishedAt = &now
	if j.StartedAt != nil {
		j.DurationMs = now.Sub(*j.StartedAt).Milliseconds()
	}
	j.Error = errInfo
	j.interrupt = nil
	if res != nil {
		j.Result = res.JSON
		j.extension = res.Extension
		if len(res.Data) > 0 {
			j.ResultType = res.ContentType
			j.ResultSize = len(res.Data)
		} else {
			j.ResultSize = len(res.JSON)
		}
	}
	if retention > 0 {
		exp := now.Add(retention)
		j.ExpiresAt = &exp
	}
	j.cancel = nil
}

func (j *Job) snapshot() *Job {
	cp := *j
	cp.cancel = nil
	cp.interrupt = nil
	if j.Callback != nil {
		cb := *j.Callback
		cp.Callback = &cb
	}
	return &cp
}

// deliver posts the job to the callback URL with retries.
func (q *Queue) deliver(job *Job, snapshot *Job) { q.deliverFrom(job, snapshot, false) }

// deliverFrom posts the job to its callback URL, continuing the attempt
// numbering from the attempts already recorded (so a delivery replayed after
// a restart keeps unique Surfmonkey-Webhook-Id values and respects the retry
// budget). Attempts are written to the store as they happen.
func (q *Queue) deliverFrom(job *Job, snapshot *Job, replayed bool) {
	body, err := json.Marshal(snapshot)
	if err != nil {
		return
	}
	maxAttempts := q.cfg.CallbackRetries + 1
	if maxAttempts <= 0 {
		maxAttempts = 1
	}
	q.mu.RLock()
	done := 0
	if job.Callback != nil {
		done = job.Callback.Attempts
	}
	client := q.client
	q.mu.RUnlock()
	backoff := time.Second
	for i := done; i < maxAttempts; i++ {
		if i > done {
			select {
			case <-q.stop:
				return
			case <-time.After(backoff):
			}
			backoff *= 2
		}
		started := time.Now()
		req, err := http.NewRequest(http.MethodPost, job.CallbackURL, bytes.NewReader(body))
		if err != nil {
			q.recordCallback(job, i+1, 0, err, time.Since(started), replayed)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", q.userAgent)
		req.Header.Set("X-Surfmonkey-Job", job.ID)
		if job.Traceparent != "" {
			// The receiver can join the trace of the request that submitted
			// the job.
			telemetry.Inject(telemetry.ContextWithTraceparent(context.Background(), job.Traceparent), propagation.HeaderCarrier(req.Header))
		}
		req.Header.Set("X-Surfmonkey-Event", "job."+string(snapshot.Status))
		req.Header.Set("Surfmonkey-Webhook-Id", fmt.Sprintf("%s-%d", job.ID, i+1))
		if secret := firstNonEmpty(job.callbackSecret, q.cfg.WebhookSecret); secret != "" {
			ts := time.Now().Unix()
			req.Header.Set("Surfmonkey-Signature", Sign(secret, ts, body))
		}
		resp, err := client.Do(req) //nolint:bodyclose // outbound.Discard reads what is left of it and closes it
		if err != nil {
			q.recordCallback(job, i+1, 0, err, time.Since(started), replayed)
			q.webhookOutcome(job, i+1, i+1 >= maxAttempts, time.Since(started))
			continue
		}
		// What the receiver answers is of no use, but a connection is only kept when it was read to its end.
		outbound.Discard(resp.Body)
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			q.recordCallback(job, i+1, resp.StatusCode, nil, time.Since(started), replayed)
			if h := q.hook().Webhook; h != nil {
				h(job, i+1, "delivered", time.Since(started))
			}
			return
		}
		q.recordCallback(job, i+1, resp.StatusCode, fmt.Errorf("callback returned %d", resp.StatusCode), time.Since(started), replayed)
		q.webhookOutcome(job, i+1, i+1 >= maxAttempts, time.Since(started))
	}
}

// webhookOutcome reports a failed attempt: retried, or given up after the
// last one.
func (q *Queue) webhookOutcome(job *Job, attempt int, last bool, took time.Duration) {
	h := q.hook().Webhook
	if h == nil {
		return
	}
	outcome := "failed"
	if last {
		outcome = "gave_up"
	}
	h(job, attempt, outcome, took)
}

func (q *Queue) recordCallback(job *Job, attempt, status int, err error, took time.Duration, replayed bool) {
	q.mu.Lock()
	if job.Callback == nil {
		job.Callback = &CallbackState{}
	}
	now := time.Now()
	job.Callback.Attempts = attempt
	job.Callback.LastStatus = status
	job.Callback.LastAt = &now
	if err != nil {
		job.Callback.LastError = err.Error()
	} else {
		job.Callback.Delivered = true
		job.Callback.LastError = ""
	}
	rec := q.record(job)
	store := q.persist
	q.mu.Unlock()
	if err != nil {
		q.log.Warn("job callback failed", "job", job.ID, "url", job.CallbackURL, "attempt", attempt, "error", err)
	}
	q.save(rec)
	if store != nil {
		a := &Attempt{JobID: job.ID, Attempt: attempt, At: now, Status: status, DurationMs: took.Milliseconds(), Delivered: err == nil, Replayed: replayed}
		if err != nil {
			a.Error = err.Error()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if serr := store.RecordAttempt(ctx, a); serr != nil {
			q.persistErrors.Add(1)
			q.log.Warn("could not record webhook attempt", "job", job.ID, "error", serr)
		}
		cancel()
	}
}

// janitor purges expired jobs.
func (q *Queue) janitor() {
	defer q.wg.Done()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-q.stop:
			return
		case <-t.C:
			q.Purge(time.Now())
		}
	}
}

// Purge removes jobs whose retention expired and returns the count.
func (q *Queue) Purge(now time.Time) int {
	q.mu.Lock()
	n := 0
	var refs, ids []string
	for id, j := range q.jobs {
		if j.ExpiresAt != nil && now.After(*j.ExpiresAt) && j.Status != StatusRunning {
			delete(q.jobs, id)
			if j.resultRef != "" {
				refs = append(refs, j.resultRef)
			}
			ids = append(ids, id)
			n++
		}
	}
	q.mu.Unlock()
	for _, ref := range refs {
		go q.dropResult(ref)
	}
	for _, id := range ids {
		q.forget(id)
	}
	return n
}

func randomID(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())[:n]
	}
	return hex.EncodeToString(b)[:n]
}

// Sign builds the Surfmonkey-Signature header value for a webhook body:
// "t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<body>")>".
func Sign(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(mac.Sum(nil)))
}

// Verify checks a Surfmonkey-Signature header against body with secret,
// rejecting timestamps further than tolerance from now. It is what a
// receiver should run; the server uses it in tests.
func Verify(secret, header string, body []byte, now time.Time, tolerance time.Duration) error {
	var ts int64
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return errors.New("invalid timestamp")
			}
			ts = n
		case "v1":
			sigs = append(sigs, v)
		}
	}
	if ts == 0 || len(sigs) == 0 {
		return errors.New("signature header is incomplete")
	}
	if tolerance > 0 {
		d := now.Sub(time.Unix(ts, 0))
		if d < 0 {
			d = -d
		}
		if d > tolerance {
			return errors.New("timestamp outside tolerance")
		}
	}
	want := Sign(secret, ts, body)
	_, wantSig, _ := strings.Cut(want, ",v1=")
	for _, sig := range sigs {
		if hmac.Equal([]byte(sig), []byte(wantSig)) {
			return nil
		}
	}
	return errors.New("signature mismatch")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
