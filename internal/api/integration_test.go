package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

type apiHarness struct {
	t        testing.TB
	base     string
	site     string
	client   *http.Client
	srv      *Server
	shutdown func()
}

func startAPI(t testing.TB) *apiHarness { return startAPIWith(t, nil) }

// startAPIWith starts a server with a browser and lets the test adjust the
// configuration first.
func startAPIWith(t testing.TB, mutate func(*config.Config)) *apiHarness {
	t.Helper()
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if _, err := browser.FindExecutable(""); err != nil && !bundled.Available() {
		t.Skipf("no browser: %v", err)
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Browser.NoSandbox = true
	cfg.Security.URLPolicy.AllowLocalhost = true
	cfg.Jobs.Workers = 1
	cfg.Logging.RequestLogging = false
	if mutate != nil {
		mutate(cfg)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	policy := urlpolicy.New(cfg.Security.URLPolicy)
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: logger, Policy: policy, Egress: cfg.Security.Egress, PropagateTrace: cfg.Telemetry.Tracing.Enabled && cfg.Telemetry.Tracing.PropagateToTargets})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("start engine: %v", err)
	}
	srv, err := New(Options{Config: cfg, Engine: eng, Logger: logger, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	srv.startBackground()
	ts := httptest.NewServer(srv.Handler())
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/other":
			fmt.Fprint(w, `<html><head><title>Other</title></head><body><h1>Other</h1></body></html>`)
		case "/api":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"n":1}`)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!doctype html><html lang="en"><head><title>API Test</title><meta name="description" content="desc"></head><body>
<h1 id="h">Hello %s</h1><a id="l" href="/other">other</a><input id="q"><button id="b" onclick="document.getElementById('h').textContent='Clicked'">b</button>
<script>console.log("hi"); fetch('/api');</script><div style="height:2000px"></div></body></html>`, r.Header.Get("X-Custom"))
		}
	}))
	h := &apiHarness{t: t, base: ts.URL, site: site.URL, client: ts.Client(), srv: srv}
	var once sync.Once
	h.shutdown = func() {
		once.Do(func() {
			ts.Close()
			site.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
		})
	}
	t.Cleanup(h.shutdown)
	return h
}

