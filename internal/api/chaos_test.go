//go:build chaos

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/soak"
)

// The chaos suite injects faults into a running server and checks that it
// fails fast, recovers on its own and leaks nothing:
//
//	make chaos
//	SURFMONKEY_CHAOS_DURATION=30m make chaos   # the randomised run only

// browserPIDs returns the live browser process ids.
func browserPIDs(h *apiHarness) []int {
	var pids []int
	for _, inst := range h.srv.engine.Instances() {
		if info := inst.Info(); info.Healthy && info.PID > 0 {
			pids = append(pids, info.PID)
		}
	}
	return pids
}

func waitHealthy(t *testing.T, h *apiHarness, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		resp, data := h.do("GET", "/readyz", nil)
		if resp.StatusCode == 200 && !strings.Contains(string(data), `"degraded"`) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	resp, data := h.do("GET", "/health", nil)
	t.Fatalf("server did not recover: %d %s", resp.StatusCode, data)
}

// The browser that dies while a document is on its way to the client ends the response with an error that the client
// can see, and not with a document that is short: the status of such a response was sent long before.
func TestChaosKillBrowserMidPDFStream(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Browser.PoolSize = 1; c.Limits.Breaker.Enabled = false })
	site := noiseSite(t, 40) // a document of 60 MB, which no buffer between the server and the client can hold
	for round := 0; round < 2; round++ {
		req, err := http.NewRequest("POST", h.base+"/api/v1/pdf", strings.NewReader(mustJSON(map[string]any{"url": site.URL + "/"})))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := h.client.Do(req)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if resp.StatusCode != 200 || resp.ContentLength != -1 {
			t.Fatalf("round %d: status %d, length %d", round, resp.StatusCode, resp.ContentLength)
		}
		// The client takes a piece and stops reading, as a slow one does: the server is held in a write, with the
		// document half read, while the browser goes.
		first := make([]byte, 64<<10)
		if _, err := io.ReadFull(resp.Body, first); err != nil || !strings.HasPrefix(string(first), "%PDF-") {
			t.Fatalf("round %d: first piece: %v", round, err)
		}
		time.Sleep(500 * time.Millisecond)
		pids := browserPIDs(h)
		if len(pids) == 0 {
			t.Fatalf("round %d: no browser process to kill", round)
		}
		for _, pid := range pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		n, err := io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if err == nil {
			t.Fatalf("round %d: the response ended as a complete one after %d more bytes, and the document is not complete", round, n)
		}
		t.Logf("round %d: the transfer failed after %.1f MB: %v", round, float64(n+int64(len(first)))/1e6, err)
		waitHealthy(t, h, 30*time.Second)
		if resp, data := h.do("POST", "/api/v1/pdf", map[string]any{"html": "<p>after</p>"}); resp.StatusCode != 200 || !strings.HasPrefix(string(data), "%PDF-") {
			t.Fatalf("round %d: request after recovery: %d", round, resp.StatusCode)
		}
	}
	if _, metrics := h.do("GET", "/metrics", nil); !strings.Contains(string(metrics), `surfmonkey_responses_aborted_total{operation="pdf"} 2`) {
		t.Errorf("the cut responses are not counted: %s", regexp.MustCompile(`(?m)^surfmonkey_responses_aborted_total.*$`).FindString(string(metrics)))
	}
}

