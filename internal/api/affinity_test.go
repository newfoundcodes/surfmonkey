package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/proxy"
)

func TestAPINodeHeaderAndAffinityCookie(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) {
		c.Server.NodeName = "alpha"
		c.Server.Affinity = config.AffinityConfig{Cookie: "surfmonkey_node", Path: "/", SameSite: "strict", MaxAge: config.Duration(time.Hour)}
	})
	// Every response names the node; non-session responses set no cookie.
	resp, data := h.do("GET", "/health", nil)
	if resp.Header.Get("Surfmonkey-Node") != "alpha" || len(resp.Cookies()) != 0 || !strings.Contains(string(data), `"node":"alpha"`) {
		t.Fatalf("health: node=%q cookies=%v body=%s", resp.Header.Get("Surfmonkey-Node"), resp.Cookies(), data)
	}
	if caps := h.json("GET", "/api/v1/capabilities", nil, 200); caps["node"] != "alpha" || caps["affinityCookie"] != "surfmonkey_node" {
		t.Fatalf("capabilities: %v %v", caps["node"], caps["affinityCookie"])
	}
	// Session creation and session-scoped responses carry the cookie and
	// the session document names the node.
	resp, data = h.do("POST", "/api/v1/sessions", map[string]any{"name": "aff"})
	if resp.StatusCode != 201 {
		t.Fatalf("create: %d %s", resp.StatusCode, data)
	}
	var ck *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "surfmonkey_node" {
			ck = c
		}
	}
	if ck == nil || ck.Value != "alpha" || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.MaxAge != 3600 || ck.Path != "/" {
		t.Fatalf("affinity cookie: %+v", ck)
	}
	if !strings.Contains(string(data), `"node":"alpha"`) {
		t.Fatalf("session document without node: %s", data)
	}
	created := h.json("POST", "/api/v1/sessions", map[string]any{"name": "aff2"}, 201)
	id := created["session"].(map[string]any)["id"].(string)
	resp, _ = h.do("GET", "/api/v1/sessions/"+id, nil)
	if len(resp.Cookies()) != 1 {
		t.Fatalf("session-scoped response without cookie: %v", resp.Cookies())
	}
	resp, _ = h.do("GET", "/api/v1/sessions", nil)
	if len(resp.Cookies()) != 0 {
		t.Fatalf("listing must not set the cookie: %v", resp.Cookies())
	}
	// Jobs name the node that accepted them.
	if h.srv.jobs != nil {
		job := h.json("POST", "/api/v1/jobs", map[string]any{"type": "content", "request": map[string]any{"url": h.site}}, 202)
		if job["node"] != "alpha" {
			t.Fatalf("job without node: %v", job)
		}
	}
}

// TestAPIProxyFrontsTwoNodes runs two real servers behind the proxy.
// proxyStatusWhen returns the proxy's status as soon as cond holds, or after
// three seconds. The proxy forgets a deleted session and counts a request as
// finished after it has written the response, so a status read right after the
// client got its answer can still show the moment before.
func proxyStatusWhen(p *proxy.Proxy, cond func(proxy.Status) bool) proxy.Status {
	deadline := time.Now().Add(3 * time.Second)
	for {
		st := p.Status()
		if cond(st) || time.Now().After(deadline) {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAPIProxyFrontsTwoNodes(t *testing.T) {
	a := startAPIWith(t, func(c *config.Config) { c.Server.NodeName = "node-a" })
	b := startAPIWith(t, func(c *config.Config) { c.Server.NodeName = "node-b" })
	p, err := proxy.New(proxy.Options{Nodes: []string{a.base, b.base}, HealthInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	p.Start(context.Background())
	defer p.Stop()
	front := httptest.NewServer(p)
	defer front.Close()
	h := &apiHarness{t: t, base: front.URL, site: a.site, client: front.Client(), srv: a.srv}

	// Two sessions land on two nodes; page work follows each session home.
	var ids []string
	owners := map[string]string{}
	for i := 0; i < 2; i++ {
		resp, data := h.do("POST", "/api/v1/sessions", map[string]any{"openPage": true, "url": a.site})
		if resp.StatusCode != 201 {
			t.Fatalf("create via proxy: %d %s", resp.StatusCode, data)
		}
		created := mustJSONMap(t, data)
		id := created["session"].(map[string]any)["id"].(string)
		ids = append(ids, id)
		owners[id] = resp.Header.Get("Surfmonkey-Node")
	}
	if owners[ids[0]] == owners[ids[1]] {
		t.Fatalf("both sessions on %s", owners[ids[0]])
	}
	for round := 0; round < 2; round++ {
		for _, id := range ids {
			sess := h.json("GET", "/api/v1/sessions/"+id, nil, 200)
			if sess["node"] != owners[id] {
				t.Fatalf("session %s answered by %v, created on %s", id, sess["node"], owners[id])
			}
			pageID := sess["pages"].([]any)[0].(string)
			resp, data := h.do("POST", "/api/v1/sessions/"+id+"/pages/"+pageID+"/evaluate", map[string]any{"expression": "document.title"})
			if resp.StatusCode != 200 || resp.Header.Get("Surfmonkey-Node") != owners[id] || !strings.Contains(string(data), "API Test") {
				t.Fatalf("evaluate via proxy: %d node=%s %s", resp.StatusCode, resp.Header.Get("Surfmonkey-Node"), data)
			}
		}
	}
	st := proxyStatusWhen(p, func(s proxy.Status) bool { return s.Tracked.Sessions == 2 && s.Probes == 0 })
	if st.Tracked.Sessions != 2 || st.Probes != 0 {
		t.Fatalf("proxy status: %+v", st)
	}
	// A fresh proxy knows nothing and finds the owner by probing.
	p2, _ := proxy.New(proxy.Options{Nodes: []string{a.base, b.base}, HealthInterval: time.Hour})
	p2.Start(context.Background())
	defer p2.Stop()
	front2 := httptest.NewServer(p2)
	defer front2.Close()
	h2 := &apiHarness{t: t, base: front2.URL, site: a.site, client: front2.Client(), srv: a.srv}
	for _, id := range ids {
		if sess := h2.json("GET", "/api/v1/sessions/"+id, nil, 200); sess["node"] != owners[id] {
			t.Fatalf("probe routed %s to %v", id, sess["node"])
		}
		h2.json("DELETE", "/api/v1/sessions/"+id, nil, 200)
	}
	if st := proxyStatusWhen(p2, func(s proxy.Status) bool { return s.Probes == 2 && s.Tracked.Sessions == 0 }); st.Probes != 2 || st.Tracked.Sessions != 0 {
		t.Fatalf("second proxy status: %+v", st)
	}
	// Draining one node moves new sessions to the other while the proxy
	// replays the refusal transparently.
	a.json("POST", "/api/v1/admin/drain", map[string]any{"gracePeriod": "60s"}, 200)
	for i := 0; i < 2; i++ {
		resp, data := h.do("POST", "/api/v1/sessions", nil)
		if resp.StatusCode != 201 || resp.Header.Get("Surfmonkey-Node") != "node-b" {
			t.Fatalf("create while node-a drains: %d node=%s %s", resp.StatusCode, resp.Header.Get("Surfmonkey-Node"), data)
		}
		h.json("DELETE", "/api/v1/sessions/"+mustJSONMap(t, data)["session"].(map[string]any)["id"].(string), nil, 200)
	}
	a.json("DELETE", "/api/v1/admin/drain", nil, 200)
}

func mustJSONMap(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("invalid JSON %q: %v", data, err)
	}
	return out
}
