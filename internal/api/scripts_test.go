package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestAPIRegisteredScripts runs vetted scripts by id while client JavaScript
// is disabled: evaluate (one-shot, page, step), waits, init scripts and
// emulation, plus listing, reload and the error codes.
func TestAPIRegisteredScripts(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("title.js", "// The document title\ndocument.title")
	write("sum.js", "/* Adds numbers */\n(a, b) => a + b")
	write("mark.js", "// Marks the document\nwindow.__marked = true; document.documentElement.setAttribute('data-marked', '1')")
	write("ready.js", "() => document.readyState === 'complete' && window.__marked === true")
	h := startAPIWith(t, func(c *config.Config) {
		c.Security.DisableEvaluate = true
		c.Security.Scripts.Dir = dir
	})

	// Client JavaScript is refused ...
	resp, data := h.do("POST", "/api/v1/evaluate", map[string]any{"url": h.site, "expression": "1 + 1"})
	if resp.StatusCode != 501 || !strings.Contains(string(data), "evaluate_disabled") {
		t.Fatalf("client js: %d %s", resp.StatusCode, data)
	}
	// ... registered scripts run, with arguments for functions.
	out := h.json("POST", "/api/v1/evaluate", map[string]any{"url": h.site, "scriptId": "title"}, 200)
	if out["result"] != "API Test" {
		t.Fatalf("title script: %v", out["result"])
	}
	out = h.json("POST", "/api/v1/evaluate", map[string]any{"url": h.site, "scriptId": "sum", "args": []any{40, 2}}, 200)
	if out["result"] != float64(42) {
		t.Fatalf("sum script: %v", out["result"])
	}
	// Unknown and malformed ids, and both fields at once.
	resp, data = h.do("POST", "/api/v1/evaluate", map[string]any{"url": h.site, "scriptId": "nope"})
	if resp.StatusCode != 404 || !strings.Contains(string(data), "script_not_found") {
		t.Fatalf("unknown script: %d %s", resp.StatusCode, data)
	}
	resp, _ = h.do("POST", "/api/v1/evaluate", map[string]any{"url": h.site, "scriptId": "../etc/passwd"})
	if resp.StatusCode != 400 {
		t.Fatalf("bad id: %d", resp.StatusCode)
	}
	resp, _ = h.do("POST", "/api/v1/evaluate", map[string]any{"url": h.site, "scriptId": "title", "expression": "1"})
	if resp.StatusCode != 400 {
		t.Fatalf("both fields: %d", resp.StatusCode)
	}

	// Listing never includes sources; capabilities count them.
	list := h.json("GET", "/api/v1/scripts", nil, 200)
	scripts := list["scripts"].([]any)
	if len(scripts) != 4 || scripts[0].(map[string]any)["id"] != "mark" || scripts[2].(map[string]any)["description"] != "Adds numbers" {
		t.Fatalf("list: %v", list)
	}
	if strings.Contains(fmt.Sprint(list), "document.title") {
		t.Fatal("listing leaks sources")
	}
	caps := h.json("GET", "/api/v1/capabilities", nil, 200)
	if caps["evaluate"] != false || caps["scripts"] != float64(4) {
		t.Fatalf("capabilities: evaluate=%v scripts=%v", caps["evaluate"], caps["scripts"])
	}

	// Sessions: init scripts and emulation by id, waits by id, steps by id.
	sess := h.json("POST", "/api/v1/sessions", map[string]any{"emulation": map[string]any{"injectScriptIds": []string{"mark"}}}, 201)
	sid := sess["session"].(map[string]any)["id"].(string)
	pg := h.json("POST", "/api/v1/sessions/"+sid+"/pages", map[string]any{"url": h.site}, 201)
	pid := pg["page"].(map[string]any)["id"].(string)
	P := "/api/v1/sessions/" + sid + "/pages/" + pid
	w := h.json("POST", P+"/wait", map[string]any{"scriptId": "ready", "timeout": 10000}, 200)
	if w["value"] != true {
		t.Fatalf("wait by script: %v", w)
	}
	resp, data = h.do("POST", P+"/wait", map[string]any{"function": "true"})
	if resp.StatusCode != 501 {
		t.Fatalf("client wait function: %d %s", resp.StatusCode, data)
	}
	ev := h.json("POST", P+"/evaluate", map[string]any{"scriptId": "title"}, 200)
	if ev["result"] != "API Test" {
		t.Fatalf("page evaluate by script: %v", ev)
	}
	resp, data = h.do("POST", P+"/scripts", map[string]any{"source": "window.x = 1"})
	if resp.StatusCode != 501 {
		t.Fatalf("client init script: %d %s", resp.StatusCode, data)
	}
	h.json("POST", P+"/scripts", map[string]any{"scriptId": "mark"}, 201)
	act := h.json("POST", P+"/actions", map[string]any{"steps": []map[string]any{
		{"type": "evaluate", "scriptId": "sum", "args": []any{1, 2}},
		{"type": "wait", "scriptId": "ready"},
		{"type": "initScript", "scriptId": "mark"},
		{"type": "emulate", "injectScriptIds": []string{"mark"}},
	}}, 200)
	if act["ok"] != true || !strings.Contains(fmt.Sprint(act), "3") {
		t.Fatalf("steps: %v", act)
	}
	steps, _ := act["steps"].([]any)
	if len(steps) != 4 {
		t.Fatalf("steps: %v", act)
	}
	if first, _ := steps[0].(map[string]any); first["ok"] != true {
		t.Fatalf("evaluate step: %v", first)
	}
	resp, data = h.do("POST", P+"/actions", map[string]any{"steps": []map[string]any{{"type": "evaluate", "expression": "1"}}})
	if resp.StatusCode != 501 && !strings.Contains(string(data), "evaluate_disabled") {
		t.Fatalf("client step: %d %s", resp.StatusCode, data)
	}

	// Reload picks up a new file; a broken directory keeps the old set.
	write("extra.js", "'extra'")
	rl := h.json("POST", "/api/v1/admin/reload", nil, 200)
	if rl["scripts"] != float64(5) {
		t.Fatalf("reload: %v", rl)
	}
	out = h.json("POST", "/api/v1/evaluate", map[string]any{"url": h.site, "scriptId": "extra"}, 200)
	if out["result"] != "extra" {
		t.Fatalf("new script: %v", out)
	}
	write("bad name.js", "1")
	resp, data = h.do("POST", "/api/v1/admin/reload", nil)
	if resp.StatusCode == 200 || !strings.Contains(string(data), "not a valid script id") {
		t.Fatalf("broken reload: %d %s", resp.StatusCode, data)
	}
	if h.srv.scripts.Count() != 5 {
		t.Fatal("broken reload replaced the scripts")
	}
}
