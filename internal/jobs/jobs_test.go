package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func newQueue(t *testing.T, workers int) *Queue {
	t.Helper()
	cfg := config.Default().Jobs
	cfg.Workers = workers
	cfg.Retention = config.Duration(time.Hour)
	cfg.CallbackRetries = 1
	cfg.CallbackTimeout = config.Duration(2 * time.Second)
	q := New(cfg, nil, nil, "test")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		q.Stop(ctx)
	})
	return q
}

func waitStatus(t *testing.T, q *Queue, id string, want Status) *Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, err := q.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == want {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	j, _ := q.Get(id)
	t.Fatalf("job %s did not reach %s (is %s)", id, want, j.Status)
	return nil
}

func TestSubmitAndSucceed(t *testing.T) {
	q := newQueue(t, 2)
	q.Register("echo", func(ctx context.Context, job *Job) (*Result, error) {
		return &Result{JSON: job.Request}, nil
	})
	q.Register("bin", func(ctx context.Context, job *Job) (*Result, error) {
		return &Result{Data: []byte{1, 2, 3}, ContentType: "application/octet-stream", Extension: "bin"}, nil
	})
	q.Start()
	j, err := q.Submit(context.Background(), SubmitOptions{Type: "echo", Request: json.RawMessage(`{"a":1}`), Metadata: map[string]string{"k": "v"}})
	if err != nil {
		t.Fatal(err)
	}
	done := waitStatus(t, q, j.ID, StatusSucceeded)
	if string(done.Result) != `{"a":1}` || done.Metadata["k"] != "v" || done.FinishedAt == nil || done.ExpiresAt == nil {
		t.Fatalf("unexpected job %+v", done)
	}
	data, ct, ext, err := q.Result(context.Background(), j.ID)
	if err != nil || ct != "application/json" || ext != "json" || string(data) != `{"a":1}` {
		t.Fatalf("result: %s %s %s %v", data, ct, ext, err)
	}
	b, _ := q.Submit(context.Background(), SubmitOptions{Type: "bin", Request: json.RawMessage(`{}`)})
	waitStatus(t, q, b.ID, StatusSucceeded)
	data, ct, ext, err = q.Result(context.Background(), b.ID)
	if err != nil || ct != "application/octet-stream" || ext != "bin" || len(data) != 3 {
		t.Fatalf("binary result: %v %s %s", err, ct, ext)
	}
	if _, err := q.Submit(context.Background(), SubmitOptions{Type: "nope"}); err == nil {
		t.Fatal("unknown type must fail")
	}
	st := q.Stats()
	if st.Submitted != 2 || st.Succeeded != 2 || st.Retained != 2 {
		t.Fatalf("stats %+v", st)
	}
	if len(q.List("", "", 0)) != 2 || len(q.List(StatusSucceeded, "echo", 0)) != 1 {
		t.Fatal("list filters")
	}
	if len(q.Types()) != 2 {
		t.Fatal("types")
	}
}

// The clock of Windows steps in milliseconds, so jobs submitted back to back can read the same time.
func TestCreationTimesOfOneClockStepStayApart(t *testing.T) {
	q := newQueue(t, 1)
	now := time.Now()
	if first, second := q.created(now), q.created(now); !second.After(first) {
		t.Fatalf("two jobs of one clock step were created at %v and %v", first, second)
	}
}

type codedErr struct{}

func (codedErr) Error() string     { return "boom" }
func (codedErr) ErrorCode() string { return "custom_code" }
func (codedErr) ErrorDetails() any { return map[string]int{"x": 1} }

