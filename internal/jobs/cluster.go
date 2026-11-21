package jobs

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Cluster shares one job queue between several nodes through Redis
// Streams. Records live in Redis (RedisStore), so any node answers for any
// job; queued jobs wait in three streams (one per priority band) read by a
// consumer group; a running job is a pending stream entry that its node
// keeps claiming (heartbeat) and that another node takes over once it has
// been idle longer than the lease. Scheduled jobs wait in a sorted set
// until due. Execution, result storage and webhooks are the embedded
// Queue's, so a job runs exactly as it would on a single node.
type Cluster struct {
	*Queue
	rdb      redis.UniversalClient
	store    *RedisStore
	opts     ClusterOptions
	consumer string
	bands    [3]string // high, normal, low
	keys     struct{ scheduled, cancel, nodes string }
	promote  *redis.Script

	mu      sync.Mutex
	running map[string]*clusterRun // jobs executing on this node
	cstats  ClusterStats
	started bool
	wg      sync.WaitGroup
	stopCh  chan struct{}
	sub     *redis.PubSub
}

type clusterRun struct {
	job    *Job
	stream string
	entry  string
}

// ClusterOptions configure a Cluster.
type ClusterOptions struct {
	Client    redis.UniversalClient
	KeyPrefix string        // default "surfmonkey:jobs:"
	Group     string        // consumer group, default "workers"
	Lease     time.Duration // a running job idle longer than this is taken over, default 60s
	Node      string        // this node's name (consumer names derive from it)
}

// ClusterStats describes the shared queue.
type ClusterStats struct {
	Node       string `json:"node" doc:"This node."`
	Consumer   string `json:"consumer" doc:"Consumer name in the group."`
	Group      string `json:"group" doc:"Consumer group."`
	Scheduled  int64  `json:"scheduled" doc:"Jobs waiting for their notBefore (whole cluster)."`
	Pending    int64  `json:"pending" doc:"Stream entries delivered to a worker and not yet acknowledged (whole cluster)."`
	LocalRun   int    `json:"localRunning" doc:"Jobs executing on this node."`
	Reclaimed  int64  `json:"reclaimed" doc:"Jobs this node took over from a node whose lease expired."`
	Replayed   int64  `json:"replayed" doc:"Webhook deliveries this node replayed for jobs finished elsewhere."`
	Handed     int64  `json:"handedBack" doc:"Running jobs this node handed back to the queue at shutdown."`
	LeaseMs    int64  `json:"leaseMs" doc:"Lease length."`
	RedisError string `json:"redisError,omitempty" doc:"Last Redis error seen by the loops."`
}

const (
	bandHigh = iota
	bandNormal
	bandLow
)

// promoteScript moves due scheduled jobs into their stream.
const promoteScript = `
local due = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', ARGV[1], 'LIMIT', 0, 100)
for _, member in ipairs(due) do
  local sep = string.find(member, '|', 1, true)
  local band = string.sub(member, 1, sep - 1)
  local id = string.sub(member, sep + 1)
  redis.call('XADD', KEYS[2] .. band, '*', 'job', id)
  redis.call('ZREM', KEYS[1], member)
end
return #due
`

// NewCluster wraps a queue so it pulls from the shared Redis queue. The
// queue's result store must be shared too (dir on a shared mount, or s3).
func NewCluster(q *Queue, opts ClusterOptions) (*Cluster, error) {
	if q == nil || opts.Client == nil {
		return nil, errors.New("cluster: queue and redis client are required")
	}
	if opts.KeyPrefix == "" {
		opts.KeyPrefix = "surfmonkey:jobs:"
	}
	if opts.Group == "" {
		opts.Group = "workers"
	}
	if opts.Lease <= 0 {
		opts.Lease = time.Minute
	}
	if opts.Node == "" {
		opts.Node = "node"
	}
	c := &Cluster{Queue: q, rdb: opts.Client, opts: opts, running: map[string]*clusterRun{}, stopCh: make(chan struct{}), promote: redis.NewScript(promoteScript)}
	c.consumer = opts.Node + "-" + randomID(6)
	c.bands = [3]string{opts.KeyPrefix + "q:high", opts.KeyPrefix + "q:normal", opts.KeyPrefix + "q:low"}
	c.keys.scheduled = opts.KeyPrefix + "scheduled"
	c.keys.cancel = opts.KeyPrefix + "cancel"
	c.keys.nodes = opts.KeyPrefix + "nodes"
	c.store = NewRedisStore(opts.Client, opts.KeyPrefix, q.cfg.Retention.Std())
	q.SetStore(c.store)
	q.SetNode(opts.Node)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, stream := range c.bands {
		if err := c.rdb.XGroupCreateMkStream(ctx, stream, opts.Group, "0").Err(); err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
			return nil, fmt.Errorf("cluster: create consumer group on %s: %w", stream, err)
		}
	}
	return c, nil
}

