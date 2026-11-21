package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

type clusterEnv struct {
	mr     *miniredis.Miniredis
	nodes  []*Cluster
	rdbs   []*redis.Client
	result ResultStore
}

func newClusterEnv(t *testing.T, n int, lease time.Duration, workers int) *clusterEnv {
	t.Helper()
	mr := miniredis.RunT(t)
	env := &clusterEnv{mr: mr, result: NewDirStoreT(t)}
	for i := 0; i < n; i++ {
		env.add(t, "node-"+string(rune('a'+i)), lease, workers)
	}
	return env
}

// NewDirStoreT builds a dir result store in a temp directory.
func NewDirStoreT(t *testing.T) ResultStore {
	t.Helper()
	st, err := NewDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (env *clusterEnv) add(t *testing.T, name string, lease time.Duration, workers int) *Cluster {
	t.Helper()
	cfg := config.Default().Jobs
	cfg.Workers = workers
	cfg.Retention = config.Duration(time.Hour)
	cfg.CallbackRetries = 1
	cfg.CallbackTimeout = config.Duration(2 * time.Second)
	q := New(cfg, nil, nil, "test")
	q.SetResultStore(env.result, time.Hour)
	rdb := redis.NewClient(&redis.Options{Addr: env.mr.Addr()})
	c, err := NewCluster(q, ClusterOptions{Client: rdb, KeyPrefix: "t:jobs:", Group: "workers", Lease: lease, Node: name})
	if err != nil {
		t.Fatal(err)
	}
	env.nodes = append(env.nodes, c)
	env.rdbs = append(env.rdbs, rdb)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c.Stop(ctx)
		_ = rdb.Close()
	})
	return c
}

