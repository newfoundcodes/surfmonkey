package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// doAs performs a request authenticated with key and returns the raw response.
func (h *apiHarness) doAs(key, method, path string, body any) (*http.Response, []byte) {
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
	return resp, data
}

func quotaScenario(t *testing.T, mutate func(*config.Config)) {
	t.Helper()
	const acmeKey, freeKey, opsKey, plainKey = "acme-key-12345678", "free-key-1234567890", "ops-key-123456789", "plain-key-12345678"
	h := startAPIWith(t, func(c *config.Config) {
		c.Security.APIKeys = []string{plainKey}
		c.Security.AdminKeys = []string{"root-key-1234567890"}
		c.Security.Quotas = config.QuotaConfig{Enabled: true, Daily: 3, Monthly: 100}
		c.Security.Tenants = []config.TenantConfig{
			{Name: "acme", Keys: []string{acmeKey}, Limits: config.TenantLimits{Daily: 2}},
			{Name: "free", Keys: []string{freeKey}, Limits: config.TenantLimits{Daily: -1, Monthly: -1}},
			{Name: "ops", Keys: []string{opsKey}, Admin: true},
		}
		if mutate != nil {
			mutate(c)
		}
	})
	acme, free, ops, plain := h.as(acmeKey), h.as(freeKey), h.as(opsKey), h.as(plainKey)

	// Reads are free and show the caller's own usage.
	usage := acme("GET", "/api/v1/quota", nil, 200)
	if usage["subject"] != "acme" || usage["enabled"] != true {
		t.Fatalf("quota view: %v", usage)
	}
	windows := usage["windows"].([]any)
	if len(windows) != 2 || windows[0].(map[string]any)["limit"].(float64) != 2 || windows[1].(map[string]any)["limit"].(float64) != 100 {
		t.Fatalf("acme windows (tenant daily override, global monthly): %v", windows)
	}

	// Two counted operations pass with RateLimit headers; the third is refused.
	render := map[string]any{"url": h.base + "/healthz"}
	req := func(key string) (*http.Response, []byte) {
		resp, data := h.doAs(key, "POST", "/api/v1/content", render)
		return resp, data
	}
	for i := 1; i <= 2; i++ {
		resp, data := req(acmeKey)
		if resp.StatusCode != 200 {
			t.Fatalf("render %d: %d %s", i, resp.StatusCode, data)
		}
		if rl := resp.Header.Get("RateLimit"); !strings.HasPrefix(rl, `"daily";r=`+string(rune('0'+2-i))) {
			t.Fatalf("render %d RateLimit header: %q", i, rl)
		}
		if pol := resp.Header.Get("RateLimit-Policy"); !strings.Contains(pol, `"daily";q=2;w=86400`) || !strings.Contains(pol, `"monthly";q=100;w=`) {
			t.Fatalf("render %d RateLimit-Policy header: %q", i, pol)
		}
	}
	resp, data := req(acmeKey)
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(data), `"quota_exceeded"`) || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("third render: %d %s %v", resp.StatusCode, data, resp.Header)
	}
	if !strings.Contains(string(data), `"window":"daily"`) || !strings.Contains(string(data), `"used":2`) {
		t.Fatalf("problem details: %s", data)
	}
	// Refused operations never touch the browser and listings stay free.
	acme("GET", "/api/v1/sessions", nil, 200)
	if u := acme("GET", "/api/v1/quota", nil, 200); u["windows"].([]any)[0].(map[string]any)["used"].(float64) != 2 {
		t.Fatalf("usage after refusal: %v", u)
	}

	// Batches consume one unit per operation, all or nothing.
	op := map[string]any{"type": "content", "request": render}
	batch := map[string]any{"operations": []any{op, op, op, op}}
	if resp, data := h.doAs(plainKey, "POST", "/api/v1/batch", batch); resp.StatusCode != 429 {
		t.Fatalf("batch of 4 against a daily limit of 3: %d %s", resp.StatusCode, data)
	}
	if u := plain("GET", "/api/v1/quota", nil, 200); !strings.HasPrefix(u["subject"].(string), "key:") || strings.Contains(u["subject"].(string), plainKey) || u["windows"].([]any)[0].(map[string]any)["used"].(float64) != 0 {
		t.Fatalf("refused batch must not count: %v", u)
	}
	batch["operations"] = batch["operations"].([]any)[:3]
	if resp, data := h.doAs(plainKey, "POST", "/api/v1/batch", batch); resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("RateLimit"), `"daily";r=0;t=`) {
		t.Fatalf("batch of 3: %d %s %q", resp.StatusCode, data, resp.Header.Get("RateLimit"))
	}
	if resp, _ := h.doAs(plainKey, "POST", "/api/v1/jobs", map[string]any{"type": "content", "url": h.base + "/healthz"}); resp.StatusCode != 429 {
		t.Fatalf("job submission over quota: %d", resp.StatusCode)
	}

	// Unlimited tenants and admins are never counted.
	for i := 0; i < 4; i++ {
		free("POST", "/api/v1/content", render, 200)
		ops("POST", "/api/v1/content", render, 200)
	}
	if u := free("GET", "/api/v1/quota", nil, 200); u["windows"] != nil {
		t.Fatalf("unlimited tenant must report no windows: %v", u)
	}

	// Admin views and resets.
	list := ops("GET", "/api/v1/admin/quotas", nil, 200)
	if list["count"].(float64) < 2 {
		t.Fatalf("admin quota list: %v", list)
	}
	if st := ops("GET", "/api/v1/admin/quotas/acme", nil, 200); st["windows"].([]any)[0].(map[string]any)["used"].(float64) != 2 {
		t.Fatalf("admin quota of acme: %v", st)
	}
	tenants := ops("GET", "/api/v1/admin/tenants", nil, 200)
	for _, tn := range tenants["tenants"].([]any) {
		tm := tn.(map[string]any)
		if tm["name"] == "acme" && tm["quota"] == nil {
			t.Fatalf("tenant listing without quota usage: %v", tm)
		}
	}
	ops("DELETE", "/api/v1/admin/quotas/acme", nil, 200)
	if resp, data := req(acmeKey); resp.StatusCode != 200 {
		t.Fatalf("render after reset: %d %s", resp.StatusCode, data)
	}
	// Tenants cannot reach the admin quota endpoints.
	acme("GET", "/api/v1/admin/quotas", nil, 403)
}

func TestAPIQuotasMemory(t *testing.T) { quotaScenario(t, nil) }

func TestAPIQuotasRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	quotaScenario(t, func(c *config.Config) {
		c.Security.RateLimit.Redis.Enabled = true
		c.Security.RateLimit.Redis.Address = mr.Addr()
		c.Security.RateLimit.Redis.KeyPrefix = "test:ratelimit:"
	})
	keys := mr.Keys()
	var found bool
	for _, k := range keys {
		if strings.HasPrefix(k, "test:quota:acme:d:") {
			found = true
		}
	}
	if !found {
		t.Fatalf("quota counters not in Redis under the shared prefix: %v", keys)
	}
}