func bandOf(priority int) int {
	switch {
	case priority > 0:
		return bandHigh
	case priority < 0:
		return bandLow
	}
	return bandNormal
}

func bandName(i int) string { return [...]string{"high", "normal", "low"}[i] }

// SetStore is a no-op: a cluster's records live in Redis.
func (c *Cluster) SetStore(Store) {}

// StoreName reports the record backend.
func (c *Cluster) StoreName() string { return "redis" }

// Start launches the workers, the scheduler, the reclaimer, the heartbeat
// and the cancel listener.
func (c *Cluster) Start() {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.mu.Unlock()
	c.Queue.mu.Lock()
	c.Queue.started = true
	c.Queue.mu.Unlock()
	workers := max(c.cfg.Workers, 0) // 0: a front door that runs nothing
	c.sub = c.rdb.Subscribe(context.Background(), c.keys.cancel)
	c.wg.Add(1)
	go c.cancelListener()
	for i := 0; i < workers; i++ {
		c.wg.Add(1)
		go c.worker()
	}
	c.wg.Add(3)
	go c.scheduler()
	go c.heartbeat()
	go c.janitor()
	if workers > 0 {
		c.wg.Add(1)
		go c.reclaimer()
	}
}

// Stop hands running jobs back to the queue, stops reading and waits.
func (c *Cluster) Stop(ctx context.Context) {
	c.mu.Lock()
	if !c.started {
		c.mu.Unlock()
		return
	}
	select {
	case <-c.stopCh:
	default:
		close(c.stopCh)
	}
	running := make([]*Job, 0, len(c.running))
	for _, r := range c.running {
		running = append(running, r.job)
	}
	c.mu.Unlock()
	for _, j := range running {
		c.signal(j, true)
	}
	// The embedded queue's stop channel ends webhook retries in flight.
	c.Queue.mu.Lock()
	select {
	case <-c.stop:
	default:
		close(c.stop)
	}
	c.Queue.mu.Unlock()
	if c.sub != nil {
		_ = c.sub.Close()
	}
	done := make(chan struct{})
	go func() { c.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// signal cancels (or interrupts) a job running on this node; the functions
// are installed by run under the queue lock.
func (c *Cluster) signal(job *Job, interrupt bool) {
	c.Queue.mu.RLock()
	fn := job.cancel
	if interrupt {
		fn = job.interrupt
	}
	c.Queue.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (c *Cluster) stopped() bool {
	select {
	case <-c.stopCh:
		return true
	default:
		return false
	}
}

func (c *Cluster) noteError(err error) {
	if err == nil || errors.Is(err, redis.Nil) || errors.Is(err, context.Canceled) {
		return
	}
	c.mu.Lock()
	c.cstats.RedisError = err.Error()
	c.mu.Unlock()
}

// UnavailableError reports that the shared queue (Redis) cannot be reached;
// the API answers 503 so clients retry instead of treating it as their
// mistake.
type UnavailableError struct{ Err error }

func (e *UnavailableError) Error() string { return "job queue unavailable: " + e.Err.Error() }
func (e *UnavailableError) Unwrap() error { return e.Err }

// wrap classifies a store error: not-found passes through, everything else
// is the queue being unavailable.
func (c *Cluster) wrap(err error) error {
	if err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrResultMissing) {
		return err
	}
	c.noteError(err)
	return &UnavailableError{Err: err}
}

// --- submission and reads --------------------------------------------------

// Submit validates the job, stores its record and publishes it to the
// shared queue.
func (c *Cluster) Submit(ctx context.Context, o SubmitOptions) (*Job, error) {
	if c.cfg.QueueSize > 0 {
		queued, err := c.queuedCount(ctx)
		if err != nil {
			return nil, c.wrap(err)
		}
		if queued >= int64(c.cfg.QueueSize) {
			return nil, ErrQueueFull
		}
	}
	job, err := c.prepare(ctx, o)
	if err != nil {
		return nil, err
	}
	rec := c.record(job)
	if err := c.store.Save(ctx, rec); err != nil {
		c.persistErrors.Add(1)
		return nil, c.wrap(err)
	}
	if err := c.publish(ctx, job); err != nil {
		_ = c.store.Delete(context.Background(), job.ID)
		return nil, c.wrap(err)
	}
	c.Queue.mu.Lock()
	c.stats.Submitted++
	c.Queue.mu.Unlock()
	return job.snapshot(), nil
}

// publish puts a queued job on its stream, or on the schedule when its
// notBefore lies ahead.
func (c *Cluster) publish(ctx context.Context, job *Job) error {
	band := bandOf(job.Priority)
	if job.NotBefore != nil && job.NotBefore.After(time.Now()) {
		return c.rdb.ZAdd(ctx, c.keys.scheduled, redis.Z{Score: float64(job.NotBefore.UnixMilli()), Member: bandName(band) + "|" + job.ID}).Err()
	}
	return c.rdb.XAdd(ctx, &redis.XAddArgs{Stream: c.bands[band], Values: map[string]any{"job": job.ID}}).Err()
}

func (c *Cluster) queuedCount(ctx context.Context) (int64, error) {
	pipe := c.rdb.Pipeline()
	lens := make([]*redis.IntCmd, 3)
	pend := make([]*redis.XPendingCmd, 3)
	for i, s := range c.bands {
		lens[i] = pipe.XLen(ctx, s)
		pend[i] = pipe.XPending(ctx, s, c.opts.Group)
	}
	sched := pipe.ZCard(ctx, c.keys.scheduled)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return 0, err
	}
	var total int64
	for i := range c.bands {
		total += lens[i].Val()
		if p, err := pend[i].Result(); err == nil && p != nil {
			total -= p.Count
		}
	}
	return total + sched.Val(), nil
}

func (c *Cluster) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// Get returns the job document from Redis.
func (c *Cluster) Get(id string) (*Job, error) {
	ctx, cancel := c.ctx()
	defer cancel()
	rec, err := c.store.Get(ctx, id)
	if err != nil {
		return nil, c.wrap(err)
	}
	return rec.Job, nil
}

// Result returns the binary result of a job from the shared result store.
func (c *Cluster) Result(ctx context.Context, id string) ([]byte, string, string, error) {
	rec, err := c.store.Get(ctx, id)
	if err != nil {
		return nil, "", "", c.wrap(err)
	}
	j := rec.Job
	if j.Status != StatusSucceeded {
		return nil, "", "", fmt.Errorf("job is %s", j.Status)
	}
	if j.ResultExpired {
		return nil, "", "", ErrResultMissing
	}
	if rec.ResultRef == "" {
		return j.Result, "application/json", "json", nil
	}
	c.Queue.mu.RLock()
	store := c.Queue.store
	c.Queue.mu.RUnlock()
	data, storedType, err := store.Get(ctx, rec.ResultRef)
	if err != nil {
		return nil, "", "", fmt.Errorf("load result: %w", err)
	}
	ct := j.ResultType
	if storedType != "" && ct == "" {
		ct = storedType
	}
	return data, ct, rec.Extension, nil
}

// ResultURL returns a direct download link when the store supports it.
func (c *Cluster) ResultURL(ctx context.Context, id string) (string, bool) {
	rec, err := c.store.Get(ctx, id)
	if err != nil || rec.ResultRef == "" {
		return "", false
	}
	c.Queue.mu.RLock()
	store, ttl := c.Queue.store, c.presign // the result store, not the record store
	c.Queue.mu.RUnlock()
	return store.URL(ctx, rec.ResultRef, ttl)
}

// List returns jobs newest first across the cluster.
func (c *Cluster) List(status Status, typ string, limit int) []*Job {
	ctx, cancel := c.ctx()
	defer cancel()
	scan := int64(1000)
	if limit > 0 && int64(limit)*4 > scan {
		scan = int64(limit) * 4
	}
	if scan > 5000 {
		scan = 5000
	}
	ids, err := c.store.IDs(ctx, scan)
	if err != nil {
		c.noteError(err)
		return nil
	}
	recs, err := c.store.GetMany(ctx, ids)
	if err != nil {
		c.noteError(err)
		return nil
	}
	out := make([]*Job, 0, len(recs))
	for _, r := range recs {
		if status != "" && r.Job.Status != status {
			continue
		}
		if typ != "" && r.Job.Type != typ {
			continue
		}
		out = append(out, r.Job)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].CreatedAt.After(out[k].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Attempts returns the webhook delivery log of a job.
func (c *Cluster) Attempts(ctx context.Context, id string) ([]*Attempt, error) {
	if _, err := c.store.Get(ctx, id); err != nil {
		return nil, c.wrap(err)
	}
	atts, err := c.store.Attempts(ctx, id)
	return atts, c.wrap(err)
}

// Cancel stops a queued job (anywhere) or asks the node running it to stop.
func (c *Cluster) Cancel(id string) (*Job, error) {
	ctx, cancel := c.ctx()
	defer cancel()
	// Running here: cancel directly.
	c.mu.Lock()
	r, local := c.running[id]
	c.mu.Unlock()
	if local {
		c.signal(r.job, false)
		c.Queue.mu.RLock()
		snap := r.job.snapshot()
		c.Queue.mu.RUnlock()
		return snap, nil
	}
	rec, err := c.store.Get(ctx, id)
	if err != nil {
		return nil, c.wrap(err)
	}
	j := rec.Job
	switch j.Status {
	case StatusQueued:
		c.hydrate(j, rec)
		j.finish(StatusCanceled, nil, &ErrorInfo{Code: "canceled", Message: "job canceled before it started"}, c.cfg.Retention.Std())
		c.Queue.mu.Lock()
		c.stats.Canceled++
		out := c.record(j)
		c.Queue.mu.Unlock()
		if err := c.store.Save(ctx, out); err != nil {
			return nil, c.wrap(err)
		}
		_ = c.rdb.ZRem(ctx, c.keys.scheduled, bandName(bandOf(j.Priority))+"|"+j.ID).Err()
		if j.CallbackURL != "" {
			snap := j.snapshot()
			c.Queue.wg.Add(1)
			go func() {
				defer c.Queue.wg.Done()
				c.deliver(j, snap)
			}()
		}
		return j.snapshot(), nil
	case StatusRunning:
		// Another node runs it: ask over pub/sub.
		if err := c.rdb.Publish(ctx, c.keys.cancel, id).Err(); err != nil {
			return nil, c.wrap(err)
		}
		return j, nil
	default:
		return nil, fmt.Errorf("job is already %s", j.Status)
	}
}

// Delete removes a finished or queued job and its result.
func (c *Cluster) Delete(id string) error {
	ctx, cancel := c.ctx()
	defer cancel()
	rec, err := c.store.Get(ctx, id)
	if err != nil {
		return c.wrap(err)
	}
	if rec.Job.Status == StatusRunning {
		return errors.New("cannot delete a running job; cancel it first")
	}
	_ = c.rdb.ZRem(ctx, c.keys.scheduled, bandName(bandOf(rec.Job.Priority))+"|"+id).Err()
	if rec.ResultRef != "" {
		go c.dropResult(rec.ResultRef)
	}
	return c.wrap(c.store.Delete(ctx, id))
}

// Stats merges the local counters with the shared queue's state.
func (c *Cluster) Stats() Stats {
	s := c.Queue.Stats()
	s.Store = "redis"
	ctx, cancel := c.ctx()
	defer cancel()
	pipe := c.rdb.Pipeline()
	lens := make([]*redis.IntCmd, 3)
	pend := make([]*redis.XPendingCmd, 3)
	for i, st := range c.bands {
		lens[i] = pipe.XLen(ctx, st)
		pend[i] = pipe.XPending(ctx, st, c.opts.Group)
	}
	sched := pipe.ZCard(ctx, c.keys.scheduled)
	retained := pipe.ZCard(ctx, c.store.indexKey())
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		c.noteError(err)
	}
	var queued, pending int64
	for i := range c.bands {
		queued += lens[i].Val()
		if p, err := pend[i].Result(); err == nil && p != nil {
			pending += p.Count
		}
	}
	s.Queued = int(max(queued-pending, 0) + sched.Val())
	s.Running = int(pending)
	s.Retained = int(retained.Val())
	c.mu.Lock()
	cs := c.cstats
	cs.LocalRun = len(c.running)
	c.mu.Unlock()
	cs.Node, cs.Consumer, cs.Group = c.opts.Node, c.consumer, c.opts.Group
	cs.Scheduled, cs.Pending, cs.LeaseMs = sched.Val(), pending, c.opts.Lease.Milliseconds()
	s.Cluster = &cs
	return s
}

// Purge deletes expired jobs; any node may run it, each job is purged once.
func (c *Cluster) Purge(now time.Time) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ids, err := c.store.Expired(ctx, now, 500)
	if err != nil {
		c.noteError(err)
		return 0
	}
	n := 0
	for _, id := range ids {
		won, err := c.store.Claim(ctx, id)
		if err != nil || !won {
			continue
		}
		rec, err := c.store.Get(ctx, id)
		if err == nil {
			if rec.Job.Status == StatusRunning {
				continue
			}
			if rec.ResultRef != "" {
				go c.dropResult(rec.ResultRef)
			}
		}
		if err := c.store.Delete(ctx, id); err == nil {
			n++
		}
	}
	return n
}

// --- workers ---------------------------------------------------------------

type entry struct {
	stream string
	id     string
	jobID  string
}

func (c *Cluster) worker() {
	defer c.wg.Done()
	for !c.stopped() {
		if c.gated() {
			c.sleep(500 * time.Millisecond)
			continue
		}
		entries, err := c.read()
		if err != nil {
			c.noteError(err)
			c.sleep(time.Second)
			continue
		}
		for _, e := range entries {
			c.process(e, false)
		}
	}
}

func (c *Cluster) gated() bool {
	c.Queue.mu.RLock()
	gate := c.gate
	c.Queue.mu.RUnlock()
	if gate == nil {
		return false
	}
	if err := gate(); err != nil {
		if c.gateHeld.CompareAndSwap(false, true) {
			c.log.Warn("job workers paused", "reason", err)
		}
		return true
	}
	if c.gateHeld.CompareAndSwap(true, false) {
		c.log.Info("job workers resumed")
	}
	return false
}

func (c *Cluster) sleep(d time.Duration) {
	select {
	case <-c.stopCh:
	case <-time.After(d):
	}
}

// read takes entries: the bands are tried in priority order without
// blocking, then all three are watched for a second (which may yield one
// entry per band).
func (c *Cluster) read() ([]*entry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, stream := range c.bands {
		res, err := c.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{Group: c.opts.Group, Consumer: c.consumer, Streams: []string{stream, ">"}, Count: 1, Block: -1}).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return nil, err
		}
		if e := firstEntry(res); e != nil {
			return []*entry{e}, nil
		}
	}
	streams := append(append([]string{}, c.bands[:]...), ">", ">", ">")
	res, err := c.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{Group: c.opts.Group, Consumer: c.consumer, Streams: streams, Count: 1, Block: time.Second}).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	var entries []*entry
	for _, s := range res {
		for _, m := range s.Messages {
			entries = append(entries, &entry{stream: s.Stream, id: m.ID, jobID: fmt.Sprint(m.Values["job"])})
		}
	}
	return entries, nil
}