func (h *apiHarness) do(method, path string, body any) (*http.Response, []byte) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rd = strings.NewReader(b)
		default:
			js, _ := json.Marshal(b)
			rd = bytes.NewReader(js)
		}
	}
	req, err := http.NewRequest(method, h.base+path, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func (h *apiHarness) json(method, path string, body any, want int) map[string]any {
	h.t.Helper()
	resp, data := h.do(method, path, body)
	if resp.StatusCode != want {
		h.t.Fatalf("%s %s: status %d want %d: %s", method, path, resp.StatusCode, want, data)
	}
	var out map[string]any
	if len(data) > 0 {
		if err := json.Unmarshal(data, &out); err != nil {
			h.t.Fatalf("%s %s: invalid json %v: %s", method, path, err, data)
		}
	}
	return out
}

func TestAPIOneShot(t *testing.T) {
	h := startAPI(t)
	resp, data := h.do("GET", "/api/v1/screenshot?url="+h.site+"&fullPage=true&format=jpeg&quality=60", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" || len(data) < 500 {
		t.Fatalf("screenshot: %d %s %d", resp.StatusCode, resp.Header.Get("Content-Type"), len(data))
	}
	if resp.Header.Get("X-Surfmonkey-Status") != "200" || resp.Header.Get("X-Surfmonkey-Final-URL") == "" {
		t.Fatalf("metadata headers missing: %v", resp.Header)
	}
	out := h.json("POST", "/api/v1/screenshot", map[string]any{"url": h.site, "encoding": "json", "selector": "#h", "headers": map[string]string{"X-Custom": "hdr"}}, 200)
	if out["contentType"] != "image/png" || out["data"] == "" || out["navigation"].(map[string]any)["status"] != float64(200) {
		t.Fatalf("json envelope %v", out)
	}
	resp, data = h.do("POST", "/api/v1/pdf", map[string]any{"url": h.site, "format": "A4"})
	if resp.StatusCode != 200 || !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatalf("pdf: %d", resp.StatusCode)
	}
	out = h.json("POST", "/api/v1/content", map[string]any{"url": h.site, "headers": map[string]string{"X-Custom": "world"}}, 200)
	if !strings.Contains(out["content"].(string), "Hello world") {
		t.Fatalf("content with header override: %v", out["content"])
	}
	out = h.json("POST", "/api/v1/text", map[string]any{"url": h.site, "selector": "#h"}, 200)
	if out["content"] != "Hello" {
		t.Fatalf("text: %v", out["content"])
	}
	// Raw HTML without a base URL is served locally and must pass the URL policy.
	out = h.json("POST", "/api/v1/text", map[string]any{"html": "<h1>Inline</h1><p>document</p>"}, 200)
	if !strings.Contains(out["content"].(string), "Inline") {
		t.Fatalf("html render: %v", out["content"])
	}
	out = h.json("POST", "/api/v1/text", map[string]any{"html": "<h1>Based</h1>", "baseUrl": h.site}, 200)
	if !strings.Contains(out["content"].(string), "Based") {
		t.Fatalf("html render with base: %v", out["content"])
	}
	out = h.json("POST", "/api/v1/text", map[string]any{"html": "<h1>x</h1>", "baseUrl": "http://169.254.169.254/"}, 403)
	if out["code"] != "url_denied" {
		t.Fatalf("private baseUrl should be denied: %v", out)
	}
	out = h.json("POST", "/api/v1/metadata", map[string]any{"url": h.site}, 200)
	if out["data"].(map[string]any)["title"] != "API Test" {
		t.Fatalf("metadata %v", out["data"])
	}
	out = h.json("POST", "/api/v1/evaluate", map[string]any{"url": h.site, "expression": "document.title.toUpperCase()"}, 200)
	if out["result"] != "API TEST" {
		t.Fatalf("evaluate %v", out)
	}
	out = h.json("POST", "/api/v1/extract", map[string]any{"url": h.site, "fields": []map[string]any{{"name": "t", "selector": "h1"}, {"name": "link", "selector": "#l", "attribute": "href"}}}, 200)
	item := out["items"].([]any)[0].(map[string]any)
	if item["t"] != "Hello" || !strings.HasSuffix(item["link"].(string), "/other") {
		t.Fatalf("extract %v", item)
	}
	out = h.json("POST", "/api/v1/fetch", map[string]any{"url": h.site, "includeConsole": true, "includeNetwork": true, "waitUntil": "networkidle"}, 200)
	nav := out["navigation"].(map[string]any)
	if nav["status"] != float64(200) || len(out["console"].([]any)) == 0 || len(out["network"].([]any)) < 2 {
		t.Fatalf("fetch %v", out)
	}
	out = h.json("POST", "/api/v1/render", map[string]any{"url": h.site, "include": []string{"screenshot", "html", "seo", "info"}}, 200)
	if out["screenshot"] == nil || out["html"] == nil || out["seo"] == nil || out["info"] == nil {
		t.Fatalf("render bundle keys %v", mapKeys(out))
	}
	out = h.json("POST", "/api/v1/seo", map[string]any{"url": h.site}, 200)
	if _, ok := out["data"].(map[string]any)["score"]; !ok {
		t.Fatal("seo score missing")
	}
	out = h.json("POST", "/api/v1/automate", map[string]any{"url": h.site, "steps": []map[string]any{
		{"type": "fill", "selector": "#q", "value": "v"},
		{"type": "click", "selector": "#b"},
		{"type": "wait", "text": "Clicked", "timeout": 3000},
		{"type": "assert", "expression": "document.getElementById('q').value === 'v'"},
		{"type": "click", "selector": "#l", "waitForNavigation": true},
		{"type": "info"},
	}}, 200)
	if out["ok"] != true {
		t.Fatalf("automate %v", out)
	}
	steps := out["steps"].([]any)
	last := steps[len(steps)-1].(map[string]any)
	if last["result"].(map[string]any)["title"] != "Other" {
		t.Fatalf("automate final info %v", last)
	}
	resp, data = h.do("POST", "/api/v1/automate", map[string]any{"url": h.site, "steps": []map[string]any{{"type": "assert", "expression": "false", "message": "nope"}}})
	if resp.StatusCode != 422 || !strings.Contains(string(data), "nope") {
		t.Fatalf("failed assert should yield 422: %d %s", resp.StatusCode, data)
	}
	out = h.json("POST", "/api/v1/compare", map[string]any{"before": map[string]any{"url": h.site}, "after": map[string]any{"url": h.site + "/other"}, "includeDiffImage": true}, 200)
	if out["match"] == true || out["diffPixels"].(float64) == 0 || out["diffImage"] == "" {
		t.Fatalf("compare %v", mapKeys(out))
	}
	out = h.json("POST", "/api/v1/batch", map[string]any{"concurrency": 2, "operations": []map[string]any{
		{"id": "a", "type": "metadata", "request": map[string]any{"url": h.site}},
		{"id": "b", "type": "screenshot", "request": map[string]any{"url": h.site}},
		{"id": "c", "type": "content", "request": map[string]any{"url": "http://127.0.0.1:1/"}},
	}}, 200)
	if out["succeeded"] != float64(2) || out["failed"] != float64(1) {
		t.Fatalf("batch %v", out)
	}
	resp, data = h.do("POST", "/api/v1/content", map[string]any{"url": "http://127.0.0.1:1/"})
	if resp.StatusCode != 502 || !strings.Contains(string(data), "navigation_failed") {
		t.Fatalf("navigation failure: %d %s", resp.StatusCode, data)
	}
	resp, data = h.do("POST", "/api/v1/text", map[string]any{"url": h.site, "waitForSelector": "#missing", "timeout": 1500})
	if resp.StatusCode != 504 {
		t.Fatalf("wait timeout should be 504: %d %s", resp.StatusCode, data)
	}
}

