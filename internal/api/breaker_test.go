package api

import (
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func TestAPICircuitBreaker(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) {
		c.Limits.Breaker = config.BreakerConfig{Enabled: true, Window: config.Duration(time.Minute), MinRequests: 3, FailureRatio: 0.5, Cooldown: config.Duration(2 * time.Second), MaxCooldown: config.Duration(10 * time.Second), HalfOpenProbes: 1, CountServerErrors: true, MaxHosts: 100, ExemptHosts: []string{"localhost"}}
	})
	// A port nobody listens on: every navigation fails with a network error.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + l.Addr().String() + "/"
	deadHost := l.Addr().String()
	_ = l.Close()
	render := func(target string) (int, string) {
		resp, data := h.do("POST", "/api/v1/content", map[string]any{"url": target, "timeout": 5000})
		return resp.StatusCode, string(data) + "\n" + resp.Header.Get("Retry-After")
	}
	for i := 0; i < 3; i++ {
		if code, body := render(dead); code != 502 || !strings.Contains(body, "navigation_failed") {
			t.Fatalf("attempt %d: %d %s", i, code, body)
		}
	}
	code, body := render(dead)
	if code != 503 || !strings.Contains(body, `"host_circuit_open"`) || !strings.Contains(body, `"retryAfterMs"`) || !strings.HasSuffix(strings.TrimSpace(body), "2") && !strings.HasSuffix(strings.TrimSpace(body), "3") {
		t.Fatalf("short-circuit: %d %s", code, body)
	}
	state := h.json("GET", "/api/v1/admin/breaker", nil, 200)
	if state["open"].(float64) != 1 || state["trips"].(float64) != 1 || state["shortCircuits"].(float64) != 1 {
		t.Fatalf("breaker state: %v", state)
	}
	host := state["hosts"].([]any)[0].(map[string]any)
	if host["host"] != deadHost || host["state"] != "open" || host["failures"].(float64) != 3 || !strings.Contains(host["lastFailure"].(string), "ERR_CONNECTION_REFUSED") {
		t.Fatalf("host state: %v", host)
	}
	// Other hosts are unaffected; HTML renders never count.
	if code, body := render(h.site); code != 200 {
		t.Fatalf("healthy host while another is open: %d %s", code, body)
	}
	h.json("POST", "/api/v1/content", map[string]any{"html": "<p>hi</p>"}, 200)
	// Reset closes the circuit: the next attempt reaches the network again.
	if res := h.json("DELETE", "/api/v1/admin/breaker/"+url.PathEscape(deadHost), nil, 200); res["known"] != true {
		t.Fatalf("reset: %v", res)
	}
	if code, _ := render(dead); code != 502 {
		t.Fatalf("after reset: %d", code)
	}
	// Manual trip of a working host, then recovery through a probe.
	siteHost := strings.TrimPrefix(h.site, "http://")
	tripped := h.json("POST", "/api/v1/admin/breaker/"+url.PathEscape(siteHost)+"/trip", map[string]any{"duration": "1s"}, 200)
	if tripped["state"] != "open" || tripped["manual"] != true {
		t.Fatalf("trip: %v", tripped)
	}
	if code, body := render(h.site); code != 503 || !strings.Contains(body, `"manual":true`) {
		t.Fatalf("manually tripped host: %d %s", code, body)
	}
	time.Sleep(1100 * time.Millisecond)
	if code, body := render(h.site); code != 200 {
		t.Fatalf("probe after cooldown: %d %s", code, body)
	}
	if st := h.json("GET", "/api/v1/admin/breaker/"+url.PathEscape(siteHost), nil, 200); st["state"] != "closed" || st["trips"].(float64) != 1 {
		t.Fatalf("after probe: %v", st)
	}
	// Exempt hosts cannot be tripped; the catalogue documents the code.
	h.json("POST", "/api/v1/admin/breaker/localhost/trip", nil, 409)
	if n := h.json("DELETE", "/api/v1/admin/breaker", nil, 200); n["count"].(float64) < 1 {
		t.Fatalf("reset all: %v", n)
	}
	caps := h.json("GET", "/api/v1/capabilities", nil, 200)
	if !strings.Contains(mustJSONString(caps["features"]), "circuit-breaker") {
		t.Fatalf("capabilities: %v", caps["features"])
	}
}