func firstEntry(res []redis.XStream) *entry {
	for _, s := range res {
		for _, m := range s.Messages {
			return &entry{stream: s.Stream, id: m.ID, jobID: fmt.Sprint(m.Values["job"])}
		}
	}
	return nil
}

func (c *Cluster) ack(e *entry) {
	ctx, cancel := c.ctx()
	defer cancel()
	pipe := c.rdb.TxPipeline()
	pipe.XAck(ctx, e.stream, c.opts.Group, e.id)
	pipe.XDel(ctx, e.stream, e.id)
	if _, err := pipe.Exec(ctx); err != nil {
		c.noteError(err)
	}
}

// hydrate copies the private fields of a record into its job.
func (c *Cluster) hydrate(j *Job, rec *Record) {
	j.version = rec.Version
	j.resultRef = rec.ResultRef
	j.extension = rec.Extension
	j.callbackSecret = rec.CallbackSecret
}

// process runs the job behind a stream entry, whatever state the record is
// in: queued jobs run, interrupted ones run again or fail, finished ones
// with an undelivered webhook get it replayed.
func (c *Cluster) process(e *entry, reclaimed bool) {
	if reclaimed {
		c.log.Info("taking over a job whose node stopped responding", "job", e.jobID, "stream", e.stream)
	}
	ctx, cancel := c.ctx()
	rec, err := c.store.Get(ctx, e.jobID)
	cancel()
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			c.noteError(err)
			return // leave it pending; the reclaimer retries after the lease
		}
		c.ack(e) // deleted meanwhile
		return
	}
	job := rec.Job
	c.hydrate(job, rec)
	if c.stopped() {
		// Received while shutting down: a queued job goes straight back on
		// the stream for the other nodes; anything else stays pending until
		// a node reclaims it after the lease.
		if job.Status == StatusQueued {
			ctx, cancel := c.ctx()
			if err := c.publish(ctx, job); err == nil {
				c.ack(e)
			}
			cancel()
		}
		return
	}
	maxAttempts := c.cfg.CallbackRetries + 1
	now := time.Now()
	switch job.Status {
	case StatusQueued:
		if job.Deadline != nil && !job.Deadline.After(now) {
			job.finish(StatusFailed, nil, &ErrorInfo{Code: "deadline_exceeded", Message: "deadline passed before the job started"}, c.cfg.Retention.Std())
			c.Queue.mu.Lock()
			c.stats.Failed++
			out := c.record(job)
			c.Queue.mu.Unlock()
			c.save(out)
			if job.CallbackURL != "" {
				c.deliver(job, job.snapshot())
			}
			c.ack(e)
			return
		}
	case StatusRunning:
		// Its node stopped heartbeating: take over.
		job.Interruptions++
		if !c.cfg.Persistence.RequeueInterrupted || job.Interruptions > maxInterruptions {
			job.finish(StatusFailed, nil, &ErrorInfo{Code: "interrupted", Message: fmt.Sprintf("the node running the job (%s) stopped responding", job.Node)}, c.cfg.Retention.Std())
			c.Queue.mu.Lock()
			c.stats.Failed++
			out := c.record(job)
			c.Queue.mu.Unlock()
			c.save(out)
			if job.CallbackURL != "" {
				c.deliver(job, job.snapshot())
			}
			c.ack(e)
			return
		}
		c.mu.Lock()
		c.cstats.Reclaimed++
		c.mu.Unlock()
	default:
		// Finished: only an undelivered webhook can be outstanding.
		if job.CallbackURL != "" && (job.Callback == nil || !job.Callback.Delivered) && (job.Callback == nil || job.Callback.Attempts < maxAttempts) {
			c.mu.Lock()
			c.cstats.Replayed++
			c.mu.Unlock()
			c.deliverFrom(job, job.snapshot(), true)
		}
		c.ack(e)
		return
	}

	job.Status = StatusRunning
	job.StartedAt = &now
	job.Attempt++
	job.Node = c.opts.Node
	c.Queue.mu.Lock()
	c.Queue.running++
	out := c.record(job)
	c.Queue.mu.Unlock()
	c.save(out)
	c.mu.Lock()
	c.running[job.ID] = &clusterRun{job: job, stream: e.stream, entry: e.id}
	c.mu.Unlock()
	c.run(job) // executes, stores the result, saves the final state, delivers webhooks
	c.mu.Lock()
	delete(c.running, job.ID)
	c.mu.Unlock()
	if job.Status == StatusQueued {
		// Handed back at shutdown: republish so another node picks it up at
		// once, then release this entry.
		c.mu.Lock()
		c.cstats.Handed++
		c.mu.Unlock()
		ctx, cancel := c.ctx()
		if err := c.publish(ctx, job); err != nil {
			c.noteError(err)
			cancel()
			return // keep the entry pending: the reclaimer will take it
		}
		cancel()
	}
	c.ack(e)
}