func TestAPISessions(t *testing.T) {
	h := startAPI(t)
	out := h.json("POST", "/api/v1/sessions", map[string]any{"name": "s", "url": h.site}, 201)
	sess := out["session"].(map[string]any)
	sid := sess["id"].(string)
	pid := out["page"].(map[string]any)["id"].(string)
	if out["navigation"].(map[string]any)["status"] != float64(200) {
		t.Fatalf("session create nav %v", out["navigation"])
	}
	P := "/api/v1/sessions/" + sid + "/pages/" + pid

	list := h.json("GET", "/api/v1/sessions", nil, 200)
	if list["count"] != float64(1) {
		t.Fatalf("list %v", list)
	}
	out = h.json("POST", P+"/click", map[string]any{"selector": "#l", "waitForNavigation": true}, 200)
	if out["navigation"].(map[string]any)["title"] != "Other" {
		t.Fatalf("click nav %v", out)
	}
	if out := h.json("POST", P+"/back", map[string]any{}, 200); out["title"] != "API Test" {
		t.Fatalf("back %v", out)
	}
	h.json("PUT", P+"/cookies", map[string]any{"cookies": []map[string]any{{"name": "c", "value": "1", "url": h.site}}}, 200)
	cookies := h.json("GET", P+"/cookies", nil, 200)
	if cookies["count"] != float64(1) {
		t.Fatalf("cookies %v", cookies)
	}
	h.json("PUT", P+"/storage/local", map[string]any{"items": map[string]string{"k": "v"}}, 200)
	if got := h.json("GET", P+"/storage/local/k", nil, 200); got["value"] != "v" {
		t.Fatalf("storage %v", got)
	}
	h.json("DELETE", P+"/storage/local/k", nil, 200)
	if got := h.json("GET", P+"/storage/local/k", nil, 200); got["exists"] != false {
		t.Fatalf("storage after delete %v", got)
	}
	con := h.json("GET", P+"/console", nil, 200)
	if con["count"].(float64) < 1 {
		t.Fatalf("console %v", con)
	}
	net := h.json("GET", P+"/network/requests?type=Document", nil, 200)
	if net["count"].(float64) < 2 {
		t.Fatalf("network %v", net)
	}
	reqs := net["requests"].([]any)
	rid := reqs[0].(map[string]any)["requestId"].(string)
	if one := h.json("GET", P+"/network/requests/"+rid, nil, 200); one["requestId"] != rid {
		t.Fatalf("request lookup %v", one)
	}
	rules := h.json("POST", P+"/network/intercept", map[string]any{"rules": []map[string]any{{"urlPattern": "*/other", "action": "fulfill", "status": 200, "contentType": "text/html", "body": "<h1 id='m'>mock</h1>"}}}, 201)
	if rules["count"] != float64(1) {
		t.Fatalf("rules %v", rules)
	}
	h.json("POST", P+"/navigate", map[string]any{"url": h.site + "/other"}, 200)
	if txt := h.json("GET", P+"/text?selector=%23m", nil, 200); txt["content"] != "mock" {
		t.Fatalf("intercepted content %v", txt)
	}
	h.json("DELETE", P+"/network/intercept", nil, 200)
	emu := h.json("POST", P+"/emulation", map[string]any{"device": "Pixel 7", "colorScheme": "dark"}, 200)
	if emu["viewport"].(map[string]any)["width"] != float64(412) {
		t.Fatalf("emulation %v", emu["viewport"])
	}
	h.json("DELETE", P+"/emulation", nil, 200)
	if vp := h.json("GET", P+"/viewport", nil, 200); vp["width"] != float64(1280) {
		t.Fatalf("viewport reset %v", vp)
	}
	resp, data := h.do("GET", P+"/screenshot?format=webp", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/webp" {
		t.Fatalf("page screenshot %d %s", resp.StatusCode, data)
	}
	resp, data = h.do("GET", P+"/pdf", nil)
	if resp.StatusCode != 200 || !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatalf("page pdf %d", resp.StatusCode)
	}
	har := h.json("GET", P+"/network/har", nil, 200)
	if len(har["log"].(map[string]any)["entries"].([]any)) == 0 {
		t.Fatal("har empty")
	}
	if cdp := h.json("POST", P+"/cdp", map[string]any{"method": "Page.getLayoutMetrics"}, 200); cdp["result"] == nil {
		t.Fatalf("cdp %v", cdp)
	}
	resp, data = h.do("POST", P+"/cdp", map[string]any{"method": "Browser.close"})
	if resp.StatusCode != 400 {
		t.Fatalf("denied cdp method %d %s", resp.StatusCode, data)
	}
	a11y, _ := h.do("GET", P+"/accessibility?nested=true", nil)
	if a11y.StatusCode != 200 {
		t.Fatalf("a11y %d", a11y.StatusCode)
	}
	perf := h.json("GET", P+"/performance", nil, 200)
	if perf["metrics"] == nil {
		t.Fatal("performance metrics missing")
	}
	frames := h.json("GET", P+"/frames", nil, 200)
	if frames["url"] == "" {
		t.Fatal("frames missing url")
	}
	hist := h.json("GET", P+"/history", nil, 200)
	if len(hist["entries"].([]any)) < 2 {
		t.Fatalf("history %v", hist)
	}
	scr := h.json("POST", P+"/scripts", map[string]any{"source": "window.__injected = 1"}, 201)
	h.json("POST", P+"/reload", map[string]any{}, 200)
	if ev := h.json("POST", P+"/evaluate", map[string]any{"expression": "window.__injected"}, 200); ev["result"] != float64(1) {
		t.Fatalf("init script %v", ev)
	}
	h.json("DELETE", P+"/scripts/"+scr["id"].(string), nil, 200)
	h.json("PUT", P+"/dialogs/policy", map[string]any{"action": "dismiss"}, 200)
	h.json("POST", P+"/evaluate", map[string]any{"expression": "setTimeout(() => window.__d = confirm('x'), 10); true"}, 200)
	time.Sleep(300 * time.Millisecond)
	if d := h.json("GET", P+"/dialogs", nil, 200); len(d["dialogs"].([]any)) != 1 {
		t.Fatalf("dialogs %v", d)
	}
	act := h.json("POST", P+"/actions", map[string]any{"steps": []map[string]any{{"type": "scroll", "to": "bottom"}, {"type": "info"}}}, 200)
	if act["ok"] != true {
		t.Fatalf("actions %v", act)
	}
	h.json("PATCH", "/api/v1/sessions/"+sid, map[string]any{"ttl": 30000, "name": "renamed"}, 200)
	if got := h.json("GET", "/api/v1/sessions/"+sid, nil, 200); got["name"] != "renamed" || got["ttlMs"] != float64(30000) {
		t.Fatalf("patch %v", got)
	}
	// Second page and SSE stream.
	p2 := h.json("POST", "/api/v1/sessions/"+sid+"/pages", map[string]any{}, 201)
	pid2 := p2["page"].(map[string]any)["id"].(string)
	P2 := "/api/v1/sessions/" + sid + "/pages/" + pid2
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", h.base+P2+"/events?types=navigation,request", nil)
	stream, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("sse content type %q", stream.Header.Get("Content-Type"))
	}
	navDone := make(chan struct{})
	go func() {
		defer close(navDone)
		resp, _ := h.do("POST", P2+"/navigate", map[string]any{"url": h.site})
		if resp.StatusCode != 200 {
			t.Errorf("background navigate status %d", resp.StatusCode)
		}
	}()
	reader := bufio.NewReader(stream.Body)
	seen := map[string]bool{}
	for !seen["hello"] || !seen["navigation"] || !seen["request"] {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("sse ended early: %v (seen %v)", err, seen)
		}
		if strings.HasPrefix(line, "event: ") {
			seen[strings.TrimSpace(strings.TrimPrefix(line, "event: "))] = true
		}
	}
	cancel()
	<-navDone
	pages := h.json("GET", "/api/v1/sessions/"+sid+"/pages", nil, 200)
	if pages["count"] != float64(2) {
		t.Fatalf("pages %v", pages)
	}
	h.json("DELETE", P2, nil, 200)
	h.json("DELETE", "/api/v1/sessions/"+sid, nil, 200)
	h.json("GET", "/api/v1/sessions/"+sid, nil, 404)
	h.json("GET", P+"/url", nil, 404)
}

