package mcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPCaller(t *testing.T) {
	var got struct {
		method, path, contentType, accept, agent, key, other, body string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.method, got.path, got.body = r.Method, r.URL.Path, string(b)
		got.contentType, got.accept, got.agent = r.Header.Get("Content-Type"), r.Header.Get("Accept"), r.Header.Get("User-Agent")
		got.key, got.other = r.Header.Get("X-API-Key"), r.Header.Get("Authorization")
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":"rate_limited"}`))
	}))
	defer srv.Close()

	c := &HTTPCaller{BaseURL: srv.URL + "/", Key: "sm_secret", UserAgent: "surfmonkey-mcp/1"}
	resp, err := c.Do(context.Background(), "POST", "/api/v1/text", []byte(`{"url":"https://example.test/"}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 429 || resp.Header.Get("Retry-After") != "3" || string(resp.Body) != `{"code":"rate_limited"}` {
		t.Errorf("response = %+v: an error status is an answer, not a failure", resp)
	}
	if got.method != "POST" || got.path != "/api/v1/text" || got.body != `{"url":"https://example.test/"}` {
		t.Errorf("request = %+v (a trailing slash of the base address must not double)", got)
	}
	if got.contentType != "application/json" || got.accept != "application/json" || got.agent != "surfmonkey-mcp/1" || got.key != "sm_secret" {
		t.Errorf("headers = %+v", got)
	}

	// Another header for the key.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.key, got.other = r.Header.Get("X-API-Key"), r.Header.Get("X-Custom-Key")
	}))
	defer srv2.Close()
	if _, err := (&HTTPCaller{BaseURL: srv2.URL, Key: "k", KeyHeader: "X-Custom-Key"}).Do(context.Background(), "GET", "/health", nil); err != nil {
		t.Fatal(err)
	}
	if got.key != "" || got.other != "k" {
		t.Errorf("the key went to %q / %q", got.key, got.other)
	}

	// No key, no header; no body, no content type.
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.key, got.contentType = r.Header.Get("X-API-Key"), r.Header.Get("Content-Type")
	}))
	defer srv3.Close()
	if _, err := (&HTTPCaller{BaseURL: srv3.URL}).Do(context.Background(), "GET", "/health", nil); err != nil {
		t.Fatal(err)
	}
	if got.key != "" || got.contentType != "" {
		t.Errorf("headers = %+v", got)
	}
}

func TestHTTPCallerFailures(t *testing.T) {
	// A server that is not there.
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := (&HTTPCaller{BaseURL: url}).Do(context.Background(), "GET", "/health", nil); err == nil {
		t.Error("no error for a server that is not there")
	}

	// A call that is cancelled stops.
	block := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := (&HTTPCaller{BaseURL: slow.URL}).Do(ctx, "GET", "/slow", nil)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second {
		t.Errorf("err = %v", err)
	}

	// A bad address.
	if _, err := (&HTTPCaller{BaseURL: "://bad"}).Do(context.Background(), "GET", "/x", nil); err == nil {
		t.Error("no error for a bad address")
	}
}

func TestHTTPCallerLimit(t *testing.T) {
	defer func(old int) { maxResponseBytes = old }(maxResponseBytes)
	maxResponseBytes = 1 << 10
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := 1 << 10
		if r.URL.Path == "/big" {
			n++
		}
		_, _ = w.Write([]byte(strings.Repeat("x", n)))
	}))
	defer srv.Close()
	c := &HTTPCaller{BaseURL: srv.URL}
	if resp, err := c.Do(context.Background(), "GET", "/exact", nil); err != nil || len(resp.Body) != 1<<10 {
		t.Errorf("an answer of exactly the limit: err = %v", err)
	}
	if _, err := c.Do(context.Background(), "GET", "/big", nil); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("an answer over the limit: err = %v", err)
	}
}

type ctxKey struct{}

func TestHandlerCaller(t *testing.T) {
	var starts atomic.Int32
	var seen *http.Request
	var seenBody string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		b, _ := io.ReadAll(r.Body)
		seenBody = string(b)
		if _, ok := w.(http.Flusher); !ok {
			t.Error("the writer cannot flush, so a handler that flushes would fail")
		}
		w.Header().Set("X-Test", "1")
		_, _ = io.WriteString(w, `{"ok":true}`) // no WriteHeader: the status is 200
	})
	c := &HandlerCaller{
		Handler:   func(context.Context) (http.Handler, error) { starts.Add(1); return handler, nil },
		Key:       "sm_key",
		UserAgent: "surfmonkey-mcp/1",
	}
	if starts.Load() != 0 {
		t.Fatal("the handler was asked for before a request")
	}
	ctx := context.WithValue(context.Background(), ctxKey{}, "marker")
	resp, err := c.Do(ctx, "POST", "/api/v1/text?x=1", []byte(`{"url":"u"}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || resp.Header.Get("X-Test") != "1" || string(resp.Body) != `{"ok":true}` {
		t.Errorf("response = %+v", resp)
	}
	if seen.Method != "POST" || seen.URL.Path != "/api/v1/text" || seen.URL.RawQuery != "x=1" || seen.Host != "localhost" || seen.RequestURI != "/api/v1/text?x=1" {
		t.Errorf("request = %s %s host=%s uri=%s", seen.Method, seen.URL, seen.Host, seen.RequestURI)
	}
	if seen.RemoteAddr != "127.0.0.1:0" {
		t.Errorf("RemoteAddr = %q: the caller is the local operator", seen.RemoteAddr)
	}
	if seenBody != `{"url":"u"}` || seen.Header.Get("Content-Type") != "application/json" || seen.Header.Get("X-API-Key") != "sm_key" || seen.Header.Get("User-Agent") != "surfmonkey-mcp/1" {
		t.Errorf("body = %q, headers = %v", seenBody, seen.Header)
	}
	if seen.Context().Value(ctxKey{}) != "marker" {
		t.Error("the handler does not see the context of the call")
	}
	if _, err := c.Do(context.Background(), "GET", "/health", nil); err != nil || seen.ContentLength != 0 {
		t.Errorf("a request without a body: err = %v, length = %d", err, seen.ContentLength)
	}
	if starts.Load() != 2 {
		t.Errorf("the handler was asked for %d times, once per request is the contract (the caller caches)", starts.Load())
	}
}

func TestHandlerCallerStatuses(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/twice":
			w.WriteHeader(http.StatusTeapot)
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "short and stout")
		case "/empty":
			// nothing written at all
		case "/nobody":
			w.WriteHeader(http.StatusNoContent)
		}
	})
	c := &HandlerCaller{Handler: func(context.Context) (http.Handler, error) { return handler, nil }}
	for path, want := range map[string]int{"/twice": 418, "/empty": 200, "/nobody": 204} {
		resp, err := c.Do(context.Background(), "GET", path, nil)
		if err != nil || resp.Status != want {
			t.Errorf("%s: status = %v (err %v), want %d", path, resp, err, want)
		}
	}
}