// heartbeat keeps this node's running entries fresh so nobody reclaims them.
func (c *Cluster) heartbeat() {
	defer c.wg.Done()
	every := c.opts.Lease / 3
	if every < time.Second {
		every = time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-t.C:
		}
		c.mu.Lock()
		byStream := map[string][]string{}
		for _, r := range c.running {
			byStream[r.stream] = append(byStream[r.stream], r.entry)
		}
		c.mu.Unlock()
		for stream, ids := range byStream {
			ctx, cancel := c.ctx()
			if err := c.rdb.XClaimJustID(ctx, &redis.XClaimArgs{Stream: stream, Group: c.opts.Group, Consumer: c.consumer, MinIdle: 0, Messages: ids}).Err(); err != nil && !errors.Is(err, redis.Nil) {
				c.noteError(err)
			}
			cancel()
		}
	}
}

// reclaimer takes over entries idle longer than the lease.
func (c *Cluster) reclaimer() {
	defer c.wg.Done()
	every := c.opts.Lease / 2
	if every < time.Second {
		every = time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-t.C:
		}
		if c.gated() {
			continue
		}
		for _, stream := range c.bands {
			ctx, cancel := c.ctx()
			msgs, _, err := c.rdb.XAutoClaim(ctx, &redis.XAutoClaimArgs{Stream: stream, Group: c.opts.Group, Consumer: c.consumer, MinIdle: c.opts.Lease, Start: "0-0", Count: 10}).Result()
			cancel()
			if err != nil && !errors.Is(err, redis.Nil) {
				c.noteError(err)
				continue
			}
			for _, m := range msgs {
				if c.stopped() {
					return
				}
				c.process(&entry{stream: stream, id: m.ID, jobID: fmt.Sprint(m.Values["job"])}, true)
			}
		}
	}
}

// scheduler promotes due scheduled jobs; every node runs it, the script is
// atomic so each job moves once.
func (c *Cluster) scheduler() {
	defer c.wg.Done()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-t.C:
		}
		ctx, cancel := c.ctx()
		err := c.promote.Run(ctx, c.rdb, []string{c.keys.scheduled, c.opts.KeyPrefix + "q:"}, time.Now().UnixMilli()).Err()
		cancel()
		if err != nil && !errors.Is(err, redis.Nil) {
			c.noteError(err)
		}
	}
}

// janitor purges expired jobs once a minute.
func (c *Cluster) janitor() {
	defer c.wg.Done()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-t.C:
			c.Purge(time.Now())
		}
	}
}

// cancelListener stops jobs running here when another node asks.
func (c *Cluster) cancelListener() {
	defer c.wg.Done()
	ch := c.sub.Channel()
	for {
		select {
		case <-c.stopCh:
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			c.mu.Lock()
			r, ok := c.running[msg.Payload]
			c.mu.Unlock()
			if ok {
				c.signal(r.job, false)
			}
		}
	}
}

// Consumer reports this node's consumer name.
func (c *Cluster) Consumer() string { return c.consumer }
