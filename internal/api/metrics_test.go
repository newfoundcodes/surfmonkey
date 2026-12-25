package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestAPIMetricsCoverage renders, submits a job with a webhook and trips the
// URL policy, then checks that the new collectors report it: runtime and
// process series, navigation histograms by waitUntil, request and response
// bytes, job queue latency and outcomes, webhook deliveries, policy denials
// by reason, per-instance browser memory and directory usage.
func TestAPIMetricsCoverage(t *testing.T) {
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/fail") {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(204)
	}))
	defer hook.Close()
	h := startAPIWith(t, func(c *config.Config) {
		c.Jobs.AllowedCallbacks = []string{"*"}
		c.Jobs.CallbackRetries = 1
		c.Limits.Guards.Interval = config.Duration(time.Second)
	})
	h.json("POST", "/api/v1/content", map[string]any{"url": h.site, "waitUntil": "domcontentloaded"}, 200)
	h.json("POST", "/api/v1/content", map[string]any{"url": h.site}, 200)
	if resp, _ := h.do("POST", "/api/v1/content", map[string]any{"url": "http://169.254.169.254/latest/meta-data/"}); resp.StatusCode != 403 {
		t.Fatalf("policy: %d", resp.StatusCode)
	}
	if resp, _ := h.do("POST", "/api/v1/content", map[string]any{"url": "ftp://example.com/"}); resp.StatusCode != 403 {
		t.Fatalf("scheme: %d", resp.StatusCode)
	}
	job := h.json("POST", "/api/v1/jobs", map[string]any{"type": "content", "request": map[string]any{"url": h.site}, "callbackUrl": hook.URL + "/ok"}, 202)
	bad := h.json("POST", "/api/v1/jobs", map[string]any{"type": "content", "request": map[string]any{"url": h.site}, "callbackUrl": hook.URL + "/fail"}, 202)
	for _, id := range []string{job["id"].(string), bad["id"].(string)} {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			j := h.json("GET", "/api/v1/jobs/"+id, nil, 200)
			if j["status"] == "succeeded" || j["status"] == "failed" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	// Give the failing webhook its retry and the guard a sample.
	time.Sleep(2500 * time.Millisecond)

	rec, body := h.do("GET", "/metrics", nil)
	if rec.StatusCode != 200 {
		t.Fatalf("metrics: %d", rec.StatusCode)
	}
	text := string(body)
	want := []string{
		`go_goroutines `, `go_memstats_heap_alloc_bytes `, `go_gc_cycles_total `, `process_start_time_seconds `, `process_cpu_seconds_total `, `process_resident_memory_bytes `, `process_open_fds `,
		`surfmonkey_navigation_duration_seconds_bucket{wait_until="domcontentloaded",le="`, `surfmonkey_navigation_duration_seconds_count{wait_until="load"} `,
		`surfmonkey_navigations_outcome_total{wait_until="load",outcome="ok"} `,
		`surfmonkey_http_request_bytes_total{operation="`, `surfmonkey_http_response_bytes_total{operation="`,
		`surfmonkey_jobs_queue_latency_seconds_count `, `surfmonkey_jobs_run_duration_seconds_count{type="content",outcome="succeeded"} `, `surfmonkey_jobs_finished_total{type="content",outcome="succeeded"} 2`,
		`surfmonkey_webhook_deliveries_total{outcome="delivered"} 1`, `surfmonkey_webhook_deliveries_total{outcome="failed"} 1`, `surfmonkey_webhook_deliveries_total{outcome="gave_up"} 1`,
		`surfmonkey_url_policy_denials_total{reason="private_network"} 1`, `surfmonkey_url_policy_denials_total{reason="scheme"} 1`,
		`surfmonkey_browser_instance_rss_bytes{browser="0"} `, `surfmonkey_browser_instance_cpu_seconds_total{browser="0"} `,
		`surfmonkey_directory_used_bytes{path="downloads"} `, `surfmonkey_directory_files{path="downloads"} `,
	}
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("metrics lack %q", w)
		}
	}
	if t.Failed() {
		fmt.Println(regexp.MustCompile(`(?m)^(surfmonkey_(jobs|webhook|url_policy|navigation|browser_instance|directory)|process_|go_)[^\n]*`).FindAllString(text, 60))
	}
	// Browser memory is a positive number on Linux, the one system whose processes
	// Surfmonkey reads; elsewhere the gauge stays at 0. The housekeeping loop
	// samples it every five seconds from the start of the engine, so wait for
	// the first sample instead of assuming how long this test took to get here.
	rssLine := regexp.MustCompile(`surfmonkey_browser_instance_rss_bytes\{browser="0"\} (\d+)`)
	var m []string
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		_, body := h.do("GET", "/metrics", nil)
		if m = rssLine.FindStringSubmatch(string(body)); m != nil && (m[1] != "0" || runtime.GOOS != "linux") {
			break
		}
	}
	if m == nil || (runtime.GOOS == "linux" && m[1] == "0") {
		t.Errorf("instance rss not sampled: %v", m)
	}
}
