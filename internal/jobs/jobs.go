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
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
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

	data           []byte
	cancel         context.CancelFunc
	extension      string
	callbackSecret string
}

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
	log       *slog.Logger
	runners   map[string]Runner
	check     CallbackChecker
	client    *http.Client
	userAgent string

	mu      sync.RWMutex
	jobs    map[string]*Job
	pending []*Job
	wake    chan struct{}
	stop    chan struct{}
	wg      sync.WaitGroup
	running int
	stats   Stats
	started bool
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
}

// New creates a queue.
func New(cfg config.JobsConfig, log *slog.Logger, check CallbackChecker, userAgent string) *Queue {
	if log == nil {
		log = slog.Default()
	}
	return &Queue{
		cfg:       cfg,
		log:       log.With("component", "jobs"),
		runners:   map[string]Runner{},
		check:     check,
		client:    &http.Client{Timeout: cfg.CallbackTimeout.Std()},
		userAgent: userAgent,
		jobs:      map[string]*Job{},
		wake:      make(chan struct{}, 1),
		stop:      make(chan struct{}),
	}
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

// Start launches the workers.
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
}

// Submit enqueues a job.
func (q *Queue) Submit(ctx context.Context, o SubmitOptions) (*Job, error) {
	q.mu.RLock()
	_, ok := q.runners[o.Type]
	queued := len(q.pending)
	q.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown job type %q", o.Type)
	}
	if q.cfg.QueueSize > 0 && queued >= q.cfg.QueueSize {
		return nil, ErrQueueFull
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
	job := &Job{ID: "job_" + randomID(12), Type: o.Type, Status: StatusQueued, Request: o.Request, CallbackURL: o.CallbackURL, Metadata: o.Metadata, Priority: o.Priority, NotBefore: o.NotBefore, Deadline: o.Deadline, CreatedAt: now, callbackSecret: o.CallbackSecret}
	q.mu.Lock()
	q.jobs[job.ID] = job
	q.pending = append(q.pending, job)
	sort.SliceStable(q.pending, func(i, j int) bool { return q.pending[i].Priority > q.pending[j].Priority })
	q.stats.Submitted++
	// Snapshot while holding the lock: a worker may pick the job up as soon as
	// it is woken, and callers must never observe the live record.
	out := job.snapshot()
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return out, nil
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
func (q *Queue) Result(id string) ([]byte, string, string, error) {
	q.mu.RLock()
	defer q.mu.RUnlock()
	j, ok := q.jobs[id]
	if !ok {
		return nil, "", "", ErrNotFound
	}
	if j.Status != StatusSucceeded {
		return nil, "", "", fmt.Errorf("job is %s", j.Status)
	}
	if len(j.data) == 0 {
		return j.Result, "application/json", "json", nil
	}
	return j.data, j.ResultType, j.extension, nil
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
	defer q.mu.Unlock()
	j, ok := q.jobs[id]
	if !ok {
		return nil, ErrNotFound
	}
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
	case StatusRunning:
		if j.cancel != nil {
			j.cancel()
		}
	default:
		return nil, fmt.Errorf("job is already %s", j.Status)
	}
	return j.snapshot(), nil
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
	return nil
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
	return s
}

