package api

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func TestRedactBody(t *testing.T) {
	in := `{"url":"https://user:pw@example.com/x","headers":{"Authorization":"Bearer abc","X-Trace":"keep"},"credentials":{"username":"u","password":"p"},"html":"` + strings.Repeat("a", 700) + `","callbackSecret":"s","nested":[{"token":"t","ok":1}]}`
	out := redactBody([]byte(in))
	for _, bad := range []string{"Bearer abc", `"pw"`, "user:pw", `"username":"u"`, `"s"`, `"t"`} {
		if strings.Contains(out, bad) {
			t.Errorf("secret %q survived: %s", bad, out)
		}
	}
	for _, good := range []string{`"X-Trace":"keep"`, `"ok":1`, "***", "…(700 bytes)", "https://***:***@example.com/x"} {
		if !strings.Contains(out, good) {
			t.Errorf("missing %q in %s", good, out)
		}
	}
	// A body cut mid-way is redacted as text.
	cut := redactBody([]byte(`{"url":"https://example.com","password":"hunter2","apiKey":"k1234","next":{"x`))
	if strings.Contains(cut, "hunter2") || strings.Contains(cut, "k1234") || !strings.Contains(cut, `"password":"***"`) {
		t.Fatalf("truncated body: %s", cut)
	}
	if redactBody([]byte{0xff, 0xfe, 0x00}) != "<binary>" {
		t.Fatal("binary body")
	}
	if q := redactQuery("url=https%3A%2F%2Fexample.com&token=abc&api_key=k"); strings.Contains(q, "abc") || strings.Contains(q, "api_key=k") || !strings.Contains(q, "example.com") {
		t.Fatalf("query: %s", q)
	}
}

// TestRequestSampling logs the redacted body of a failing request and of a
// slow one, and nothing for ordinary requests.
func TestRequestSampling(t *testing.T) {
	var logs bytes.Buffer
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Logging.Sampling = config.SamplingConfig{Enabled: true, SlowThreshold: config.Duration(50 * time.Millisecond), SlowRate: 1, FailureRate: 1, MaxBodyBytes: 64}
	cfg.Jobs.Enabled = false
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Config: cfg, Engine: eng, Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	shutDownAtEnd(t, srv)
	h := srv.Handler()
	// Without a browser, a render fails with 503 browser_unavailable: a 5xx.
	body := `{"url":"https://example.com/page","headers":{"Authorization":"Bearer topsecret","X-Pad":"` + strings.Repeat("x", 200) + `"}}`
	rec := do(t, h, "POST", "/api/v1/content", body, nil)
	if rec.Code < 500 {
		t.Fatalf("expected a 5xx without a browser, got %d", rec.Code)
	}
	out := logs.String()
	if !strings.Contains(out, `"msg":"request sample"`) || !strings.Contains(out, `"reason":"failure"`) {
		t.Fatalf("no sample logged: %s", out)
	}
	if strings.Contains(out, "topsecret") {
		t.Fatalf("secret leaked into the sample: %s", out)
	}
	if !strings.Contains(out, `"bodyTruncated":true`) || !strings.Contains(out, `"bodyBytes":`+itoa(len(body))) {
		t.Fatalf("truncation not reported: %s", out)
	}
	// Ordinary requests are not sampled.
	logs.Reset()
	do(t, h, "GET", "/api/v1/capabilities", "", nil)
	if strings.Contains(logs.String(), "request sample") {
		t.Fatal("fast successful request sampled")
	}
	// A slow handler trips the slow sampler (a reference endpoint wrapped in
	// a sleep stands in for a slow render).
	logs.Reset()
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		time.Sleep(80 * time.Millisecond)
		w.WriteHeader(200)
	})
	wrapped := srv.wrap(slow)
	req := httptest.NewRequest("POST", "/api/v1/slow", strings.NewReader(`{"password":"pw","q":1}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	wrapped.ServeHTTP(rr, req)
	out = logs.String()
	if !strings.Contains(out, `"reason":"slow"`) || strings.Contains(out, `pw`) || !strings.Contains(out, `\"q\":1`) {
		t.Fatalf("slow sample: %s", out)
	}
	// With sampling off nothing is kept.
	off := srv.cfg.Logging.Sampling
	off.Enabled = false
	srv.sampling.Store(&off)
	logs.Reset()
	do(t, h, "POST", "/api/v1/content", body, nil)
	if strings.Contains(logs.String(), "request sample") {
		t.Fatal("sampled while disabled")
	}
}
