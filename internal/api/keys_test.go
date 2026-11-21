package api

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

func TestAPINamedKeysScopesTokensAndAudit(t *testing.T) {
	const (
		adminKey   = "root-key-1234567890"
		captureKey = "capture-only-0123456789"
		cdpSecret  = "cdp-key-0123456789abc"
	)
	auditPath := filepath.Join(t.TempDir(), "audit", "audit.log")
	h := startAPIWith(t, func(c *config.Config) {
		c.Security.AdminKeys = []string{adminKey}
		c.Security.Keys = []config.KeyConfig{
			{Name: "renderer", Key: captureKey, Scopes: []string{"capture"}, Metadata: map[string]string{"team": "qa"}},
			{Name: "devtools", Hash: keys.Hash(cdpSecret), Scopes: []string{"sessions", "cdp"}},
		}
		c.Security.Tokens.Secret = "token-secret-0123456789abcdef"
		c.Logging.Audit = config.AuditConfig{Enabled: true, Path: auditPath, MaxSizeMb: 8, MaxFiles: 2}
	})
	admin, renderer, devtools := h.as(adminKey), h.as(captureKey), h.as(cdpSecret)

	// Scopes: capture may render, may not open sessions; the session key
	// may not render but may use raw CDP; admin may do everything.
	renderer("POST", "/api/v1/content", map[string]any{"html": "<p>hi</p>"}, 200)
	resp, data := h.doAs(captureKey, "POST", "/api/v1/sessions", map[string]any{"name": "x"})
	if resp.StatusCode != 403 || !strings.Contains(string(data), `"insufficient_scope"`) || !strings.Contains(string(data), `"required":"sessions"`) {
		t.Fatalf("capture key opening a session: %d %s", resp.StatusCode, data)
	}
	if resp, _ := h.doAs(cdpSecret, "POST", "/api/v1/content", map[string]any{"html": "<p>hi</p>"}); resp.StatusCode != 403 {
		t.Fatalf("session key rendering: %d", resp.StatusCode)
	}
	created := devtools("POST", "/api/v1/sessions", map[string]any{"openPage": true, "url": h.site}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	devtools("POST", "/api/v1/sessions/"+sid+"/pages/"+pid+"/cdp", map[string]any{"method": "Page.getLayoutMetrics"}, 200)
	// The automation cdp step honours the scope too.
	resp, data = h.doAs(captureKey, "POST", "/api/v1/automate", map[string]any{"url": h.site, "steps": []map[string]any{{"type": "cdp", "method": "Page.getLayoutMetrics"}}})
	if resp.StatusCode == 200 && !strings.Contains(string(data), "insufficient_scope") {
		t.Fatalf("cdp step with a capture key: %d %s", resp.StatusCode, data)
	}
	if resp, _ := h.doAs(captureKey, "GET", "/api/v1/admin/keys", nil); resp.StatusCode != 403 {
		t.Fatalf("capture key on admin: %d", resp.StatusCode)
	}

	// Listing never shows secrets, shows sources and last use.
	list := admin("GET", "/api/v1/admin/keys", nil, 200)
	if list["count"].(float64) != 2 {
		t.Fatalf("keys: %v", list)
	}
	if js := mustJSONString(list); strings.Contains(js, captureKey) || strings.Contains(js, cdpSecret) {
		t.Fatal("listing leaks secrets")
	}
	var rendererInfo map[string]any
	for _, k := range list["keys"].([]any) {
		km := k.(map[string]any)
		if km["name"] == "renderer" {
			rendererInfo = km
		}
	}
	if rendererInfo["source"] != "config" || rendererInfo["lastUsedOp"] != "automate" || rendererInfo["metadata"].(map[string]any)["team"] != "qa" {
		t.Fatalf("renderer info: %v", rendererInfo)
	}

	// Create a key through the API: secret shown once, hashed in the file,
	// expiry and scopes honoured, rotation with grace, revocation.
	made := admin("POST", "/api/v1/admin/keys", map[string]any{"name": "acme-ci", "scopes": []string{"capture", "sessions"}, "expiresIn": "1h", "allowedHosts": []string{"127.0.0.1", "localhost"}}, 201)
	secret := made["secret"].(string)
	if !strings.HasPrefix(secret, "sm_") || made["key"].(map[string]any)["hint"] == "" {
		t.Fatalf("created: %v", made)
	}
	fileData, err := os.ReadFile(filepath.Join(h.srv.cfg.DataDir, "keys.json"))
	if err != nil || strings.Contains(string(fileData), secret) || !strings.Contains(string(fileData), `"acme-ci"`) {
		t.Fatalf("keys file: %v %s", err, fileData)
	}
	acme := h.as(secret)
	acme("POST", "/api/v1/content", map[string]any{"url": h.site}, 200)
	if resp, data := h.doAs(secret, "POST", "/api/v1/content", map[string]any{"url": "http://example.invalid.test/"}); resp.StatusCode != 403 || !strings.Contains(string(data), "url_denied") {
		t.Fatalf("key allow-list: %d %s", resp.StatusCode, data)
	}
	admin("POST", "/api/v1/admin/keys", map[string]any{"name": "acme-ci"}, 409)
	admin("POST", "/api/v1/admin/keys", map[string]any{"name": "bad", "scopes": []string{"root"}}, 400)
	// Only admins may hand out admin keys; a disabled key is refused.
	off := admin("PATCH", "/api/v1/admin/keys/acme-ci", map[string]any{"disabled": true}, 200)
	if off["disabled"] != true {
		t.Fatalf("disable: %v", off)
	}
	if resp, data := h.doAs(secret, "POST", "/api/v1/content", map[string]any{"html": "x"}); resp.StatusCode != 401 || !strings.Contains(string(data), "disabled") {
		t.Fatalf("disabled key: %d %s", resp.StatusCode, data)
	}
	admin("PATCH", "/api/v1/admin/keys/acme-ci", map[string]any{"disabled": false}, 200)
	rot := admin("POST", "/api/v1/admin/keys/acme-ci/rotate", map[string]any{"grace": "5m"}, 200)
	newSecret := rot["secret"].(string)
	if newSecret == secret || rot["key"].(map[string]any)["previousUntil"] == nil {
		t.Fatalf("rotate: %v", rot)
	}
	acme("POST", "/api/v1/content", map[string]any{"html": "old secret in grace"}, 200)
	h.as(newSecret)("POST", "/api/v1/content", map[string]any{"html": "new secret"}, 200)
	admin("POST", "/api/v1/admin/keys/renderer/rotate", nil, 409) // config keys rotate in the file
	admin("DELETE", "/api/v1/admin/keys/renderer", nil, 409)

	// Short-lived tokens: bound to the key, its scopes and optionally a
	// session; accepted in the query string where keys are not.
	if resp, data := h.do("GET", "/api/v1/sessions/"+sid+"?api_key="+cdpSecret, nil); resp.StatusCode != 401 || !strings.Contains(string(data), "query string") {
		t.Fatalf("key in query: %d %s", resp.StatusCode, data)
	}
	tok := devtools("POST", "/api/v1/auth/tokens", map[string]any{"ttl": "2m", "sessionId": sid, "scopes": []string{"sessions"}}, 201)
	token := tok["token"].(string)
	if !strings.HasPrefix(token, "smt_") || tok["subject"] != "devtools" {
		t.Fatalf("token: %v", tok)
	}
	if resp, _ := h.do("GET", "/api/v1/sessions/"+sid+"?token="+token, nil); resp.StatusCode != 200 {
		t.Fatalf("token in query: %d", resp.StatusCode)
	}
	if resp, _ := h.do("GET", "/api/v1/sessions?token="+token, nil); resp.StatusCode != 403 {
		t.Fatalf("session-bound token elsewhere: %d", resp.StatusCode)
	}
	if resp, _ := h.doAs(token, "POST", "/api/v1/sessions/"+sid+"/pages/"+pid+"/cdp", map[string]any{"method": "Page.getLayoutMetrics"}); resp.StatusCode != 403 {
		t.Fatalf("token without the cdp scope: %d", resp.StatusCode)
	}
	if resp, _ := h.doAs(token, "POST", "/api/v1/auth/tokens", nil); resp.StatusCode != 403 {
		t.Fatalf("token minting a token: %d", resp.StatusCode)
	}
	h.doAs(cdpSecret, "POST", "/api/v1/auth/tokens", map[string]any{"scopes": []string{"admin"}})
	if resp, _ := h.doAs(cdpSecret, "POST", "/api/v1/auth/tokens", map[string]any{"scopes": []string{"capture"}}); resp.StatusCode != 403 {
		t.Fatalf("token with a scope the key lacks: %d", resp.StatusCode)
	}
	if resp, _ := h.doAs(cdpSecret, "POST", "/api/v1/auth/tokens", map[string]any{"ttl": "48h"}); resp.StatusCode != 400 {
		t.Fatalf("token beyond maxTtl: %d", resp.StatusCode)
	}
	// Revoking the key kills its tokens.
	acmeTok := h.as(newSecret)("POST", "/api/v1/auth/tokens", nil, 201)["token"].(string)
	if resp, _ := h.do("POST", "/api/v1/content?token="+acmeTok, map[string]any{"html": "x"}); resp.StatusCode != 200 {
		t.Fatalf("acme token: %d", resp.StatusCode)
	}
	admin("DELETE", "/api/v1/admin/keys/acme-ci", nil, 200)
	if resp, _ := h.do("POST", "/api/v1/content?token="+acmeTok, map[string]any{"html": "x"}); resp.StatusCode != 401 {
		t.Fatalf("token of a revoked key: %d", resp.StatusCode)
	}
	if resp, _ := h.doAs(newSecret, "GET", "/api/v1/quota", nil); resp.StatusCode != 401 {
		t.Fatalf("revoked key: %d", resp.StatusCode)
	}
	// Reload picks up new configuration keys without a restart.
	reloaded := admin("POST", "/api/v1/admin/reload", nil, 200)
	if reloaded["keys"].(float64) != 2 {
		t.Fatalf("reload: %v", reloaded)
	}

	// The audit log recorded who did what, with targets and no secrets.
	devtools("DELETE", "/api/v1/sessions/"+sid, nil, 200)
	if err := h.srv.auditLog.log.Flush(); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var events []map[string]any
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var ev map[string]any
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("audit line: %v", err)
		}
		events = append(events, ev)
	}
	if len(events) < 10 {
		t.Fatalf("audit events: %d", len(events))
	}
	seen := map[string]bool{}
	for _, ev := range events {
		actor := ev["actor"].(map[string]any)
		seen[ev["action"].(string)+"@"+actor["name"].(string)] = true
		if js := mustJSONString(ev); strings.Contains(js, captureKey) || strings.Contains(js, cdpSecret) || strings.Contains(js, newSecret) {
			t.Fatalf("audit log leaks a secret: %s", js)
		}
		if ev["action"] == "createSession" && actor["name"] == "devtools" {
			if !strings.Contains(mustJSONString(ev["targets"]), h.site) {
				t.Fatalf("session creation without target: %v", ev)
			}
		}
	}
	for _, want := range []string{"content@renderer", "createSession@devtools", "pageCdp@devtools", "key.create@admin-key", "key.rotate@admin-key", "key.revoke@admin-key", "reload@admin-key", "deleteSession@devtools", "createToken@devtools"} {
		if !seen[want] {
			t.Fatalf("audit log lacks %s; have %v", want, seen)
		}
	}
	// Read-only polls are not logged by default.
	if seen["listSessions@devtools"] || seen["quota@devtools"] {
		t.Fatalf("reads were logged: %v", seen)
	}
	_ = time.Second
	_ = http.StatusOK
}