func (q *Queue) worker() {
	defer q.wg.Done()
	for {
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
	for _, e := range expired {
		e.finish(StatusFailed, nil, &ErrorInfo{Code: "deadline_exceeded", Message: "deadline passed before the job started"}, q.cfg.Retention.Std())
		q.stats.Failed++
		if e.CallbackURL != "" {
			snapshots = append(snapshots, e.snapshot())
		}
	}
	if job != nil {
		job.Status = StatusRunning
		job.StartedAt = &now
		job.Attempt++
		q.running++
	}
	q.mu.Unlock()
	for i, snap := range snapshots {
		go q.deliver(expired[i], snap)
	}
	return job
}

func (q *Queue) run(job *Job) {
	ctx, cancel := context.WithCancel(context.Background())
	if job.Deadline != nil {
		var dcancel context.CancelFunc
		ctx, dcancel = context.WithDeadline(ctx, *job.Deadline)
		defer dcancel()
	}
	q.mu.Lock()
	job.cancel = cancel
	runner := q.runners[job.Type]
	q.mu.Unlock()
	defer cancel()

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

	q.mu.Lock()
	q.running--
	retention := q.cfg.Retention.Std()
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
		if res != nil && q.cfg.MaxResultBytes > 0 && int64(len(res.Data)+len(res.JSON)) > q.cfg.MaxResultBytes {
			job.finish(StatusFailed, nil, &ErrorInfo{Code: "result_too_large", Message: fmt.Sprintf("result exceeds %d bytes", q.cfg.MaxResultBytes)}, retention)
			q.stats.Failed++
		} else {
			job.finish(StatusSucceeded, res, nil, retention)
			q.stats.Succeeded++
		}
	}
	snapshot := job.snapshot()
	q.mu.Unlock()
	if job.CallbackURL != "" {
		q.deliver(job, snapshot)
	}
}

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
	return &ErrorInfo{Code: "failed", Message: err.Error()}
}

func (j *Job) finish(status Status, res *Result, errInfo *ErrorInfo, retention time.Duration) {
	now := time.Now()
	j.Status = status
	j.FinishedAt = &now
	if j.StartedAt != nil {
		j.DurationMs = now.Sub(*j.StartedAt).Milliseconds()
	}
	j.Error = errInfo
	if res != nil {
		j.Result = res.JSON
		j.data = res.Data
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
	cp.data = nil
	if j.Callback != nil {
		cb := *j.Callback
		cp.Callback = &cb
	}
	return &cp
}

// deliver posts the job to the callback URL with retries.
func (q *Queue) deliver(job *Job, snapshot *Job) {
	body, err := json.Marshal(snapshot)
	if err != nil {
		return
	}
	attempts := q.cfg.CallbackRetries + 1
	if attempts <= 0 {
		attempts = 1
	}
	backoff := time.Second
	for i := 0; i < attempts; i++ {
		req, err := http.NewRequest(http.MethodPost, job.CallbackURL, bytes.NewReader(body))
		if err != nil {
			q.recordCallback(job, 0, err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", q.userAgent)
		req.Header.Set("X-Surfmonkey-Job", job.ID)
		req.Header.Set("X-Surfmonkey-Event", "job."+string(snapshot.Status))
		req.Header.Set("Surfmonkey-Webhook-Id", fmt.Sprintf("%s-%d", job.ID, i+1))
		if secret := firstNonEmpty(job.callbackSecret, q.cfg.WebhookSecret); secret != "" {
			ts := time.Now().Unix()
			req.Header.Set("Surfmonkey-Signature", Sign(secret, ts, body))
		}
		resp, err := q.client.Do(req)
		if err != nil {
			q.recordCallback(job, 0, err)
		} else {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				q.recordCallback(job, resp.StatusCode, nil)
				return
			}
			q.recordCallback(job, resp.StatusCode, fmt.Errorf("callback returned %d", resp.StatusCode))
		}
		select {
		case <-q.stop:
			return
		case <-time.After(backoff):
		}
		backoff *= 2
	}
}

func (q *Queue) recordCallback(job *Job, status int, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if job.Callback == nil {
		job.Callback = &CallbackState{}
	}
	now := time.Now()
	job.Callback.Attempts++
	job.Callback.LastStatus = status
	job.Callback.LastAt = &now
	if err != nil {
		job.Callback.LastError = err.Error()
		q.log.Warn("job callback failed", "job", job.ID, "url", job.CallbackURL, "error", err)
	} else {
		job.Callback.Delivered = true
		job.Callback.LastError = ""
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
	defer q.mu.Unlock()
	n := 0
	for id, j := range q.jobs {
		if j.ExpiresAt != nil && now.After(*j.ExpiresAt) && j.Status != StatusRunning {
			delete(q.jobs, id)
			n++
		}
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
