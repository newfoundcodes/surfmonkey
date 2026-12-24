package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// newPersistentQueue builds a queue on a sqlite store at path. The store is
// owned by the test so it can be reopened by a second queue.
func newPersistentQueue(t *testing.T, path string, workers int, retries int) (*Queue, *SQLiteStore) {
	t.Helper()
	st, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Jobs
	cfg.Workers = workers
	cfg.Retention = config.Duration(time.Hour)
	cfg.CallbackRetries = retries
	cfg.CallbackTimeout = config.Duration(2 * time.Second)
	q := New(cfg, nil, nil, "test")
	q.SetStore(st)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		q.Stop(ctx)
		_ = st.Close()
	})
	return q, st
}

func TestSQLiteStoreRoundTrip(t *testing.T) {
	st, err := NewSQLiteStore(filepath.Join(t.TempDir(), "nested", "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	now := time.Now()
	j := &Job{ID: "job_1", Type: "pdf", Status: StatusQueued, CreatedAt: now, Request: json.RawMessage(`{"url":"https://example.com"}`)}
	if err := st.Save(ctx, &Record{Job: j, Version: 1, CallbackSecret: "s"}); err != nil {
		t.Fatal(err)
	}
	j.Status = StatusRunning
	if err := st.Save(ctx, &Record{Job: j, Version: 2}); err != nil {
		t.Fatal(err)
	}
	stale := *j
	stale.Status = StatusQueued
	if err := st.Save(ctx, &Record{Job: &stale, Version: 1}); err != nil {
		t.Fatal(err)
	}
	recs, err := st.Load(ctx)
	if err != nil || len(recs) != 1 {
		t.Fatalf("load: %v %d", err, len(recs))
	}
	if recs[0].Job.Status != StatusRunning || recs[0].Version != 2 || string(recs[0].Job.Request) != `{"url":"https://example.com"}` {
		t.Fatalf("stale write was not ignored or record lost fields: %+v", recs[0].Job)
	}
	if err := st.RecordAttempt(ctx, &Attempt{JobID: "job_1", Attempt: 1, At: now, Status: 500, Error: "boom", DurationMs: 12}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordAttempt(ctx, &Attempt{JobID: "job_1", Attempt: 2, At: now, Status: 200, Delivered: true, Replayed: true}); err != nil {
		t.Fatal(err)
	}
	as, err := st.Attempts(ctx, "job_1")
	if err != nil || len(as) != 2 || as[0].Status != 500 || !as[1].Delivered || !as[1].Replayed {
		t.Fatalf("attempts: %v %+v", err, as)
	}
	if err := st.Delete(ctx, "job_1"); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.Count(ctx); n != 0 {
		t.Fatalf("count after delete %d", n)
	}
	if as, _ := st.Attempts(ctx, "job_1"); len(as) != 0 {
		t.Fatalf("attempts survived delete: %+v", as)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(ctx, &Record{Job: j, Version: 3}); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("save after close: %v", err)
	}
}

func TestPersistenceWriteThrough(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	q, st := newPersistentQueue(t, path, 1, 0)
	block := make(chan struct{})
	q.Register("slow", func(ctx context.Context, job *Job) (*Result, error) {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &Result{Data: []byte("pdf"), ContentType: "application/pdf", Extension: "pdf"}, nil
	})
	q.Register("echo", func(ctx context.Context, job *Job) (*Result, error) { return &Result{JSON: job.Request}, nil })
	q.Start()
	ctx := context.Background()
	running, err := q.Submit(ctx, SubmitOptions{Type: "slow", Request: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, q, running.ID, StatusRunning)
	queued, err := q.Submit(ctx, SubmitOptions{Type: "echo", Request: json.RawMessage(`{"n":1}`), Priority: 5})
	if err != nil {
		t.Fatal(err)
	}
	recs, err := st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*Record{}
	for _, r := range recs {
		byID[r.Job.ID] = r
	}
	if byID[running.ID] == nil || byID[running.ID].Job.Status != StatusRunning {
		t.Fatalf("running job not persisted as running: %+v", byID[running.ID])
	}
	if byID[queued.ID] == nil || byID[queued.ID].Job.Status != StatusQueued || byID[queued.ID].Job.Priority != 5 {
		t.Fatalf("queued job not persisted: %+v", byID[queued.ID])
	}
	close(block)
	waitStatus(t, q, running.ID, StatusSucceeded)
	waitStatus(t, q, queued.ID, StatusSucceeded)
	recs, _ = st.Load(ctx)
	for _, r := range recs {
		if r.Job.Status != StatusSucceeded {
			t.Fatalf("final state not persisted for %s: %s", r.Job.ID, r.Job.Status)
		}
		if r.Job.ID == running.ID && (r.ResultRef == "" || r.Job.ResultType != "application/pdf") {
			t.Fatalf("binary result reference not persisted: %+v", r)
		}
	}
	if err := q.Delete(queued.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		n, _ := st.Count(ctx)
		if n == 1 || time.Now().After(deadline) {
			if n != 1 {
				t.Fatalf("delete not persisted, %d rows", n)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s := q.Stats(); s.Store != "sqlite" || s.PersistErrors != 0 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestRecoveryRequeuesAndReplays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	var hits atomic.Int32
	var mu sync.Mutex
	var ids []string
	accept := make(chan struct{})
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mu.Lock()
		ids = append(ids, r.Header.Get("Surfmonkey-Webhook-Id"))
		mu.Unlock()
		select {
		case <-accept:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer hook.Close()

	// First process: one job running, one queued, one scheduled for later,
	// one finished whose webhook could not be delivered.
	q1, st1 := newPersistentQueue(t, path, 1, 1)
	block := make(chan struct{})
	q1.Register("slow", func(ctx context.Context, job *Job) (*Result, error) {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &Result{JSON: json.RawMessage(`"done"`)}, nil
	})
	q1.Register("echo", func(ctx context.Context, job *Job) (*Result, error) { return &Result{JSON: job.Request}, nil })
	q1.Start()
	ctx := context.Background()
	finished, err := q1.Submit(ctx, SubmitOptions{Type: "echo", Request: json.RawMessage(`1`), CallbackURL: hook.URL})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, q1, finished.ID, StatusSucceeded)
	// Two attempts (retries=1) both get 503.
	deadline := time.Now().Add(10 * time.Second)
	for hits.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 failed deliveries, got %d", hits.Load())
	}
	running, _ := q1.Submit(ctx, SubmitOptions{Type: "slow", Request: json.RawMessage(`{}`)})
	waitStatus(t, q1, running.ID, StatusRunning)
	queued, _ := q1.Submit(ctx, SubmitOptions{Type: "echo", Request: json.RawMessage(`2`)})
	later := time.Now().Add(time.Hour)
	scheduled, _ := q1.Submit(ctx, SubmitOptions{Type: "echo", Request: json.RawMessage(`3`), NotBefore: &later})
	// Simulate a crash: stop without letting the running job finish.
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	q1.Stop(stopCtx)
	cancel()
	// Stop cancels the running job, which the first process records as
	// canceled; rewrite it as running to model a hard crash.
	rec := &Record{Job: &Job{ID: running.ID, Type: "slow", Status: StatusRunning, CreatedAt: running.CreatedAt, Attempt: 1}, Version: 1 << 20}
	if err := st1.Save(ctx, rec); err != nil {
		t.Fatal(err)
	}
	_ = st1.Close()

	// Second process: the finished job's webhook is replayed with the
	// remaining budget (retries were exhausted: 2 of 2 attempts). Raise the
	// budget so the replay has one more try, and make the hook accept.
	close(accept)
	st2, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Jobs
	cfg.Workers = 1
	cfg.Retention = config.Duration(time.Hour)
	cfg.CallbackRetries = 2
	q2 := New(cfg, nil, nil, "test")
	q2.SetStore(st2)
	unblock := make(chan struct{})
	q2.Register("slow", func(ctx context.Context, job *Job) (*Result, error) {
		<-unblock
		return &Result{JSON: json.RawMessage(`"done"`)}, nil
	})
	q2.Register("echo", func(ctx context.Context, job *Job) (*Result, error) { return &Result{JSON: job.Request}, nil })
	q2.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		q2.Stop(ctx)
		_ = st2.Close()
	})
	stats := q2.Stats()
	if stats.Recovered == nil || stats.Recovered.Loaded != 4 || stats.Recovered.Interrupted != 1 || stats.Recovered.Requeued != 3 || stats.Recovered.Replayed != 1 {
		t.Fatalf("recovery stats: %+v", stats.Recovered)
	}
	// The interrupted job runs again and succeeds.
	close(unblock)
	got := waitStatus(t, q2, running.ID, StatusSucceeded)
	if got.Interruptions != 1 || got.Attempt != 2 {
		t.Fatalf("interrupted job: interruptions=%d attempt=%d", got.Interruptions, got.Attempt)
	}
	waitStatus(t, q2, queued.ID, StatusSucceeded)
	if j, _ := q2.Get(scheduled.ID); j.Status != StatusQueued || j.NotBefore == nil {
		t.Fatalf("scheduled job not restored: %+v", j)
	}
	// The pending webhook was replayed: attempt 3 with the replay marker.
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if j, _ := q2.Get(finished.ID); j.Callback != nil && j.Callback.Delivered {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	j, _ := q2.Get(finished.ID)
	if j.Callback == nil || !j.Callback.Delivered || j.Callback.Attempts != 3 {
		t.Fatalf("replayed callback: %+v", j.Callback)
	}
	mu.Lock()
	last := ids[len(ids)-1]
	mu.Unlock()
	if last != finished.ID+"-3" {
		t.Fatalf("webhook id numbering did not continue: %s", last)
	}
	// The attempt is logged just after the job says it was delivered.
	var attempts []*Attempt
	for {
		attempts, err = q2.Attempts(ctx, finished.ID)
		if err != nil || len(attempts) >= 3 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || len(attempts) != 3 || !attempts[2].Replayed || !attempts[2].Delivered || attempts[0].Status != 503 {
		t.Fatalf("attempt log: %v %+v", err, attempts)
	}
}

func TestRecoveryExpiresAndMarksLostResults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	st, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	past := time.Now().Add(-time.Minute)
	expired := &Job{ID: "job_old", Type: "echo", Status: StatusSucceeded, CreatedAt: past.Add(-time.Hour), ExpiresAt: &past}
	lost := &Job{ID: "job_lost", Type: "pdf", Status: StatusSucceeded, CreatedAt: past, ResultStore: "memory", ResultType: "application/pdf", ResultSize: 3}
	failedNoCallback := &Job{ID: "job_failed", Type: "pdf", Status: StatusFailed, CreatedAt: past}
	for i, j := range []*Job{expired, lost, failedNoCallback} {
		ref := ""
		if j == lost {
			ref = "mem-ref"
		}
		if err := st.Save(ctx, &Record{Job: j, Version: int64(i + 1), ResultRef: ref}); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()
	q, st2 := newPersistentQueue(t, path, 1, 0)
	q.Register("echo", func(ctx context.Context, job *Job) (*Result, error) { return nil, nil })
	q.Register("pdf", func(ctx context.Context, job *Job) (*Result, error) { return nil, nil })
	q.Start()
	stats := q.Stats()
	if stats.Recovered == nil || stats.Recovered.Expired != 1 || stats.Recovered.ResultsLost != 1 || stats.Recovered.Loaded != 3 {
		t.Fatalf("recovery: %+v", stats.Recovered)
	}
	if _, err := q.Get("job_old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired job survived: %v", err)
	}
	j, err := q.Get("job_lost")
	if err != nil || !j.ResultExpired || j.Status != StatusSucceeded {
		t.Fatalf("lost result not marked: %v %+v", err, j)
	}
	if _, _, _, err := q.Result(ctx, "job_lost"); !errors.Is(err, ErrResultMissing) {
		t.Fatalf("result of lost job: %v", err)
	}
	if n, _ := st2.Count(ctx); n != 2 {
		t.Fatalf("expired job not removed from the store: %d rows", n)
	}
}
