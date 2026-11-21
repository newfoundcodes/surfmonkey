package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/telemetry"
)

// installTestTracer makes the global tracer provider record into memory
// for the duration of a test.
func installTestTracer(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp), sdktrace.WithSampler(sdktrace.AlwaysSample()))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	if _, err := telemetry.Setup(context.Background(), telemetry.Options{Exporter: "none"}, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prev)
	})
	return exp
}

// waitSpan returns the first finished span called name, waiting for it to
// end.
func waitSpan(t *testing.T, exp *tracetest.InMemoryExporter, name string) tracetest.SpanStub {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		for _, sp := range exp.GetSpans() {
			if sp.Name == name {
				return sp
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("span %s did not finish", name)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestAPITracing renders a page with an incoming traceparent and checks the
// span tree: the server span continues the caller's trace and carries the
// slot wait, the navigation and the capture as children; the response and
// problems quote the trace id; a submitted job and its webhook continue it.
func TestAPITracing(t *testing.T) {
	exp := installTestTracer(t)
	var mu sync.Mutex
	seenTraceparent := map[string]string{}
	hooks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenTraceparent[r.URL.Path] = r.Header.Get("traceparent")
		mu.Unlock()
		if r.URL.Path == "/page" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<title>traced</title><p>hello</p>")
			return
		}
		w.WriteHeader(204)
	}))
	defer hooks.Close()
	h := startAPIWith(t, func(c *config.Config) {
		c.Telemetry.Tracing.Enabled = true
		c.Telemetry.Tracing.PropagateToTargets = true
		c.Jobs.AllowedCallbacks = []string{"*"}
	})
	// The engine was built before the flag mattered in startAPIWith; set it
	// on the running engine for this test.
	h.srv.engine.SetPropagateTrace(true)

	const incoming = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	req, _ := http.NewRequest("POST", h.base+"/api/v1/screenshot", strings.NewReader(`{"url":"`+hooks.URL+`/page"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("traceparent", incoming)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("screenshot: %d", resp.StatusCode)
	}
	if got := resp.Header.Get("X-Trace-ID"); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("X-Trace-ID %q", got)
	}
	if tp := resp.Header.Get("traceparent"); !strings.HasPrefix(tp, "00-4bf92f3577b34da6a3ce929d0e0e4736-") || strings.Contains(tp, "00f067aa0ba902b7") {
		t.Fatalf("response traceparent %q should name the server span", tp)
	}
	st := resp.Header.Get("Server-Timing")
	for _, want := range []string{"slot;dur=", "setup;dur=", "nav;dur=", "capture;dur=", "total;dur="} {
		if !strings.Contains(st, want) {
			t.Errorf("Server-Timing lacks %s: %q", want, st)
		}
	}
	// The target site received the trace.
	mu.Lock()
	pageTP := seenTraceparent["/page"]
	mu.Unlock()
	if !strings.HasPrefix(pageTP, "00-4bf92f3577b34da6a3ce929d0e0e4736-") {
		t.Fatalf("target did not receive the traceparent: %q", pageTP)
	}

	// The server span ends after the response is written, so the client can
	// be ahead of it.
	waitSpan(t, exp, "screenshot")
	spans := exp.GetSpans()
	byName := map[string][]tracetest.SpanStub{}
	for _, sp := range spans {
		byName[sp.Name] = append(byName[sp.Name], sp)
	}
	server := byName["screenshot"]
	if len(server) != 1 {
		names := make([]string, 0, len(spans))
		for _, sp := range spans {
			names = append(names, sp.Name)
		}
		t.Fatalf("server span: %v", names)
	}
	root := server[0]
	if root.SpanContext.TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" || root.Parent.SpanID().String() != "00f067aa0ba902b7" || root.SpanKind != trace.SpanKindServer {
		t.Fatalf("server span does not continue the caller's trace: %+v", root.SpanContext)
	}
	for _, child := range []string{"slot.wait", "browser.navigate", "browser.screenshot"} {
		sp := byName[child]
		if len(sp) == 0 {
			t.Fatalf("missing span %s", child)
		}
		if sp[0].SpanContext.TraceID() != root.SpanContext.TraceID() {
			t.Fatalf("%s is in another trace", child)
		}
	}
	nav := byName["browser.navigate"][0]
	attrs := map[string]string{}
	for _, a := range nav.Attributes {
		attrs[string(a.Key)] = a.Value.String()
	}
	if attrs["http.response.status_code"] != "200" || !strings.HasSuffix(attrs["url.full"], "/page") {
		t.Fatalf("navigate attributes: %v", attrs)
	}
	if nav.Parent.SpanID() != root.SpanContext.SpanID() {
		t.Fatalf("navigate should be a child of the server span")
	}

	// Problems carry the trace id.
	req, _ = http.NewRequest("POST", h.base+"/api/v1/screenshot", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("traceparent", incoming)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, 2048)
	n, _ := resp.Body.Read(body)
	resp.Body.Close()
	if !strings.Contains(string(body[:n]), `"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"`) {
		t.Fatalf("problem lacks the trace id: %s", body[:n])
	}

	// A job continues the submitting trace and tells the webhook receiver.
	exp.Reset()
	req, _ = http.NewRequest("POST", h.base+"/api/v1/jobs", strings.NewReader(`{"type":"content","request":{"url":"`+hooks.URL+`/page"},"callbackUrl":"`+hooks.URL+`/hook"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("traceparent", incoming)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 202 && resp.StatusCode != 201 {
		t.Fatalf("job submit: %d", resp.StatusCode)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		hookTP := seenTraceparent["/hook"]
		mu.Unlock()
		if hookTP != "" {
			if !strings.HasPrefix(hookTP, "00-4bf92f3577b34da6a3ce929d0e0e4736-") {
				t.Fatalf("webhook traceparent %q", hookTP)
			}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	jobSpan := waitSpan(t, exp, "job.run")
	jobRun := &jobSpan
	if jobRun.SpanContext.TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" || jobRun.SpanKind != trace.SpanKindConsumer {
		t.Fatalf("job.run span: %+v", jobRun)
	}
}
