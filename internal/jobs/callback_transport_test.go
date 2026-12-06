package jobs

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/outbound"
)

// queueWith makes a started queue with a runner that succeeds at once and no retries, so that a delivery that fails
// is over when its first attempt is.
func queueWith(t *testing.T, check CallbackChecker) *Queue {
	t.Helper()
	cfg := config.Default().Jobs
	cfg.Workers = 1
	cfg.CallbackRetries = 0
	cfg.CallbackTimeout = config.Duration(5 * time.Second)
	q := New(cfg, nil, check, "test")
	q.Register("ok", func(ctx context.Context, job *Job) (*Result, error) {
		return &Result{JSON: json.RawMessage(`"done"`)}, nil
	})
	q.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		q.Stop(ctx)
	})
	return q
}

func deliverTo(t *testing.T, q *Queue, target string) string {
	t.Helper()
	j, err := q.Submit(context.Background(), SubmitOptions{Type: "ok", Request: json.RawMessage(`{}`), CallbackURL: target})
	if err != nil {
		t.Fatal(err)
	}
	return j.ID
}

// settled waits until the delivery of a job has been attempted once and reports how it went.
func settled(t *testing.T, q *Queue, id string) *CallbackState {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if j, err := q.Get(id); err == nil && j.Callback != nil && j.Callback.Attempts > 0 {
			return j.Callback
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("job %s was never delivered or given up", id)
	return nil
}

// A queue that delivers one job after the other keeps one connection to its receiver. Before the connections were
// shared, the answer of the receiver was closed unread, and a connection does not survive that.
func TestWebhooksShareAConnection(t *testing.T) {
	var opened, hits atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, `{"received":true}`)
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	q := queueWith(t, nil)

	for range 6 {
		if cb := settled(t, q, deliverTo(t, q, srv.URL)); !cb.Delivered {
			t.Fatalf("not delivered: %+v", cb)
		}
	}

	if hits.Load() != 6 {
		t.Fatalf("the receiver got %d callbacks, want 6", hits.Load())
	}
	if got := opened.Load(); got != 1 {
		t.Fatalf("6 callbacks opened %d connections, want 1", got)
	}
}

// A receiver that answers with a body that is longer than what is worth reading costs the connection, and nothing else.
func TestAnAnswerOfAnyLengthIsAcceptedAsAnAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 1<<20)))
	}))
	defer srv.Close()
	q := queueWith(t, nil)

	if cb := settled(t, q, deliverTo(t, q, srv.URL)); !cb.Delivered || cb.LastStatus != 200 {
		t.Fatalf("a long answer was not taken for one: %+v", cb)
	}
}

func TestWebhooksSpeakHTTP2WhereTheReceiverDoes(t *testing.T) {
	var proto atomic.Value
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proto.Store(r.Proto)
		w.WriteHeader(http.StatusNoContent)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	q := queueWith(t, nil)
	q.SetTransport(outbound.New(outbound.Options{TLS: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}).Open())

	if cb := settled(t, q, deliverTo(t, q, srv.URL)); !cb.Delivered {
		t.Fatalf("not delivered: %+v", cb)
	}
	if got, _ := proto.Load().(string); got != "HTTP/2.0" {
		t.Fatalf("the receiver was spoken to as %q, want HTTP/2.0", got)
	}
}

// What the callback was held to when the job was submitted holds for every hop that the delivery follows: a receiver
// that redirects to a host that is not allowed does not lead the delivery there.
func TestAWebhookThatIsRedirectedToARefusedHostIsNotDelivered(t *testing.T) {
	var asked atomic.Int64
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked.Add(1) }))
	defer secret.Close()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, secret.URL+"/latest/meta-data/", http.StatusTemporaryRedirect)
	}))
	defer front.Close()
	refused := strings.TrimPrefix(secret.URL, "http://")
	q := queueWith(t, func(_ context.Context, u string) error {
		if strings.Contains(u, refused) {
			return errors.New("host resolves to link-local address 169.254.169.254")
		}
		return nil
	})

	cb := settled(t, q, deliverTo(t, q, front.URL))

	if cb.Delivered || !strings.Contains(cb.LastError, "redirect rejected") || !strings.Contains(cb.LastError, "link-local") {
		t.Fatalf("a redirect to a refused host ended in %+v", cb)
	}
	if asked.Load() != 0 {
		t.Fatalf("the refused host was asked %d times", asked.Load())
	}
}

func TestAWebhookThatIsRedirectedToAnAllowedHostArrivesWithItsBody(t *testing.T) {
	got := make(chan string, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- r.Method + " " + string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/hook", http.StatusTemporaryRedirect)
	}))
	defer front.Close()
	var checked atomic.Int64
	q := queueWith(t, func(context.Context, string) error { checked.Add(1); return nil })

	if cb := settled(t, q, deliverTo(t, q, front.URL)); !cb.Delivered {
		t.Fatalf("not delivered: %+v", cb)
	}
	select {
	case body := <-got:
		if !strings.HasPrefix(body, "POST ") || !strings.Contains(body, `"status":"succeeded"`) {
			t.Fatalf("the redirected callback arrived as %q", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the redirected callback never arrived")
	}
	// The URL of the job when it was submitted, and the hop.
	if checked.Load() != 2 {
		t.Fatalf("the checker was asked %d times, want 2", checked.Load())
	}
}

func TestAWebhookThatIsRedirectedInACircleStops(t *testing.T) {
	var hits atomic.Int64
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, srv.URL+"/again", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	q := queueWith(t, nil)

	cb := settled(t, q, deliverTo(t, q, srv.URL))

	if cb.Delivered || !strings.Contains(cb.LastError, "redirected more than") {
		t.Fatalf("a circle of redirects ended in %+v", cb)
	}
	if hits.Load() > maxCallbackRedirects+1 {
		t.Fatalf("followed %d redirects", hits.Load())
	}
}