// slowSite answers after a delay, or never, or cuts the connection mid-body.
func slowSite(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hang":
			select {
			case <-r.Context().Done():
			case <-time.After(60 * time.Second):
			}
		case "/slow":
			time.Sleep(3 * time.Second)
			fmt.Fprint(w, "<html><body>slow</body></html>")
		case "/reset":
			w.Header().Set("Content-Length", "100000")
			w.WriteHeader(200)
			fmt.Fprint(w, "<html><body>")
			w.(http.Flusher).Flush()
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					if tc, ok := conn.(*net.TCPConn); ok {
						_ = tc.SetLinger(0)
					}
					_ = conn.Close()
				}
			}
		default:
			fmt.Fprint(w, "<html><head><title>chaos</title></head><body><h1>ok</h1></body></html>")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestChaosKillBrowserMidRequest(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Browser.PoolSize = 1; c.Limits.Breaker.Enabled = false })
	site := slowSite(t)
	before := soak.Snapshot(h.srv.engine.ExecPath())
	for round := 0; round < 3; round++ {
		done := make(chan int, 1)
		go func() {
			resp, _ := h.do("POST", "/api/v1/screenshot", map[string]any{"url": site.URL + "/slow", "timeout": 20000})
			done <- resp.StatusCode
		}()
		time.Sleep(700 * time.Millisecond)
		pids := browserPIDs(h)
		if len(pids) == 0 {
			t.Fatal("no browser process to kill")
		}
		for _, pid := range pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		select {
		case status := <-done:
			if status < 500 {
				t.Fatalf("round %d: request survived a dead browser with %d", round, status)
			}
			t.Logf("round %d: request failed fast with %d after the browser was killed", round, status)
		case <-time.After(15 * time.Second):
			t.Fatalf("round %d: request hung after the browser was killed", round)
		}
		waitHealthy(t, h, 30*time.Second)
		if resp, data := h.do("POST", "/api/v1/content", map[string]any{"url": site.URL}); resp.StatusCode != 200 {
			t.Fatalf("round %d: request after recovery: %d %s", round, resp.StatusCode, data)
		}
	}
	stats := h.json("GET", "/health", nil, 200)
	t.Logf("health after kills: %v", stats["browser"])
	time.Sleep(2 * time.Second)
	after := soak.Snapshot(h.srv.engine.ExecPath())
	if after.Browsers > before.Browsers {
		t.Fatalf("browser processes leaked: %d before, %d after", before.Browsers, after.Browsers)
	}
	if after.Goroutines > before.Goroutines+30 {
		t.Fatalf("goroutines grew from %d to %d", before.Goroutines, after.Goroutines)
	}
}

func TestChaosSlowAndBrokenUpstreams(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Security.MaxConcurrentRequests = 4; c.Limits.Breaker.Enabled = false })
	site := slowSite(t)
	// Hanging upstreams time out on the client's budget and free their slot.
	var wg sync.WaitGroup
	var statuses sync.Map
	start := time.Now()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp, _ := h.do("POST", "/api/v1/content", map[string]any{"url": site.URL + "/hang", "timeout": 1500})
			statuses.Store(i, resp.StatusCode)
		}(i)
	}
	wg.Wait()
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("8 hanging navigations took %v", took)
	}
	statuses.Range(func(_, v any) bool {
		if v.(int) != 504 {
			t.Fatalf("hanging upstream answered %d, want 504", v)
		}
		return true
	})
	health := h.json("GET", "/health", nil, 200)
	if slots := health["slots"].(map[string]any); slots["used"].(float64) != 0 {
		t.Fatalf("slots not released: %v", slots)
	}
	// A connection cut mid-body fails within the budget (502 or 504
	// depending on how far the browser got), never hangs.
	start = time.Now()
	resp, data := h.do("POST", "/api/v1/content", map[string]any{"url": site.URL + "/reset", "timeout": 3000})
	if took := time.Since(start); took > 10*time.Second || (resp.StatusCode != 502 && resp.StatusCode != 504 && resp.StatusCode != 200) {
		t.Fatalf("reset upstream: %d after %v: %s", resp.StatusCode, took, data)
	}
	// And the server still serves normal traffic at full speed.
	if resp, _ := h.do("POST", "/api/v1/screenshot", map[string]any{"url": site.URL}); resp.StatusCode != 200 {
		t.Fatalf("after faults: %d", resp.StatusCode)
	}
}