func TestFailureAndCancel(t *testing.T) {
	q := newQueue(t, 1)
	started := make(chan struct{})
	q.Register("fail", func(ctx context.Context, job *Job) (*Result, error) { return nil, codedErr{} })
	q.Register("slow", func(ctx context.Context, job *Job) (*Result, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	q.Register("panic", func(ctx context.Context, job *Job) (*Result, error) { panic("oops") })
	q.Start()
	f, _ := q.Submit(context.Background(), SubmitOptions{Type: "fail", Request: json.RawMessage(`{}`)})
	done := waitStatus(t, q, f.ID, StatusFailed)
	if done.Error == nil || done.Error.Code != "custom_code" || done.Error.Message != "boom" {
		t.Fatalf("error info %+v", done.Error)
	}
	if _, _, _, err := q.Result(context.Background(), f.ID); err == nil {
		t.Fatal("result of failed job must error")
	}
	s, _ := q.Submit(context.Background(), SubmitOptions{Type: "slow", Request: json.RawMessage(`{}`)})
	<-started
	if _, err := q.Cancel(s.ID); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, q, s.ID, StatusCanceled)
	p, _ := q.Submit(context.Background(), SubmitOptions{Type: "panic", Request: json.RawMessage(`{}`)})
	done = waitStatus(t, q, p.ID, StatusFailed)
	if done.Error == nil || done.Error.Code != "internal_error" {
		t.Fatalf("panic should fail the job as an unexpected failure: %+v", done.Error)
	}
	if err := q.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Get(p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted job should be gone")
	}
}

func TestCancelQueued(t *testing.T) {
	q := newQueue(t, 1)
	block := make(chan struct{})
	q.Register("block", func(ctx context.Context, job *Job) (*Result, error) {
		<-block
		return &Result{JSON: json.RawMessage("1")}, nil
	})
	q.Start()
	first, _ := q.Submit(context.Background(), SubmitOptions{Type: "block", Request: json.RawMessage(`{}`)})
	time.Sleep(50 * time.Millisecond)
	second, _ := q.Submit(context.Background(), SubmitOptions{Type: "block", Request: json.RawMessage(`{}`)})
	j, err := q.Cancel(second.ID)
	if err != nil || j.Status != StatusCanceled {
		t.Fatalf("cancel queued: %v %+v", err, j)
	}
	close(block)
	waitStatus(t, q, first.ID, StatusSucceeded)
}

func TestQueueFull(t *testing.T) {
	cfg := config.Default().Jobs
	cfg.QueueSize = 1
	cfg.Workers = 1
	q := New(cfg, nil, nil, "test")
	q.Register("x", func(ctx context.Context, job *Job) (*Result, error) { return &Result{}, nil })
	// Not started: jobs accumulate in the queue.
	if _, err := q.Submit(context.Background(), SubmitOptions{Type: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Submit(context.Background(), SubmitOptions{Type: "x"}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("expected ErrQueueFull, got %v", err)
	}
}

func TestCallback(t *testing.T) {
	var mu sync.Mutex
	var calls int
	var received Job
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Surfmonkey-Event") != "job.succeeded" {
			t.Errorf("event header %q", r.Header.Get("X-Surfmonkey-Event"))
		}
		var body Job
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls++
		received = body
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer srv.Close()
	q := newQueue(t, 1)
	q.Register("ok", func(ctx context.Context, job *Job) (*Result, error) {
		return &Result{JSON: json.RawMessage(`"done"`)}, nil
	})
	q.Start()
	j, err := q.Submit(context.Background(), SubmitOptions{Type: "ok", Request: json.RawMessage(`{}`), CallbackURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() (int, Job) {
		mu.Lock()
		defer mu.Unlock()
		return calls, received
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		n, _ := snapshot()
		if n > 0 || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n, got := snapshot(); n != 1 || got.ID != j.ID || got.Status != StatusSucceeded {
		t.Fatalf("callback not delivered: calls=%d received=%+v", n, got)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := q.Get(j.ID)
		if got.Callback != nil && got.Callback.Delivered {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("callback state not recorded")
}

func TestCallbackCheckerRejects(t *testing.T) {
	cfg := config.Default().Jobs
	q := New(cfg, nil, func(ctx context.Context, url string) error { return errors.New("nope") }, "test")
	q.Register("x", func(ctx context.Context, job *Job) (*Result, error) { return &Result{}, nil })
	if _, err := q.Submit(context.Background(), SubmitOptions{Type: "x", CallbackURL: "http://evil"}); err == nil {
		t.Fatal("callback checker should reject")
	}
}

func TestPurge(t *testing.T) {
	q := newQueue(t, 1)
	q.Register("x", func(ctx context.Context, job *Job) (*Result, error) { return &Result{JSON: json.RawMessage("1")}, nil })
	q.Start()
	j, _ := q.Submit(context.Background(), SubmitOptions{Type: "x", Request: json.RawMessage(`{}`)})
	waitStatus(t, q, j.ID, StatusSucceeded)
	if n := q.Purge(time.Now()); n != 0 {
		t.Fatalf("nothing should expire yet, purged %d", n)
	}
	if n := q.Purge(time.Now().Add(2 * time.Hour)); n != 1 {
		t.Fatalf("expected 1 purged, got %d", n)
	}
}

func TestSchedulingAndDeadlines(t *testing.T) {
	q := newQueue(t, 1)
	var started sync.Map
	q.Register("quick", func(ctx context.Context, job *Job) (*Result, error) {
		started.Store(job.ID, time.Now())
		return &Result{JSON: json.RawMessage(`{"ok":true}`)}, nil
	})
	q.Register("slow", func(ctx context.Context, job *Job) (*Result, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
			return &Result{JSON: json.RawMessage(`{}`)}, nil
		}
	})
	q.Start()
	// notBefore delays the start.
	soon := time.Now().Add(700 * time.Millisecond)
	delayed, err := q.Submit(context.Background(), SubmitOptions{Type: "quick", Request: json.RawMessage(`{}`), NotBefore: &soon})
	if err != nil {
		t.Fatal(err)
	}
	if delayed.NotBefore == nil {
		t.Fatal("notBefore not recorded")
	}
	immediate, err := q.Submit(context.Background(), SubmitOptions{Type: "quick", Request: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, q, immediate.ID, StatusSucceeded)
	if j, _ := q.Get(delayed.ID); j.Status != StatusQueued {
		t.Fatalf("delayed job ran early: %s", j.Status)
	}
	done := waitStatus(t, q, delayed.ID, StatusSucceeded)
	if v, ok := started.Load(delayed.ID); !ok || v.(time.Time).Before(soon.Add(-50*time.Millisecond)) {
		t.Fatalf("delayed job started too early: %v (notBefore %v)", v, soon)
	}
	if done.StartedAt == nil || done.StartedAt.Before(soon.Add(-50*time.Millisecond)) {
		t.Fatalf("startedAt %v before notBefore %v", done.StartedAt, soon)
	}
	// A running job is interrupted at its deadline.
	dl := time.Now().Add(400 * time.Millisecond)
	slow, err := q.Submit(context.Background(), SubmitOptions{Type: "slow", Request: json.RawMessage(`{}`), Deadline: &dl})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitStatus(t, q, slow.ID, StatusFailed)
	if failed.Error == nil || failed.Error.Code != "deadline_exceeded" {
		t.Fatalf("deadline error: %+v", failed.Error)
	}
	// A queued job whose deadline passes never starts.
	blocker, _ := q.Submit(context.Background(), SubmitOptions{Type: "slow", Request: json.RawMessage(`{}`)})
	time.Sleep(50 * time.Millisecond) // let the blocker occupy the single worker
	short := time.Now().Add(300 * time.Millisecond)
	stale, err := q.Submit(context.Background(), SubmitOptions{Type: "quick", Request: json.RawMessage(`{}`), Deadline: &short})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := q.Cancel(blocker.ID); err != nil {
		t.Fatal(err)
	}
	expired := waitStatus(t, q, stale.ID, StatusFailed)
	if expired.Error == nil || expired.Error.Code != "deadline_exceeded" || expired.StartedAt != nil {
		t.Fatalf("expired job: %+v", expired)
	}
	// Validation.
	past := time.Now().Add(-time.Second)
	if _, err := q.Submit(context.Background(), SubmitOptions{Type: "quick", Request: json.RawMessage(`{}`), Deadline: &past}); err == nil {
		t.Fatal("past deadline accepted")
	}
	far := time.Now().Add(48 * time.Hour)
	if _, err := q.Submit(context.Background(), SubmitOptions{Type: "quick", Request: json.RawMessage(`{}`), NotBefore: &far}); err == nil {
		t.Fatal("notBefore beyond maxDelay accepted")
	}
}

func TestSignedCallbacks(t *testing.T) {
	received := make(chan *http.Request, 1)
	bodies := make(chan []byte, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 1<<16)
		n, _ := r.Body.Read(buf)
		bodies <- buf[:n]
		received <- r
		w.WriteHeader(204)
	}))
	defer srv.Close()
	cfg := config.Default().Jobs
	cfg.Workers = 1
	cfg.WebhookSecret = "global-secret"
	cfg.CallbackRetries = 0
	q := New(cfg, nil, nil, "test")
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		q.Stop(ctx)
	}()
	q.Register("quick", func(ctx context.Context, job *Job) (*Result, error) {
		return &Result{JSON: json.RawMessage(`{"ok":true}`)}, nil
	})
	q.Start()
	job, err := q.Submit(context.Background(), SubmitOptions{Type: "quick", Request: json.RawMessage(`{}`), CallbackURL: srv.URL, CallbackSecret: "per-job"})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, q, job.ID, StatusSucceeded)
	select {
	case r := <-received:
		body := <-bodies
		sig := r.Header.Get("Surfmonkey-Signature")
		if sig == "" || r.Header.Get("Surfmonkey-Webhook-Id") != job.ID+"-1" {
			t.Fatalf("headers: %v", r.Header)
		}
		if err := Verify("per-job", sig, body, time.Now(), 5*time.Minute); err != nil {
			t.Fatalf("verify with the job secret: %v", err)
		}
		if err := Verify("global-secret", sig, body, time.Now(), 5*time.Minute); err == nil {
			t.Fatal("the global secret must not verify a per-job signature")
		}
		if err := Verify("per-job", sig, append(body, ' '), time.Now(), 5*time.Minute); err == nil {
			t.Fatal("tampered body verified")
		}
		if err := Verify("per-job", sig, body, time.Now().Add(time.Hour), 5*time.Minute); err == nil {
			t.Fatal("stale timestamp accepted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("callback not delivered")
	}
	// Global secret applies when the job has none.
	job2, _ := q.Submit(context.Background(), SubmitOptions{Type: "quick", Request: json.RawMessage(`{}`), CallbackURL: srv.URL})
	waitStatus(t, q, job2.ID, StatusSucceeded)
	select {
	case r := <-received:
		body := <-bodies
		if err := Verify("global-secret", r.Header.Get("Surfmonkey-Signature"), body, time.Now(), time.Minute); err != nil {
			t.Fatalf("global secret: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second callback not delivered")
	}
	if got := Sign("s", 1700000000, []byte(`{"a":1}`)); !strings.HasPrefix(got, "t=1700000000,v1=") || len(got) != len("t=1700000000,v1=")+64 {
		t.Fatalf("signature shape: %s", got)
	}
}