func TestHandlerCallerStartFailureIsRetried(t *testing.T) {
	var attempts atomic.Int32
	c := &HandlerCaller{Handler: func(context.Context) (http.Handler, error) {
		if attempts.Add(1) == 1 {
			return nil, errors.New("the browser did not start")
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "up") }), nil
	}}
	if _, err := c.Do(context.Background(), "GET", "/x", nil); err == nil || !strings.Contains(err.Error(), "did not start") {
		t.Errorf("first call: err = %v", err)
	}
	resp, err := c.Do(context.Background(), "GET", "/x", nil)
	if err != nil || string(resp.Body) != "up" {
		t.Errorf("second call: %v, %v", resp, err)
	}
}

func TestHandlerCallerLimit(t *testing.T) {
	defer func(old int) { maxResponseBytes = old }(maxResponseBytes)
	maxResponseBytes = 1 << 10
	c := &HandlerCaller{Handler: func(context.Context) (http.Handler, error) {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for i := 0; i < 4; i++ {
				if _, err := w.Write([]byte(strings.Repeat("x", 512))); err != nil {
					return // as a handler does when the client is gone
				}
			}
		}), nil
	}}
	if _, err := c.Do(context.Background(), "GET", "/big", nil); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("err = %v", err)
	}
}

func TestHandlerCallerCancellation(t *testing.T) {
	c := &HandlerCaller{Handler: func(context.Context) (http.Handler, error) {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			w.WriteHeader(http.StatusServiceUnavailable)
		}), nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	done := make(chan *Response, 1)
	go func() { resp, _ := c.Do(ctx, "GET", "/slow", nil); done <- resp }()
	select {
	case resp := <-done:
		if resp == nil || resp.Status != 503 {
			t.Errorf("response = %+v", resp)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call did not end when its context did")
	}
}