func TestChaosRedisOutage(t *testing.T) {
	mr := miniredis.RunT(t)
	results := t.TempDir()
	h := startAPIWith(t, func(c *config.Config) {
		c.Jobs.Workers = 2
		c.Jobs.Queue = config.JobQueueConfig{Backend: "redis", Redis: config.RedisConnection{Address: mr.Addr(), Timeout: config.Duration(time.Second)}, KeyPrefix: "chaos:jobs:", Group: "workers", Lease: config.Duration(5 * time.Second)}
		c.Jobs.Results = config.ResultsConfig{Backend: "dir", Dir: results, PresignTTL: config.Duration(time.Hour)}
	})
	site := slowSite(t)
	submit := func() (int, string) {
		resp, data := h.do("POST", "/api/v1/jobs", map[string]any{"type": "content", "request": map[string]any{"url": site.URL}})
		return resp.StatusCode, string(data)
	}
	if st, body := submit(); st != 202 {
		t.Fatalf("submit before outage: %d %s", st, body)
	}
	// Redis goes away: submissions fail cleanly, nothing hangs.
	mr.Close()
	start := time.Now()
	st, body := submit()
	if st < 500 || time.Since(start) > 10*time.Second {
		t.Fatalf("submit during outage: %d after %v: %s", st, time.Since(start), body)
	}
	resp, _ := h.do("GET", "/api/v1/jobs/stats", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("stats during outage: %d", resp.StatusCode)
	}
	// Redis returns: the workers resume without a restart.
	if err := mr.Restart(); err != nil {
		t.Fatal(err)
	}
	var id string
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		st, body := submit()
		if st == 202 {
			var doc struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal([]byte(body), &doc)
			id = doc.ID
			break
		}
	}
	if id == "" {
		t.Fatal("submissions did not recover after Redis came back")
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if j := h.json("GET", "/api/v1/jobs/"+id, nil, 200); j["status"] == "succeeded" {
			return
		}
	}
	t.Fatal("job submitted after the outage did not run")
}

// TestChaosRandom mixes soak traffic with faults injected every few seconds.
func TestChaosRandom(t *testing.T) {
	duration := 2 * time.Minute
	if v := os.Getenv("SURFMONKEY_CHAOS_DURATION"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			t.Fatal(err)
		}
		duration = d
	}
	h := startAPIWith(t, func(c *config.Config) {
		c.Browser.PoolSize = 2
		c.Security.MaxConcurrentRequests = 6
		c.Sessions.Max = 16
		c.Jobs.Workers = 2
		c.Limits.Breaker.Enabled = false
	})
	site := slowSite(t)
	var pause atomic.Bool
	ctx, cancel := context.WithTimeout(context.Background(), duration+2*time.Minute)
	defer cancel()
	faults := 0
	stopFaults := make(chan struct{})
	var faultWG sync.WaitGroup
	faultWG.Add(1)
	go func() {
		defer faultWG.Done()
		t0 := time.Now()
		for {
			select {
			case <-stopFaults:
				return
			case <-time.After(8 * time.Second):
			}
			if time.Since(t0) > duration-20*time.Second {
				return
			}
			switch faults % 3 {
			case 0:
				for _, pid := range browserPIDs(h) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					break // one process at a time
				}
				t.Logf("fault: killed a browser process")
			case 1:
				go func() {
					for i := 0; i < 4; i++ {
						h.do("POST", "/api/v1/content", map[string]any{"url": site.URL + "/hang", "timeout": 2000})
					}
				}()
				t.Logf("fault: burst of hanging upstreams")
			case 2:
				h.json("POST", "/api/v1/admin/browser/restart", nil, 200)
				t.Logf("fault: pool restart through the admin API")
			}
			faults++
		}
	}()
	rep, err := soak.Run(ctx, soak.Options{
		Client:       &soak.Client{Base: h.base, HTTP: h.client, Site: h.site},
		Concurrency:  4,
		Duration:     duration,
		Sample:       20 * time.Second,
		Cooldown:     15 * time.Second,
		BrowserExe:   h.srv.engine.ExecPath(),
		Sessions:     h.srv.engine.Sessions.Count,
		Log:          t.Logf,
		Pause:        &pause,
		MaxErrorRate: 0.35, // faults are meant to fail requests; leaks are the bug
		Thresholds:   soak.Thresholds{Goroutines: 40, FDs: 40, Browsers: 2},
	})
	close(stopFaults)
	faultWG.Wait()
	if rep != nil {
		rep.Write(os.Stdout)
	}
	if err != nil {
		t.Fatal(err)
	}
	waitHealthy(t, h, 30*time.Second)
	t.Logf("%d faults injected, %d requests, %d errors", faults, rep.Requests, rep.Errors)
}