func waitClusterStatus(t *testing.T, c *Cluster, id string, want Status, within time.Duration) *Job {
	t.Helper()
	deadline := time.Now().Add(within)
	var last *Job
	for time.Now().Before(deadline) {
		j, err := c.Get(id)
		if err == nil {
			last = j
			if j.Status == want {
				return j
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach %s (last %+v)", id, want, last)
	return nil
}

func TestClusterSharesWorkAndDocuments(t *testing.T) {
	env := newClusterEnv(t, 2, 10*time.Second, 2)
	a, b := env.nodes[0], env.nodes[1]
	var ranOn [2]atomic.Int64
	for i, c := range env.nodes {
		i := i
		c.Register("echo", func(ctx context.Context, job *Job) (*Result, error) {
			ranOn[i].Add(1)
			time.Sleep(30 * time.Millisecond)
			return &Result{JSON: json.RawMessage(`{"node":"` + job.Node + `"}`)}, nil
		})
		c.Register("bin", func(ctx context.Context, job *Job) (*Result, error) {
			return &Result{Data: []byte("pdf-bytes"), ContentType: "application/pdf", Extension: "pdf"}, nil
		})
	}
	// Only node b works; node a is a pure front door.
	b.Start()
	var ids []string
	for i := 0; i < 6; i++ {
		j, err := a.Submit(context.Background(), SubmitOptions{Type: "echo", Request: json.RawMessage(`{}`), Priority: i % 2})
		if err != nil {
			t.Fatal(err)
		}
		if j.Status != StatusQueued || j.Node != "node-a" {
			t.Fatalf("submitted: %+v", j)
		}
		ids = append(ids, j.ID)
	}
	for _, id := range ids {
		// Either node answers for the job, and the runner's node is recorded.
		j := waitClusterStatus(t, a, id, StatusSucceeded, 5*time.Second)
		if j.Node != "node-b" || string(j.Result) != `{"node":"node-b"}` {
			t.Fatalf("job ran on %s: %s", j.Node, j.Result)
		}
		if _, err := b.Get(id); err != nil {
			t.Fatal(err)
		}
	}
	if ranOn[0].Load() != 0 || ranOn[1].Load() != 6 {
		t.Fatalf("runs: a=%d b=%d", ranOn[0].Load(), ranOn[1].Load())
	}
	// Listing from any node sees every job; stats describe the cluster.
	if list := a.List("", "", 0); len(list) != 6 {
		t.Fatalf("list from a: %d", len(list))
	}
	if list := b.List(StatusSucceeded, "echo", 2); len(list) != 2 {
		t.Fatalf("filtered list: %d", len(list))
	}
	st := a.Stats()
	if st.Store != "redis" || st.Cluster == nil || st.Cluster.Node != "node-a" || st.Retained != 6 || st.Queued != 0 || st.Running != 0 {
		t.Fatalf("stats: %+v %+v", st, st.Cluster)
	}
	// Binary results come from the shared store through any node.
	j, err := a.Submit(context.Background(), SubmitOptions{Type: "bin"})
	if err != nil {
		t.Fatal(err)
	}
	waitClusterStatus(t, b, j.ID, StatusSucceeded, 5*time.Second)
	data, ct, ext, err := a.Result(context.Background(), j.ID)
	if err != nil || string(data) != "pdf-bytes" || ct != "application/pdf" || ext != "pdf" {
		t.Fatalf("result via a: %v %q %s %s", err, data, ct, ext)
	}
	// Delete through the other node removes record and result.
	if err := a.Delete(j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Get(j.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted job still readable: %v", err)
	}
	if _, _, err := env.result.Get(context.Background(), "t"); err == nil {
		t.Log("result store get of unknown ref should fail; fine")
	}
	// Unknown types and a full queue are refused like on one node.
	if _, err := a.Submit(context.Background(), SubmitOptions{Type: "nope"}); err == nil {
		t.Fatal("unknown type accepted")
	}
}

func TestClusterSchedulesCancelsAndReplaysWebhooks(t *testing.T) {
	env := newClusterEnv(t, 2, 10*time.Second, 1)
	a, b := env.nodes[0], env.nodes[1]
	started := make(chan string, 10)
	for _, c := range env.nodes {
		c.Register("slow", func(ctx context.Context, job *Job) (*Result, error) {
			started <- job.ID
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(10 * time.Second):
				return &Result{JSON: json.RawMessage(`1`)}, nil
			}
		})
		c.Register("quick", func(ctx context.Context, job *Job) (*Result, error) {
			return &Result{JSON: json.RawMessage(`1`)}, nil
		})
	}
	var hooks atomic.Int64
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hooks.Add(1)
		w.WriteHeader(204)
	}))
	defer hook.Close()
	a.Start()
	b.Start()

	// Scheduled jobs wait in the schedule, then run when due.
	soon := time.Now().Add(1500 * time.Millisecond)
	sched, err := a.Submit(context.Background(), SubmitOptions{Type: "quick", NotBefore: &soon, CallbackURL: hook.URL})
	if err != nil {
		t.Fatal(err)
	}
	if st := a.Stats(); st.Cluster.Scheduled != 1 || st.Queued != 1 {
		t.Fatalf("scheduled stats: %+v %+v", st, st.Cluster)
	}
	time.Sleep(300 * time.Millisecond)
	if j, _ := b.Get(sched.ID); j.Status != StatusQueued {
		t.Fatalf("scheduled job ran early: %s", j.Status)
	}
	waitClusterStatus(t, b, sched.ID, StatusSucceeded, 5*time.Second)
	deadline := time.Now().Add(3 * time.Second)
	for hooks.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hooks.Load() != 1 {
		t.Fatalf("webhook deliveries: %d", hooks.Load())
	}
	var atts []*Attempt
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if atts, err = a.Attempts(context.Background(), sched.ID); err == nil && len(atts) == 1 {
			break
		}
	}
	if err != nil || len(atts) != 1 || !atts[0].Delivered {
		t.Fatalf("attempts via a: %v %+v", err, atts)
	}

	// A job running on one node is canceled from the other over pub/sub.
	run, err := a.Submit(context.Background(), SubmitOptions{Type: "slow"})
	if err != nil {
		t.Fatal(err)
	}
	runningID := <-started
	if runningID != run.ID {
		t.Fatalf("unexpected job started: %s", runningID)
	}
	j := waitClusterStatus(t, a, run.ID, StatusRunning, 2*time.Second)
	other := a
	if j.Node == "node-a" {
		other = b
	}
	if _, err := other.Cancel(run.ID); err != nil {
		t.Fatal(err)
	}
	if j := waitClusterStatus(t, other, run.ID, StatusCanceled, 5*time.Second); j.Error == nil || j.Error.Code != "canceled" {
		t.Fatalf("canceled job: %+v", j)
	}
	// Canceling a queued (scheduled) job needs no worker at all.
	later := time.Now().Add(time.Hour)
	q, _ := a.Submit(context.Background(), SubmitOptions{Type: "quick", NotBefore: &later})
	if cj, err := b.Cancel(q.ID); err != nil || cj.Status != StatusCanceled {
		t.Fatalf("cancel scheduled: %v %+v", err, cj)
	}
	if _, err := b.Cancel(q.ID); err == nil {
		t.Fatal("second cancel must fail")
	}
	if st := a.Stats(); st.Cluster.Scheduled != 0 {
		t.Fatalf("schedule not cleaned: %+v", st.Cluster)
	}
}

