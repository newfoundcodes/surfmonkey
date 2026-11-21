package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// tenantClientFor returns a request helper that authenticates as key.
func (h *apiHarness) as(key string) func(method, path string, body any, want int) map[string]any {
	return func(method, path string, body any, want int) map[string]any {
		h.t.Helper()
		var rd io.Reader
		if body != nil {
			js, _ := json.Marshal(body)
			rd = bytes.NewReader(js)
		}
		req, err := http.NewRequest(method, h.base+path, rd)
		if err != nil {
			h.t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-API-Key", key)
		resp, err := h.client.Do(req)
		if err != nil {
			h.t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			h.t.Fatalf("%s %s as %s: status %d want %d: %s", method, path, key, resp.StatusCode, want, data)
		}
		var out map[string]any
		if len(data) > 0 && json.Valid(data) && bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
			_ = json.Unmarshal(data, &out)
		}
		if out == nil {
			out = map[string]any{"_body": string(data)}
		}
		return out
	}
}

func TestAPITenants(t *testing.T) {
	const acmeKey, globexKey, opsKey = "acme-key-12345678", "globex-key-1234567", "ops-key-123456789"
	h := startAPIWith(t, func(c *config.Config) {
		c.Security.Tenants = []config.TenantConfig{
			{Name: "acme", Keys: []string{acmeKey}, AllowedHosts: []string{"127.0.0.1", "localhost"}, Limits: config.TenantLimits{MaxSessions: 1, MaxPagesPerSession: 1, MaxConcurrent: 1}},
			{Name: "globex", Keys: []string{globexKey}, AllowedHosts: []string{"example.com", "*.example.com"}, Defaults: config.TenantDefaults{ViewportWidth: 500, ViewportHeight: 400, WaitUntil: "domcontentloaded", Timeout: config.Duration(10_000_000_000)}},
			{Name: "ops", Keys: []string{opsKey}, Admin: true},
		}
	})
	acme, globex, ops := h.as(acmeKey), h.as(globexKey), h.as(opsKey)

	// Authentication: tenant keys work, unknown keys and no key do not.
	if resp, _ := h.do("GET", "/api/v1/ping", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous with tenants configured: %d", resp.StatusCode)
	}
	h.as("nope-key-12345678")("GET", "/api/v1/ping", nil, 401)
	acme("GET", "/api/v1/ping", nil, 200)

	// Sessions are owned and scoped.
	created := acme("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true, "name": "acme-1"}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	if created["session"].(map[string]any)["owner"] != "acme" {
		t.Fatalf("owner not recorded: %v", created["session"])
	}
	acme("GET", "/api/v1/sessions/"+sid, nil, 200)
	globex("GET", "/api/v1/sessions/"+sid, nil, 404)
	ops("GET", "/api/v1/sessions/"+sid, nil, 200)
	if l := acme("GET", "/api/v1/sessions", nil, 200); l["count"].(float64) != 1 {
		t.Fatalf("acme list: %v", l)
	}
	if l := globex("GET", "/api/v1/sessions", nil, 200); l["count"].(float64) != 0 {
		t.Fatalf("globex sees acme's sessions: %v", l)
	}
	if l := ops("GET", "/api/v1/sessions", nil, 200); l["count"].(float64) != 1 {
		t.Fatalf("admin list: %v", l)
	}
	// Downloads of a tenant live in their own tree.
	sess, err := h.srv.engine.Sessions.Get(sid)
	if err != nil || !strings.Contains(sess.DownloadDir(), "tenants/acme") {
		t.Fatalf("download dir not isolated: %v %s", err, sess.DownloadDir())
	}
	// Per-tenant caps: one session, one page.
	acme("POST", "/api/v1/sessions", map[string]any{}, 429)
	acme("POST", "/api/v1/sessions/"+sid+"/pages", map[string]any{}, 429)
	globex("POST", "/api/v1/sessions", map[string]any{}, 201)

	// Allowed hosts: globex may not open the test site, acme may; the
	// restriction follows the session into one-shot requests too.
	denied := globex("GET", "/api/v1/metadata?url="+h.site+"/", nil, 403)
	if denied["code"] != "url_denied" {
		t.Fatalf("host restriction: %v", denied)
	}
	acme("GET", "/api/v1/metadata?url="+h.site+"/", nil, 200)
	gsid := globex("GET", "/api/v1/sessions", nil, 200)["sessions"].([]any)[0].(map[string]any)["id"].(string)
	page := globex("POST", "/api/v1/sessions/"+gsid+"/pages", map[string]any{}, 201)
	pid := page["page"].(map[string]any)["id"].(string)
	globex("POST", "/api/v1/sessions/"+gsid+"/pages/"+pid+"/navigate", map[string]any{"url": h.site + "/"}, 403)

	// Defaults: globex gets its viewport without asking for it.
	size := globex("POST", "/api/v1/evaluate", map[string]any{"html": "<p>hi</p>", "expression": "[innerWidth, innerHeight]"}, 200)
	if got, _ := json.Marshal(size["result"]); string(got) != "[500,400]" {
		t.Fatalf("tenant viewport default: %s", got)
	}
	acmeSize := acme("POST", "/api/v1/evaluate", map[string]any{"html": "<p>hi</p>", "expression": "innerWidth"}, 200)
	if acmeSize["result"] == float64(500) {
		t.Fatal("defaults leaked between tenants")
	}

	// Jobs are owned too.
	job := acme("POST", "/api/v1/jobs", map[string]any{"type": "metadata", "request": map[string]any{"url": h.site + "/"}}, 202)
	jid := job["id"].(string)
	if job["owner"] != "acme" {
		t.Fatalf("job owner: %v", job)
	}
	globex("GET", "/api/v1/jobs/"+jid, nil, 404)
	ops("GET", "/api/v1/jobs/"+jid, nil, 200)
	if l := globex("GET", "/api/v1/jobs", nil, 200); l["count"].(float64) != 0 {
		t.Fatalf("globex sees acme's jobs: %v", l)
	}

	// Admin view of tenants; admin endpoints need an admin tenant.
	acme("GET", "/api/v1/admin/tenants", nil, 403)
	ten := ops("GET", "/api/v1/admin/tenants", nil, 200)
	if ten["count"].(float64) != 3 {
		t.Fatalf("tenants: %v", ten)
	}
	for _, raw := range ten["tenants"].([]any) {
		tn := raw.(map[string]any)
		if tn["name"] == "acme" && tn["sessions"].(float64) != 1 {
			t.Fatalf("acme usage: %v", tn)
		}
		if _, leaked := tn["keys"].([]any); leaked {
			t.Fatalf("keys leaked: %v", tn)
		}
	}
	cfg := ops("GET", "/api/v1/admin/config", nil, 200)
	if strings.Contains(mustJSONString(cfg), acmeKey) {
		t.Fatal("tenant key visible in the admin configuration")
	}
}

func mustJSONString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
