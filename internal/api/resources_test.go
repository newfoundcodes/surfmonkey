package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestResourceGuardRefusesNewWork trips the disk guard with an impossible
// threshold and checks readiness, refusals, the admin view and the job gate
// without needing a browser: refusals happen before any browser work.
func TestResourceGuardRefusesNewWork(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) {
		c.Limits.Guards.MinFreeDiskBytes = 1 << 62
		c.Jobs.Workers = 1
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	get := func(method, path string, want int) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, nil)
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
			req.Body = http.NoBody
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 4096)
		n, _ := resp.Body.Read(buf)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, resp.StatusCode, want, buf[:n])
		}
		return resp, string(buf[:n])
	}
	// Readiness fails with the reason; liveness does not care.
	_, body := get("GET", "/readyz", 503)
	if !strings.Contains(body, `"resources"`) || !strings.Contains(body, "minimum") {
		t.Fatalf("readyz body: %s", body)
	}
	get("GET", "/livez", 200)
	// New work is refused with Retry-After before touching the browser;
	// operations on existing sessions pass through (and 404 here).
	resp, body := get("GET", "/api/v1/metadata?url=https://example.com", 503)
	if resp.Header.Get("Retry-After") == "" || !strings.Contains(body, "insufficient_resources") {
		t.Fatalf("one-shot refusal: %v %s", resp.Header, body)
	}
	get("POST", "/api/v1/sessions", 503)
	get("POST", "/api/v1/jobs", 503)
	get("GET", "/api/v1/sessions/s_missing/pages/p_missing/title", 404)
	// Admin view and manual sample.
	_, body = get("GET", "/api/v1/admin/resources", 200)
	if !strings.Contains(body, `"ok":false`) || !strings.Contains(body, `"tripped":true`) {
		t.Fatalf("admin resources: %s", body)
	}
	get("POST", "/api/v1/admin/resources/sample", 200)
	// The job workers pause instead of failing queued jobs.
	srv.jobs.Start()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !srv.jobs.Stats().Paused {
		time.Sleep(20 * time.Millisecond)
	}
	if !srv.jobs.Stats().Paused {
		t.Fatal("job workers did not pause while the guard is tripped")
	}
	if !strings.Contains(string(srv.SpecJSON()), "insufficient_resources") {
		t.Fatal("error code missing from the OpenAPI document")
	}
}
