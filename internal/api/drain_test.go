package api

import (
	"net/http"
	"testing"
	"time"
)

func TestAPIDrain(t *testing.T) {
	h := startAPI(t)
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	P := "/api/v1/sessions/" + sid + "/pages/" + pid

	h.json("GET", "/readyz", nil, 200)
	st := h.json("POST", "/api/v1/admin/drain", map[string]any{"gracePeriod": "1h", "reason": "rolling deploy"}, 200)
	if st["draining"] != true || st["reason"] != "rolling deploy" || st["sessions"].(float64) != 1 || st["remainingSeconds"].(float64) < 3000 {
		t.Fatalf("drain status: %v", st)
	}
	// Readiness fails, liveness and health keep succeeding.
	ready := h.json("GET", "/readyz", nil, 503)
	if ready["status"] != "draining" || ready["checks"].(map[string]any)["drain"] == nil {
		t.Fatalf("readyz during drain: %v", ready)
	}
	h.json("GET", "/health", nil, 200)
	h.json("GET", "/livez", nil, 200)
	// New sessions and jobs are refused with 503 + Retry-After; existing
	// sessions and one-shot requests keep working.
	resp, data := h.do("POST", "/api/v1/sessions", map[string]any{})
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" || !contains(string(data), `"draining"`) {
		t.Fatalf("session during drain: %d %s %s", resp.StatusCode, resp.Header.Get("Retry-After"), data)
	}
	resp, _ = h.do("POST", "/api/v1/jobs", map[string]any{"type": "metadata", "request": map[string]any{"url": h.site}})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("job during drain: %d", resp.StatusCode)
	}
	if got := h.json("GET", P+"/title", nil, 200); got["title"] != "API Test" {
		t.Fatalf("existing session during drain: %v", got)
	}
	h.json("GET", "/api/v1/metadata?url="+h.site+"/", nil, 200)
	if body, _ := h.do("GET", "/metrics", nil); body.StatusCode != 200 {
		t.Fatal("metrics")
	}
	// Cancel: readiness returns and sessions can be created again.
	st = h.json("DELETE", "/api/v1/admin/drain", nil, 200)
	if st["draining"] != false {
		t.Fatalf("after cancel: %v", st)
	}
	h.json("GET", "/readyz", nil, 200)
	extra := h.json("POST", "/api/v1/sessions", map[string]any{}, 201)
	h.json("DELETE", "/api/v1/sessions/"+extra["session"].(map[string]any)["id"].(string), nil, 200)

	// A short grace period with closeSessions ends the remaining sessions.
	h.json("POST", "/api/v1/admin/drain", map[string]any{"gracePeriod": "200ms", "closeSessions": true}, 200)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st = h.json("GET", "/api/v1/admin/drain", nil, 200)
		if st["completed"] == true && st["sessions"].(float64) == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st["completed"] != true || st["sessions"].(float64) != 0 {
		t.Fatalf("drain did not close the sessions: %v", st)
	}
	if resp, _ := h.do("GET", "/api/v1/sessions/"+sid, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("session survived the drain: %d", resp.StatusCode)
	}
	// A completed drain without shutdown can still be cancelled.
	h.json("DELETE", "/api/v1/admin/drain", nil, 200)
	h.json("GET", "/readyz", nil, 200)

	// Shutdown request: the serve loop's channel fires and the drain can no
	// longer be cancelled.
	h.json("POST", "/api/v1/admin/drain", map[string]any{"gracePeriod": "50ms", "shutdown": true}, 200)
	select {
	case <-h.srv.ShutdownRequests():
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown was not requested")
	}
	if resp, _ := h.do("DELETE", "/api/v1/admin/drain", nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("cancel after shutdown request: %d", resp.StatusCode)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