func TestAPIJobsAndAdmin(t *testing.T) {
	h := startAPI(t)
	job := h.json("POST", "/api/v1/jobs", map[string]any{"type": "screenshot", "request": map[string]any{"url": h.site}, "metadata": map[string]string{"k": "v"}}, 202)
	id := job["id"].(string)
	var got map[string]any
	for i := 0; i < 100; i++ {
		got = h.json("GET", "/api/v1/jobs/"+id, nil, 200)
		if got["status"] == "succeeded" || got["status"] == "failed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got["status"] != "succeeded" || got["resultContentType"] != "image/png" {
		t.Fatalf("job %v", got)
	}
	resp, data := h.do("GET", "/api/v1/jobs/"+id+"/result", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || len(data) < 100 {
		t.Fatalf("job result %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	list := h.json("GET", "/api/v1/jobs?status=succeeded", nil, 200)
	if list["count"] != float64(1) {
		t.Fatalf("jobs list %v", list)
	}
	h.json("DELETE", "/api/v1/jobs/"+id, nil, 200)
	h.json("GET", "/api/v1/jobs/"+id, nil, 404)
	failed := h.json("POST", "/api/v1/jobs", map[string]any{"type": "content", "request": map[string]any{"url": "http://127.0.0.1:1/"}}, 202)
	for i := 0; i < 100; i++ {
		got = h.json("GET", "/api/v1/jobs/"+failed["id"].(string), nil, 200)
		if got["status"] == "failed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got["status"] != "failed" || got["error"].(map[string]any)["code"] != "navigation_failed" {
		t.Fatalf("failed job %v", got)
	}
	resp, _ = h.do("GET", "/api/v1/jobs/"+failed["id"].(string)+"/result", nil)
	if resp.StatusCode != 409 {
		t.Fatalf("result of failed job should be 409, got %d", resp.StatusCode)
	}
	health := h.json("GET", "/health", nil, 200)
	if health["status"] != "ok" {
		t.Fatalf("health %v", health)
	}
	info := h.json("GET", "/api/v1/system/info", nil, 200)
	if info["browser"].(map[string]any)["healthy"] != true {
		t.Fatalf("system info %v", info)
	}
	pool := h.json("GET", "/api/v1/admin/browser", nil, 200)
	if pool["healthy"] != true {
		t.Fatalf("pool %v", pool)
	}
	targets := h.json("GET", "/api/v1/admin/browser/targets", nil, 200)
	if targets["count"].(float64) < 1 {
		t.Fatalf("targets %v", targets)
	}
	h.json("POST", "/api/v1/sessions", map[string]any{"name": "to-close"}, 201)
	closed := h.json("DELETE", "/api/v1/admin/sessions", nil, 200)
	if closed["count"] != float64(1) {
		t.Fatalf("admin close %v", closed)
	}
	h.json("POST", "/api/v1/admin/gc", nil, 200)
	resp, data = h.do("GET", "/metrics", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(data), "surfmonkey_browser_operations_total") {
		t.Fatalf("metrics %d", resp.StatusCode)
	}
}

func mapKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