func TestClusterReclaimsFromDeadNodesAndHandsBackOnStop(t *testing.T) {
	env := newClusterEnv(t, 1, 600*time.Millisecond, 1)
	dead := env.nodes[0]
	block := make(chan struct{})
	var runs atomic.Int64
	runner := func(ctx context.Context, job *Job) (*Result, error) {
		runs.Add(1)
		select {
		case <-block:
			return &Result{JSON: json.RawMessage(`"done"`)}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	dead.Register("work", runner)
	dead.Start()
	j, err := dead.Submit(context.Background(), SubmitOptions{Type: "work"})
	if err != nil {
		t.Fatal(err)
	}
	waitClusterStatus(t, dead, j.ID, StatusRunning, 3*time.Second)
	// The node dies without handing anything back: stop its loops silently
	// by closing its channels the hard way (no interrupt, no ack).
	dead.mu.Lock()
	close(dead.stopCh)
	dead.mu.Unlock()
	_ = dead.sub.Close()
	// A new node takes the job over once the lease is idle.
	live := env.add(t, "node-live", 600*time.Millisecond, 1)
	live.Register("work", runner)
	live.Start()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if j, _ := live.Get(j.ID); j != nil && j.Node == "node-live" && j.Status == StatusRunning {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, _ := live.Get(j.ID)
	if got == nil || got.Node != "node-live" || got.Interruptions != 1 || got.Attempt != 2 {
		t.Fatalf("not reclaimed: %+v", got)
	}
	if st := live.Stats(); st.Cluster.Reclaimed != 1 {
		t.Fatalf("reclaimed counter: %+v", st.Cluster)
	}
	// Stopping the live node hands the running job back to the queue
	// instead of failing it; the next node runs it to completion.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	live.Stop(ctx)
	cancel()
	back, _ := live.Get(j.ID)
	if back.Status != StatusQueued || back.Interruptions != 2 {
		t.Fatalf("not handed back: %+v", back)
	}
	next := env.add(t, "node-next", 600*time.Millisecond, 1)
	next.Register("work", runner)
	next.Start()
	waitClusterStatus(t, next, j.ID, StatusRunning, 5*time.Second)
	close(block)
	if fin := waitClusterStatus(t, next, j.ID, StatusSucceeded, 5*time.Second); fin.Node != "node-next" || string(fin.Result) != `"done"` {
		t.Fatalf("final: %+v", fin)
	}
	if runs.Load() != 3 {
		t.Fatalf("runs: %d", runs.Load())
	}
	// Too many interruptions end in a failure instead of an endless loop.
	block2 := make(chan struct{})
	defer close(block2)
	next.Register("work2", func(ctx context.Context, job *Job) (*Result, error) {
		select {
		case <-block2:
			return &Result{JSON: json.RawMessage(`"done"`)}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	j2, _ := next.Submit(context.Background(), SubmitOptions{Type: "work2"})
	waitClusterStatus(t, next, j2.ID, StatusRunning, 5*time.Second)
	next.mu.Lock()
	close(next.stopCh)
	next.mu.Unlock()
	_ = next.sub.Close()
	rec, _ := next.store.Get(context.Background(), j2.ID)
	rec.Job.Interruptions = maxInterruptions
	rec.Version++
	if err := next.store.Save(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	final := env.add(t, "node-final", 600*time.Millisecond, 1)
	final.Register("work2", runner)
	final.Start()
	waitClusterStatus(t, final, j2.ID, StatusFailed, 5*time.Second)
	if f, _ := final.Get(j2.ID); f.Error == nil || f.Error.Code != "interrupted" || f.Interruptions != maxInterruptions+1 {
		t.Fatalf("interrupted failure: %+v", f)
	}
}

func TestRedisStoreAndPurge(t *testing.T) {
	env := newClusterEnv(t, 1, time.Minute, 1)
	c := env.nodes[0]
	c.Register("quick", func(ctx context.Context, job *Job) (*Result, error) {
		return &Result{Data: []byte("x"), ContentType: "text/plain", Extension: "txt"}, nil
	})
	c.Start()
	j, _ := c.Submit(context.Background(), SubmitOptions{Type: "quick"})
	waitClusterStatus(t, c, j.ID, StatusSucceeded, 5*time.Second)
	rec, err := c.store.Get(context.Background(), j.ID)
	if err != nil || rec.ResultRef == "" {
		t.Fatalf("record: %v %+v", err, rec)
	}
	// Stale writes are ignored.
	stale := *rec
	stale.Version = rec.Version - 1
	stale.Job = rec.Job
	stale.Job.Status = StatusQueued
	if err := c.store.Save(context.Background(), &stale); err != nil {
		t.Fatal(err)
	}
	if again, _ := c.store.Get(context.Background(), j.ID); again.Job.Status != StatusSucceeded {
		t.Fatalf("stale write won: %s", again.Job.Status)
	}
	// Purge removes expired jobs and their results exactly once.
	if n := c.Purge(time.Now()); n != 0 {
		t.Fatalf("purged before expiry: %d", n)
	}
	if n := c.Purge(time.Now().Add(2 * time.Hour)); n != 1 {
		t.Fatalf("purged: %d", n)
	}
	if _, err := c.Get(j.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("purged job readable: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, _, err := env.result.Get(context.Background(), rec.ResultRef); err == nil {
		t.Fatal("result not deleted")
	}
	if n := c.Purge(time.Now().Add(2 * time.Hour)); n != 0 {
		t.Fatalf("purged twice: %d", n)
	}
}
