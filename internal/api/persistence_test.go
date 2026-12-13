package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestAPIJobPersistenceAcrossRestart submits jobs to one server, stops it
// and starts another on the same data directory: finished jobs are still
// readable, scheduled jobs are still queued, the webhook log survived and a
// pending webhook is replayed.
func TestAPIJobPersistenceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	var hookHits atomic.Int32
	var hookAccept atomic.Bool
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hookHits.Add(1)
		if hookAccept.Load() {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer hook.Close()
	mutate := func(c *config.Config) {
		c.DataDir = dir
		c.Jobs.CallbackRetries = 1
		c.Jobs.AllowedCallbacks = []string{"127.0.0.1", "localhost"}
	}

	h := startAPIWith(t, mutate)
	caps := h.json("GET", "/api/v1/capabilities", nil, 200)
	if caps["jobStore"] != "sqlite" {
		t.Fatalf("jobStore capability: %v", caps["jobStore"])
	}
	later := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	scheduled := h.json("POST", "/api/v1/jobs", map[string]any{"type": "metadata", "request": map[string]any{"url": h.site + "/"}, "notBefore": later}, 202)
	withHook := h.json("POST", "/api/v1/jobs", map[string]any{"type": "metadata", "request": map[string]any{"url": h.site + "/"}, "callbackUrl": hook.URL}, 202)
	plain := h.json("POST", "/api/v1/jobs", map[string]any{"type": "screenshot", "request": map[string]any{"url": h.site + "/"}}, 202)
	waitJob := func(h *apiHarness, id string, want string) map[string]any {
		t.Helper()
		var got map[string]any
		for i := 0; i < 300; i++ {
			got = h.json("GET", "/api/v1/jobs/"+id, nil, 200)
			if got["status"] == want {
				return got
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("job %s did not reach %s: %v", id, want, got)
		return nil
	}
	waitJob(h, withHook["id"].(string), "succeeded")
	waitJob(h, plain["id"].(string), "succeeded")
	// Both deliveries fail (retries=1 → 2 attempts) before the restart.
	for i := 0; i < 200 && hookHits.Load() < 2; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if hookHits.Load() != 2 {
		t.Fatalf("expected 2 failed webhook attempts before the restart, got %d", hookHits.Load())
	}
	log := h.json("GET", "/api/v1/jobs/"+withHook["id"].(string)+"/callbacks", nil, 200)
	if log["count"].(float64) != 2 {
		t.Fatalf("callback log before restart: %v", log)
	}
	h.shutdown()

	// Second process on the same data directory, with a larger retry budget
	// so the replay gets a third attempt, which the hook now accepts.
	hookAccept.Store(true)
	h2 := startAPIWith(t, func(c *config.Config) {
		mutate(c)
		c.Jobs.CallbackRetries = 2
	})
	stats := h2.json("GET", "/api/v1/jobs/stats", nil, 200)
	rec, _ := stats["recovered"].(map[string]any)
	if rec == nil || rec["loaded"].(float64) != 3 || rec["requeued"].(float64) != 1 || rec["replayed"].(float64) != 1 {
		t.Fatalf("recovery stats after restart: %v", stats)
	}
	if got := h2.json("GET", "/api/v1/jobs/"+scheduled["id"].(string), nil, 200); got["status"] != "queued" || got["notBefore"] == nil {
		t.Fatalf("scheduled job after restart: %v", got)
	}
	// JSON results survive; the screenshot lived in the memory result store
	// of the previous process and is reported as expired (410 on download).
	meta := h2.json("GET", "/api/v1/jobs/"+withHook["id"].(string), nil, 200)
	if meta["status"] != "succeeded" || meta["result"] == nil {
		t.Fatalf("json result lost: %v", meta)
	}
	shot := h2.json("GET", "/api/v1/jobs/"+plain["id"].(string), nil, 200)
	if shot["status"] != "succeeded" || shot["resultExpired"] != true {
		t.Fatalf("binary result not marked expired: %v", shot)
	}
	if resp, body := h2.do("GET", "/api/v1/jobs/"+plain["id"].(string)+"/result", nil); resp.StatusCode != http.StatusGone || !strings.Contains(string(body), `"code":"result_missing"`) {
		t.Fatalf("expired result download: %d %s", resp.StatusCode, body)
	}
	// The pending webhook was replayed and delivered on attempt 3.
	var delivered bool
	for i := 0; i < 200 && !delivered; i++ {
		got := h2.json("GET", "/api/v1/jobs/"+withHook["id"].(string), nil, 200)
		if cb, _ := got["callback"].(map[string]any); cb != nil && cb["delivered"] == true {
			delivered = true
			if cb["attempts"].(float64) != 3 {
				t.Fatalf("replay should be attempt 3: %v", cb)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !delivered {
		t.Fatal("pending webhook was not replayed after the restart")
	}
	log = h2.json("GET", "/api/v1/jobs/"+withHook["id"].(string)+"/callbacks", nil, 200)
	attempts := log["attempts"].([]any)
	if len(attempts) != 3 || attempts[2].(map[string]any)["replayed"] != true || attempts[0].(map[string]any)["status"].(float64) != 502 {
		t.Fatalf("callback log after restart: %v", log)
	}
	// Deleting removes the record for good.
	h2.json("DELETE", "/api/v1/jobs/"+plain["id"].(string), nil, 200)
	h2.shutdown()
	h3 := startAPIWith(t, mutate)
	if resp, _ := h3.do("GET", "/api/v1/jobs/"+plain["id"].(string), nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted job came back: %d", resp.StatusCode)
	}
	if got := h3.json("GET", "/api/v1/jobs/"+scheduled["id"].(string), nil, 200); got["status"] != "queued" {
		t.Fatalf("scheduled job after second restart: %v", got)
	}
}
