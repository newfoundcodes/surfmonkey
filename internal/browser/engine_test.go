package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// testEngine starts an engine for integration tests, or skips when no browser
// is available.
func testEngine(t *testing.T, mutate ...func(*config.Config)) *Engine {
	t.Helper()
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if !bundled.Available() {
		if _, err := FindExecutable(""); err != nil {
			t.Skipf("no browser available: %v", err)
		}
	}
	cfg := config.Default()
	cfg.Browser.NoSandbox = true
	cfg.Browser.StartupTimeout = config.Duration(60 * time.Second)
	for _, m := range mutate {
		m(cfg)
	}
	eng, err := New(Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("start engine: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = eng.Stop(ctx)
	})
	return eng
}

func testServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var mu sync.Mutex
	hits := map[string]int{}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Test", "yes")
		http.SetCookie(w, &http.Cookie{Name: "served", Value: "1", Path: "/"})
		fmt.Fprintf(w, `<!doctype html><html lang="en"><head><title>Surfmonkey Test</title><meta name="description" content="A test page"></head>
<body><h1 id="title">Hello %s</h1><p class="para">first</p><p class="para">second</p>
<a href="/other" id="link">other</a><img src="/img.png" alt="pic">
<form id="f" action="/submit" method="post"><input name="q" id="q"><select id="sel"><option value="a">A</option><option value="b">B</option></select><input type="checkbox" id="cb"><button type="submit">go</button></form>
<script>console.log("hello console", {a:1}); window.__ready = true; fetch("/api/data").then(r => r.json()).then(d => { window.__data = d; });</script>
<div style="height:3000px"></div><p id="bottom">bottom</p></body></html>`, r.Header.Get("X-Custom"))
	})
	// The browser asks for an icon whenever it likes. "/" would answer that too and set its cookie, in a context that
	// opened another page and should have none.
	mux.HandleFunc("/favicon.ico", http.NotFound)
	mux.HandleFunc("/other", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><title>Other</title></head><body><h1>Other page</h1></body></html>`)
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/other", http.StatusFound)
	})
	mux.HandleFunc("/api/data", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"n":42}`)
	})
	mux.HandleFunc("/img.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A})
	})
	mux.HandleFunc("/post", func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, 1024)
		n, _ := r.Body.Read(body)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<html><body><pre id="m">%s</pre><pre id="b">%s</pre><pre id="h">%s</pre></body></html>`, r.Method, string(body[:n]), r.Header.Get("X-Custom"))
	})
	mux.HandleFunc("/status/500", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprint(w, "<html><body>boom</body></html>")
	})
	mux.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "admin" || p != "secret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><h1 id="ok">authenticated</h1></body></html>`)
	})
	mux.HandleFunc("/dialog", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><script>window.__r = confirm("sure?");</script></body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newTestPage(t *testing.T, eng *Engine) (*Session, *Page) {
	t.Helper()
	ctx := context.Background()
	sess, err := eng.Sessions.Create(ctx, SessionOptions{Name: t.Name()}, false)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	t.Cleanup(func() { _ = eng.Sessions.Close(sess.ID, "test done") })
	pg, err := sess.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatalf("new page: %v", err)
	}
	return sess, pg
}

func TestIntegrationNavigateAndCapture(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	res, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/", WaitUntil: "networkidle", Headers: map[string]string{"X-Custom": "world"}})
	if err != nil {
		t.Fatalf("navigate: %v", err)
	}
	if res.Status != 200 || res.Title != "Surfmonkey Test" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Headers["X-Test"] != "yes" {
		t.Fatalf("response headers missing: %v", res.Headers)
	}
	if res.Timing == nil {
		t.Fatal("timing missing")
	}

	text, err := pg.Text(ctx, ElementRef{Selector: "#title"}, false)
	if err != nil || text != "Hello world" {
		t.Fatalf("header override not applied: %q %v", text, err)
	}

	shot, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "png"})
	if err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	if shot.Width != 1280 || shot.Height != 800 || len(shot.Data) < 100 {
		t.Fatalf("unexpected screenshot: %dx%d %d bytes", shot.Width, shot.Height, len(shot.Data))
	}
	full, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "jpeg", Quality: 70, FullPage: true})
	if err != nil {
		t.Fatalf("full screenshot: %v", err)
	}
	if full.Height <= 800 {
		t.Fatalf("full page screenshot should be taller than viewport: %d", full.Height)
	}
	el, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "webp", Selector: "#title"})
	if err != nil {
		t.Fatalf("element screenshot: %v", err)
	}
	if el.Width == 0 || el.Width >= 1280 {
		t.Fatalf("element screenshot has odd width %d", el.Width)
	}

	pdf, err := pg.PDF(ctx, PDFOptions{Format: "A4", Margin: "10mm"})
	if err != nil {
		t.Fatalf("pdf: %v", err)
	}
	if !strings.HasPrefix(string(pdf.Data), "%PDF") {
		t.Fatal("pdf data is not a pdf")
	}

	html, err := pg.Content(ctx, ElementRef{})
	if err != nil || !strings.Contains(html, "<title>Surfmonkey Test</title>") {
		t.Fatalf("content: %v", err)
	}

	ev, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "window.__ready && document.querySelectorAll('p.para').length"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if string(ev.Result) != "2" {
		t.Fatalf("evaluate result %s", ev.Result)
	}
	ev, err = pg.Evaluate(ctx, EvaluateOptions{Expression: "const x = 40; return x + 2;"})
	if err != nil || string(ev.Result) != "42" {
		t.Fatalf("statement evaluate: %v %s", err, ev.Result)
	}
	ev, err = pg.Evaluate(ctx, EvaluateOptions{Expression: "(a, b) => a * b", Args: []json.RawMessage{json.RawMessage("6"), json.RawMessage("7")}})
	if err != nil || string(ev.Result) != "42" {
		t.Fatalf("function evaluate: %v %s", err, ev.Result)
	}
	if _, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "throw new Error('nope')"}); err == nil {
		t.Fatal("expected exception")
	} else if AsError(err).Code != CodeJSException {
		t.Fatalf("expected js exception code, got %v", AsError(err).Code)
	}

	q, err := pg.Query(ctx, ElementQuery{Selector: "p.para"})
	if err != nil || q.Count != 2 || q.Elements[1].Text != "second" {
		t.Fatalf("query: %+v %v", q, err)
	}
	ex, err := pg.Extract(ctx, ExtractSpec{Fields: []ExtractField{{Name: "title", Selector: "h1"}, {Name: "paras", Selector: "p.para", Multiple: true}, {Name: "link", Selector: "#link", Attribute: "href"}}})
	if err != nil || ex.Count != 1 {
		t.Fatalf("extract: %+v %v", ex, err)
	}
	var item map[string]any
	_ = json.Unmarshal(ex.Items[0], &item)
	if item["title"] != "Hello world" || !strings.HasSuffix(item["link"].(string), "/other") {
		t.Fatalf("extract item: %v", item)
	}

	cookies, err := pg.Cookies(ctx, nil)
	if err != nil {
		t.Fatalf("cookies: %v", err)
	}
	found := false
	for _, c := range cookies {
		if c.Name == "served" {
			found = true
		}
	}
	if !found {
		t.Fatalf("served cookie missing: %+v", cookies)
	}
	if err := pg.SetCookies(ctx, []Cookie{{Name: "custom", Value: "v", URL: srv.URL}}); err != nil {
		t.Fatalf("set cookies: %v", err)
	}
	ev, err = pg.Evaluate(ctx, EvaluateOptions{Expression: "document.cookie"})
	if err != nil || !strings.Contains(string(ev.Result), "custom=v") {
		t.Fatalf("cookie not visible: %s %v", ev.Result, err)
	}

	console := pg.Console(0, 0)
	if len(console) == 0 || !strings.Contains(console[0].Text, "hello console") {
		t.Fatalf("console not captured: %+v", console)
	}
	net := pg.Network(NetworkFilter{})
	if len(net) < 3 {
		t.Fatalf("network not captured: %d", len(net))
	}
	var apiEntry *NetworkEntry
	for i := range net {
		if strings.HasSuffix(net[i].URL, "/api/data") {
			apiEntry = &net[i]
		}
	}
	if apiEntry == nil || apiEntry.Status != 200 || !apiEntry.Finished {
		t.Fatalf("api request missing: %+v", apiEntry)
	}
	body, err := pg.GetResponseBody(ctx, apiEntry.RequestID)
	if err != nil || !strings.Contains(body.Body, `"n":42`) {
		t.Fatalf("response body: %+v %v", body, err)
	}
	meta, err := pg.Metadata(ctx)
	if err != nil || !strings.Contains(string(meta), "A test page") {
		t.Fatalf("metadata: %s %v", meta, err)
	}
	seo, err := pg.SEOAudit(ctx)
	if err != nil || !strings.Contains(string(seo), "\"score\"") {
		t.Fatalf("seo: %s %v", seo, err)
	}
	info, err := pg.Info(ctx)
	if err != nil || info.Title != "Surfmonkey Test" || info.LinkCount != 1 {
		t.Fatalf("info: %+v %v", info, err)
	}
	perf, err := pg.Performance(ctx)
	if err != nil || perf.Metrics["Nodes"] == 0 {
		t.Fatalf("performance: %+v %v", perf, err)
	}
	ax, err := pg.AccessibilityTree(ctx, 0, true, false)
	if err != nil || len(ax) == 0 {
		t.Fatalf("a11y: %v", err)
	}
	har, err := pg.ExportHAR(ctx, false, "test")
	if err != nil || len(har.Log.Entries) == 0 {
		t.Fatalf("har: %v", err)
	}
	mhtml, err := pg.MHTML(ctx)
	if err != nil || !strings.Contains(string(mhtml.Data), "multipart/related") {
		t.Fatalf("mhtml: %v", err)
	}
	frames, err := pg.FrameTree(ctx)
	if err != nil || frames == nil || frames.URL == "" {
		t.Fatalf("frames: %+v %v", frames, err)
	}
}

func TestIntegrationInputAndWaits(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Type(ctx, TypeOptions{Selector: "#q", Text: "surf"}); err != nil {
		t.Fatalf("type: %v", err)
	}
	ev, _ := pg.Evaluate(ctx, EvaluateOptions{Expression: "document.getElementById('q').value"})
	if string(ev.Result) != `"surf"` {
		t.Fatalf("typed value %s", ev.Result)
	}
	if _, err := pg.Fill(ctx, FillOptions{Selector: "#q", Value: "monkey"}); err != nil {
		t.Fatalf("fill: %v", err)
	}
	ev, _ = pg.Evaluate(ctx, EvaluateOptions{Expression: "document.getElementById('q').value"})
	if string(ev.Result) != `"monkey"` {
		t.Fatalf("filled value %s", ev.Result)
	}
	sel, err := pg.Select(ctx, SelectOptions{Selector: "#sel", Values: []string{"b"}})
	if err != nil || fmt.Sprint(sel.Value) != "[b]" {
		t.Fatalf("select: %+v %v", sel, err)
	}
	if _, err := pg.SetChecked(ctx, ElementRef{Selector: "#cb"}, true); err != nil {
		t.Fatalf("check: %v", err)
	}
	ev, _ = pg.Evaluate(ctx, EvaluateOptions{Expression: "document.getElementById('cb').checked"})
	if string(ev.Result) != "true" {
		t.Fatalf("checkbox %s", ev.Result)
	}
	if _, err := pg.Press(ctx, PressOptions{Key: "Control+a", Selector: "#q"}); err != nil {
		t.Fatalf("press: %v", err)
	}
	if _, err := pg.Hover(ctx, ElementRef{Selector: "#link"}, 0, 0); err != nil {
		t.Fatalf("hover: %v", err)
	}
	sc, err := pg.Scroll(ctx, ScrollOptions{Selector: "#bottom"})
	if err != nil || sc.Value.(ScrollPosition).Y == 0 {
		t.Fatalf("scroll: %+v %v", sc, err)
	}
	w, err := pg.WaitFor(ctx, WaitOptions{Function: "window.__data && window.__data.n === 42", Timeout: 5000})
	if err != nil || w.Condition != "function" {
		t.Fatalf("wait function: %+v %v", w, err)
	}
	if _, err := pg.WaitFor(ctx, WaitOptions{Selector: "#does-not-exist", Timeout: 300}); err == nil {
		t.Fatal("expected wait timeout")
	} else if AsError(err).Code != CodeTimeout {
		t.Fatalf("expected timeout code got %s: %v", AsError(err).Code, err)
	}
	res, err := pg.Click(ctx, ClickOptions{Selector: "#link", WaitForNavigation: true})
	if err != nil {
		t.Fatalf("click: %v", err)
	}
	if res.Navigation == nil || res.Navigation.Title != "Other" {
		t.Fatalf("click navigation: %+v", res.Navigation)
	}
	back, err := pg.Back(ctx, "load", 0)
	if err != nil || back.Title != "Surfmonkey Test" {
		t.Fatalf("back: %+v %v", back, err)
	}
	fwd, err := pg.Forward(ctx, "load", 0)
	if err != nil || fwd.Title != "Other" {
		t.Fatalf("forward: %+v %v", fwd, err)
	}
	hist, err := pg.NavigationHistory(ctx)
	if err != nil || len(hist) < 2 {
		t.Fatalf("history: %+v %v", hist, err)
	}
	// An entry that is in the history can be gone to, and one that never was is not found: the caller's
	// mistake, not a navigation that failed.
	var current int64
	for _, e := range hist {
		if e.Current {
			current = e.ID
		}
	}
	if _, err := pg.GoToHistoryEntry(ctx, hist[0].ID, "load", 0); err != nil {
		t.Fatalf("go to an entry of the history: %v", err)
	}
	if _, err := pg.GoToHistoryEntry(ctx, current, "load", 0); err != nil {
		t.Fatalf("go back to where the test was: %v", err)
	}
	if _, err := pg.GoToHistoryEntry(ctx, 987654321, "load", 0); err == nil {
		t.Fatal("expected an error for an entry that is not in the history")
	} else if got := AsError(err); got.Code != CodeNotFound || got.HTTPStatus() != 404 {
		t.Fatalf("an unknown history entry is %s (%d): %v", got.Code, got.HTTPStatus(), err)
	}
	if _, err := pg.Reload(ctx, true, "load", 0); err != nil {
		t.Fatalf("reload: %v", err)
	}
	items, err := pg.StorageSet(ctx, "local", map[string]string{"k": "v"})
	if err != nil || items != 1 {
		t.Fatalf("storage set: %d %v", items, err)
	}
	all, err := pg.StorageList(ctx, "local")
	if err != nil || all["k"] != "v" {
		t.Fatalf("storage list: %v %v", all, err)
	}
}

// A key that a page cancels gives it no character, as with a keyboard: a search box that "/" opens, and that takes the cursor,
// must not find the "/" typed into it. The keys that do something else do it once.
func TestIntegrationKeysThatAPageCancels(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/other"}); err != nil {
		t.Fatal(err)
	}
	const setUp = `document.body.innerHTML = '<input id="s"><textarea id="t"></textarea>';
document.addEventListener('keydown', (e) => { if (e.key === '/' && document.activeElement !== s) { e.preventDefault(); s.focus(); } })`
	if _, err := pg.Evaluate(ctx, EvaluateOptions{Expression: setUp}); err != nil {
		t.Fatal(err)
	}
	check := func(when, expression, want string) {
		t.Helper()
		ev, err := pg.Evaluate(ctx, EvaluateOptions{Expression: expression})
		if err != nil || string(ev.Result) != want {
			t.Fatalf("%s: %s is %s (%v), want %s", when, expression, ev.Result, err, want)
		}
	}
	if _, err := pg.Press(ctx, PressOptions{Key: "/"}); err != nil {
		t.Fatalf("press: %v", err)
	}
	check("press", "[document.activeElement.id, s.value]", `["s",""]`)
	if _, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "s.blur()"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Keyboard(ctx, KeyboardOptions{Type: "press", Key: "/"}); err != nil {
		t.Fatalf("keyboard: %v", err)
	}
	check("keyboard", "[document.activeElement.id, s.value]", `["s",""]`)
	// In the box the same key is a character, like any other.
	if _, err := pg.Type(ctx, TypeOptions{Selector: "#s", Text: "a/Q?é€"}); err != nil {
		t.Fatalf("type: %v", err)
	}
	check("type", "s.value", `"a/Q?\u00e9\u20ac"`) // the result is JSON
	if _, err := pg.Type(ctx, TypeOptions{Selector: "#t", Text: "one\ntwo"}); err != nil {
		t.Fatalf("type: %v", err)
	}
	if _, err := pg.Press(ctx, PressOptions{Key: "Enter"}); err != nil {
		t.Fatalf("press: %v", err)
	}
	check("enter", "t.value", `"one\ntwo\n"`)
	// Chromium on macOS leaves Ctrl+A to the menu of the window, so a headless one selects nothing with it.
	afterBackspace := `"one\ntwo"`
	if runtime.GOOS != "darwin" {
		if _, err := pg.Press(ctx, PressOptions{Key: "Control+a"}); err != nil {
			t.Fatalf("press: %v", err)
		}
		check("select all", "[t.selectionStart, t.selectionEnd, t.value.length]", `[0,8,8]`)
		afterBackspace = `""`
	}
	if _, err := pg.Press(ctx, PressOptions{Key: "Backspace"}); err != nil {
		t.Fatalf("press: %v", err)
	}
	check("backspace", "t.value", afterBackspace)
}

func TestIntegrationNavigationFeatures(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// POST with body through the document request override.
	res, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/post", Method: "POST", Body: "payload=1", Headers: map[string]string{"X-Custom": "hdr"}})
	if err != nil {
		t.Fatalf("post navigate: %v", err)
	}
	if res.Status != 200 {
		t.Fatalf("status %d", res.Status)
	}
	m, _ := pg.Text(ctx, ElementRef{Selector: "#m"}, false)
	b, _ := pg.Text(ctx, ElementRef{Selector: "#b"}, false)
	h, _ := pg.Text(ctx, ElementRef{Selector: "#h"}, false)
	if m != "POST" || b != "payload=1" || h != "hdr" {
		t.Fatalf("override not applied: method=%q body=%q header=%q", m, b, h)
	}

	// Redirect chain.
	res, err = pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/redirect"})
	if err != nil {
		t.Fatalf("redirect navigate: %v", err)
	}
	if len(res.Redirects) != 1 || res.Redirects[0].Status != 302 || !strings.HasSuffix(res.URL, "/other") {
		t.Fatalf("redirects not tracked: %+v", res)
	}

	// HTTP error handling.
	_, err = pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/status/500", FailOnHTTPError: true})
	if err == nil || AsError(err).Code != CodeHTTPError {
		t.Fatalf("expected http error, got %v", err)
	}

	// Network error handling.
	_, err = pg.Navigate(ctx, NavigateOptions{URL: "http://127.0.0.1:1/", Timeout: 10000})
	if err == nil || AsError(err).Code != CodeNavigationFailed {
		t.Fatalf("expected navigation failure, got %v", err)
	}

	// Render raw HTML.
	res, err = pg.Navigate(ctx, NavigateOptions{HTML: "<html><head><title>Inline</title></head><body><h1 id='x'>inline html</h1></body></html>"})
	if err != nil || res.Title != "Inline" {
		t.Fatalf("html render: %+v %v", res, err)
	}
	// HTML render with a base URL keeps a proper origin.
	res, err = pg.Navigate(ctx, NavigateOptions{HTML: "<html><body><img src='/img.png'><h1>base</h1></body></html>", BaseURL: srv.URL + "/base/"})
	if err != nil || !strings.HasPrefix(res.URL, srv.URL) {
		t.Fatalf("html base render: %+v %v", res, err)
	}

	// HTTP basic auth.
	if err := pg.SetCredentials(ctx, &Credentials{Username: "admin", Password: "secret"}); err != nil {
		t.Fatalf("credentials: %v", err)
	}
	res, err = pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/auth"})
	if err != nil || res.Status != 200 {
		t.Fatalf("auth navigate: %+v %v", res, err)
	}

	// Dialog auto handling.
	if err := pg.SetDialogPolicy(DialogPolicy{Action: "dismiss"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/dialog"}); err != nil {
		t.Fatalf("dialog navigate: %v", err)
	}
	ev, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "window.__r"})
	if err != nil || string(ev.Result) != "false" {
		t.Fatalf("dialog should have been dismissed: %s %v", ev.Result, err)
	}
	dialogs := pg.Dialogs()
	if len(dialogs) != 1 || dialogs[0].Type != "confirm" || dialogs[0].Accepted {
		t.Fatalf("dialogs: %+v", dialogs)
	}
}

func TestIntegrationInterceptionAndEmulation(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rules, err := pg.AddInterceptRules(ctx, []InterceptRule{
		{URLPattern: "*/api/data", Action: "fulfill", Status: 200, ContentType: "application/json", Body: `{"ok":true,"n":7}`},
		{ResourceTypes: []string{"image"}, Action: "block"},
	})
	if err != nil || len(rules) != 2 {
		t.Fatalf("add rules: %v", err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/", WaitUntil: "networkidle"}); err != nil {
		t.Fatal(err)
	}
	w, err := pg.WaitFor(ctx, WaitOptions{Function: "window.__data", Timeout: 5000})
	if err != nil {
		t.Fatalf("wait data: %v", err)
	}
	if !strings.Contains(string(w.Value), `"n":7`) {
		t.Fatalf("fulfilled response not used: %s", w.Value)
	}
	failed := pg.Network(NetworkFilter{FailedOnly: true})
	if len(failed) != 1 || !strings.HasSuffix(failed[0].URL, "/img.png") {
		t.Fatalf("image should be blocked: %+v", failed)
	}
	for _, r := range pg.InterceptRules() {
		if r.Hits == 0 {
			t.Fatalf("rule %s never matched", r.ID)
		}
	}
	if _, err := pg.ClearInterceptRules(ctx); err != nil {
		t.Fatal(err)
	}

	err = pg.ApplyEmulation(ctx, EmulationOptions{Device: "iPhone 14 Pro", Timezone: "Asia/Tokyo", Locale: "ja-JP", ColorScheme: "dark", Geolocation: &Geolocation{Latitude: 35.68, Longitude: 139.69}})
	if err != nil {
		t.Fatalf("emulation: %v", err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	info, err := pg.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(info.UserAgent, "iPhone") || info.Timezone != "Asia/Tokyo" || info.ColorScheme != "dark" || info.DevicePixelRatio != 3 {
		t.Fatalf("emulation not applied: %+v", info)
	}
	ev, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "[screen.width, Intl.DateTimeFormat().resolvedOptions().locale, navigator.maxTouchPoints]"})
	if err != nil || string(ev.Result) != `[393,"ja-JP",5]` {
		t.Fatalf("device metrics/locale not applied: %s %v", ev.Result, err)
	}
	if vp := pg.Viewport(); vp.Width != 393 || !vp.Mobile {
		t.Fatalf("viewport state: %+v", vp)
	}
	shot, err := pg.Screenshot(ctx, ScreenshotOptions{})
	if err != nil || shot.Width != 393*3 {
		t.Fatalf("device scale screenshot: %+v %v", shot, err)
	}
	if err := pg.ResetEmulation(ctx); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if vp := pg.Viewport(); vp.Width != 1280 {
		t.Fatalf("viewport not reset: %+v", vp)
	}

	// Raw CDP passthrough.
	raw, err := pg.RawCall(ctx, RawCommand{Method: "Page.getLayoutMetrics"})
	if err != nil || !strings.Contains(string(raw.Result), "cssLayoutViewport") {
		t.Fatalf("raw call: %v %s", err, raw.Result)
	}
	if _, err := pg.RawCall(ctx, RawCommand{Method: "Browser.close"}); err == nil {
		t.Fatal("denied method should fail")
	}
	if _, err := pg.RawCall(ctx, RawCommand{Method: "Nope.nothing"}); err == nil {
		t.Fatal("unknown method should fail")
	}
}

func TestIntegrationSessionsAndEvents(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	s1, err := eng.Sessions.Create(ctx, SessionOptions{Name: "one"}, false)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := eng.Sessions.Create(ctx, SessionOptions{Name: "two"}, false)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := s1.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := s2.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Cookies are isolated between sessions.
	if _, err := p1.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	if err := p1.SetCookies(ctx, []Cookie{{Name: "iso", Value: "1", URL: srv.URL}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Navigate(ctx, NavigateOptions{URL: srv.URL + "/other"}); err != nil {
		t.Fatal(err)
	}
	c2, err := p2.Cookies(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range c2 {
		if c.Name == "iso" {
			t.Fatal("cookie leaked between sessions")
		}
	}
	// Events.
	ch, unsub, err := p1.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	if _, err := p1.Navigate(ctx, NavigateOptions{URL: srv.URL + "/other"}); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	deadline := time.After(5 * time.Second)
	for !got["request"] || !got["response"] || !got["navigation"] || !got["lifecycle"] {
		select {
		case ev := <-ch:
			got[ev.Type] = true
		case <-deadline:
			t.Fatalf("events missing: %v", got)
		}
	}
	// Listing and closing.
	if n := len(eng.Sessions.List(false)); n != 2 {
		t.Fatalf("expected 2 sessions got %d", n)
	}
	if len(s1.Pages()) != 1 {
		t.Fatal("expected one page")
	}
	if err := s1.ClosePage(p1.ID); err != nil {
		t.Fatal(err)
	}
	if !p1.Dead() {
		t.Fatal("page should be dead")
	}
	if err := eng.Sessions.Close(s1.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Sessions.Get(s1.ID); err == nil {
		t.Fatal("closed session still listed")
	}
	// TTL reaping.
	s2.SetTTL(time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if n := eng.Sessions.Reap(); n != 1 {
		t.Fatalf("expected one reaped session got %d", n)
	}
	if !p2.Dead() {
		t.Fatal("page of reaped session should be dead")
	}
	targets, err := eng.Targets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range targets {
		if tg.TargetID == string(p2.TargetID()) {
			t.Fatal("reaped page target still open")
		}
	}
	if !eng.Healthy() || eng.Version().Product == "" {
		t.Fatal("engine should be healthy")
	}
}

func TestResolveExecutableSources(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	t.Run("system path missing", func(t *testing.T) {
		cfg := config.Default().Browser
		cfg.Source, cfg.Path = "system", filepath.Join(t.TempDir(), "nope")
		if _, _, _, err := ResolveExecutable(ctx, cfg, log); err == nil {
			t.Fatal("expected an error for a missing executable")
		}
	})
	t.Run("auto prefers explicit path", func(t *testing.T) {
		cfg := config.Default().Browser
		script := filepath.Join(t.TempDir(), "browser")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg.Path = script
		p, source, inst, err := ResolveExecutable(ctx, cfg, log)
		if err != nil || p != script || source != "system" || inst != nil {
			t.Fatalf("got %q %q %v %v", p, source, inst, err)
		}
	})
	t.Run("bundled requires embedded archive", func(t *testing.T) {
		if bundled.Available() {
			t.Skip("binary embeds a browser")
		}
		cfg := config.Default().Browser
		cfg.Source = "bundled"
		if _, _, _, err := ResolveExecutable(ctx, cfg, log); !errors.Is(err, bundled.ErrNotBundled) {
			t.Fatalf("expected ErrNotBundled, got %v", err)
		}
	})
	t.Run("embedded browser unpacks", func(t *testing.T) {
		if !bundled.Available() {
			t.Skip("binary embeds no browser")
		}
		cfg := config.Default().Browser
		cfg.Source, cfg.BundleDir = "bundled", t.TempDir()
		p, source, inst, err := ResolveExecutable(ctx, cfg, log)
		if err != nil || source != "bundled" || inst == nil || p != inst.Executable {
			t.Fatalf("got %q %q %v %v", p, source, inst, err)
		}
	})
	t.Run("headful rejects the embedded shell", func(t *testing.T) {
		if !bundled.Available() || bundledSupportsHeadful() {
			t.Skip("binary embeds no headless-only browser")
		}
		cfg := config.Default().Browser
		cfg.Source, cfg.BundleDir, cfg.Headless = "bundled", t.TempDir(), false
		if _, _, _, err := ResolveExecutable(ctx, cfg, log); !errors.Is(err, errHeadfulNotEmbedded) {
			t.Fatalf("expected errHeadfulNotEmbedded, got %v", err)
		}
		// auto falls back to a system browser when one exists, otherwise explains.
		cfg.Source = "auto"
		p, source, _, err := ResolveExecutable(ctx, cfg, log)
		if sys, serr := FindExecutable(""); serr == nil {
			if err != nil || source != "system" || p != sys {
				t.Fatalf("auto+headful should use the system browser %s, got %q %q %v", sys, p, source, err)
			}
		} else if !errors.Is(err, errHeadfulNotEmbedded) {
			t.Fatalf("auto+headful without a system browser should fail with a hint, got %v", err)
		}
	})
}

// TestSandboxFallback wraps the real browser in a script that only starts
// when --no-sandbox is present, mimicking an environment where the Chromium
// sandbox cannot be set up (restricted user namespaces). The engine must
// retry without the sandbox and report the fallback.
func TestSandboxFallback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	real, _, _, err := ResolveExecutable(context.Background(), config.Default().Browser, log)
	if err != nil {
		t.Skipf("no browser available: %v", err)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "chrome-wrapper")
	wrapper := "#!/bin/sh\ncase \" $* \" in *\" --no-sandbox \"*) exec " + shellQuote(real) + " \"$@\" ;; esac\n" +
		"echo 'Failed to move to new namespace: PID namespaces supported, Network namespace supported, but failed: errno = Operation not permitted' >&2\nexit 1\n"
	if err := os.WriteFile(script, []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	newEngine := func(fallback bool) (*Engine, error) {
		cfg := config.Default()
		cfg.Browser.Source, cfg.Browser.Path = "system", script
		cfg.Browser.NoSandbox, cfg.Browser.SandboxFallback = false, fallback
		cfg.Browser.StartupTimeout = config.Duration(60 * time.Second)
		eng, err := New(Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		err = eng.Start(ctx)
		return eng, err
	}
	eng, err := newEngine(true)
	if err != nil {
		t.Fatalf("start with fallback: %v", err)
	}
	rt := eng.Runtime()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
	_ = eng.Stop(stopCtx)
	stopCancel()
	if rt.Sandbox || !rt.SandboxFallback || rt.Source != "system" || rt.Executable != script {
		t.Fatalf("unexpected runtime info %+v", rt)
	}
	if os.Geteuid() == 0 {
		// As root the sandbox is disabled up front, so the strict mode cannot
		// be exercised.
		return
	}
	eng, err = newEngine(false)
	if err == nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
		_ = eng.Stop(stopCtx)
		stopCancel()
		t.Fatal("expected start to fail without the fallback")
	}
}

// TestSandboxFallbackAfterEarlyExit covers the other way a sandbox can fail:
// the browser answers the DevTools handshake, so the start counts as
// successful, and aborts a moment later when it spawns its first sandboxed
// helper (Alpine's Chromium does this where user namespaces are denied). The
// wrapper below lets the real browser come up, then kills it after a while
// unless --no-sandbox is present. The engine must restart it without the
// sandbox, and must restore the sandbox when the process dies just as fast
// without it, because then the sandbox was not the cause.
func TestSandboxFallbackAfterEarlyExit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	real, _, _, err := ResolveExecutable(context.Background(), config.Default().Browser, log)
	if err != nil {
		t.Skipf("no browser available: %v", err)
	}
	// Take the unprivileged paths even when the tests run as root.
	prev := geteuid
	geteuid = func() int { return 1000 }
	t.Cleanup(func() { geteuid = prev })

	// The real browser always runs with --no-sandbox, as root may require; the
	// wrapper only decides whether it lives. sleep outlasts the start-up
	// handshake, and stays well inside earlyExitWindow.
	run := shellQuote(real)
	wrappers := map[string]string{
		"sandbox kills it": "#!/bin/sh\ncase \" $* \" in *\" --no-sandbox \"*) exec " + run + " \"$@\" ;; esac\n" +
			run + " --no-sandbox \"$@\" &\npid=$!\nsleep 3\nkill -9 $pid 2>/dev/null\nwait $pid 2>/dev/null\nexit 1\n",
		"dies either way": "#!/bin/sh\n" + run + " --no-sandbox \"$@\" &\npid=$!\nsleep 3\nkill -9 $pid 2>/dev/null\nwait $pid 2>/dev/null\nexit 1\n",
	}
	start := func(t *testing.T, script string) *Engine {
		t.Helper()
		path := filepath.Join(t.TempDir(), "chrome-wrapper")
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.Browser.Source, cfg.Browser.Path = "system", path
		cfg.Browser.NoSandbox, cfg.Browser.SandboxFallback = false, true
		cfg.Browser.StartupTimeout = config.Duration(60 * time.Second)
		cfg.Browser.RestartBackoff = config.Duration(100 * time.Millisecond)
		eng, err := New(Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if err := eng.Start(ctx); err != nil {
			t.Fatalf("start: %v", err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = eng.Stop(ctx)
		})
		return eng
	}
	waitFor := func(t *testing.T, what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	t.Run("sandbox kills it", func(t *testing.T) {
		eng := start(t, wrappers["sandbox kills it"])
		if rt := eng.Runtime(); !rt.Sandbox || rt.SandboxFallback {
			t.Fatalf("the first launch must still use the sandbox, got %+v", rt)
		}
		waitFor(t, "the restart without the sandbox", func() bool {
			rt := eng.Runtime()
			insts := eng.Instances()
			return !rt.Sandbox && rt.SandboxFallback && len(insts) == 1 && insts[0].Healthy() && insts[0].unsandboxed
		})
		if got := eng.earlyFallback.Load(); got != earlyOnProbation {
			t.Fatalf("earlyFallback = %d, want on probation (%d) until the process outlives the window", got, earlyOnProbation)
		}
	})

	t.Run("dies either way", func(t *testing.T) {
		eng := start(t, wrappers["dies either way"])
		waitFor(t, "the sandbox setting to be restored", func() bool {
			rt := eng.Runtime()
			return eng.earlyFallback.Load() == earlySettled && rt.Sandbox && !rt.SandboxFallback
		})
		// Settled means settled: more early exits must not flip it again.
		time.Sleep(4 * time.Second)
		if rt := eng.Runtime(); !rt.Sandbox || rt.SandboxFallback || eng.earlyFallback.Load() != earlySettled {
			t.Fatalf("the decision changed again: %+v, state %d", rt, eng.earlyFallback.Load())
		}
	})

	t.Run("fallback disabled", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "chrome-wrapper")
		if err := os.WriteFile(path, []byte(wrappers["sandbox kills it"]), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.Browser.Source, cfg.Browser.Path = "system", path
		cfg.Browser.NoSandbox, cfg.Browser.SandboxFallback = false, false
		cfg.Browser.StartupTimeout = config.Duration(60 * time.Second)
		cfg.Browser.RestartBackoff = config.Duration(100 * time.Millisecond)
		eng, err := New(Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if err := eng.Start(ctx); err != nil {
			t.Fatalf("start: %v", err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = eng.Stop(ctx)
		})
		// The process dies after about 3 seconds; with the fallback off the
		// sandbox must stay on however often it is restarted.
		waitFor(t, "an unexpected exit", func() bool { return eng.Stats.Restarts.Load() >= 1 })
		if rt := eng.Runtime(); !rt.Sandbox || rt.SandboxFallback {
			t.Fatalf("browser.sandboxFallback=false must keep the sandbox on, got %+v", rt)
		}
	})
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func TestStartHint(t *testing.T) {
	cases := map[string]string{
		"": "",
		"chrome failed to start:\n/x/chrome: error while loading shared libraries: libnss3.so: cannot open shared object file": "shared libraries",
		"Running as root without --no-sandbox is not supported":                                                                "unprivileged user",
		"Failed to move to new namespace: PID namespaces supported":                                                            "user namespaces",
		"browser did not start within 45s":                                                                                     "startupTimeout",
		"fork/exec /srv/x: permission denied":                                                                                  "permissions",
	}
	for msg, want := range cases {
		var err error
		if msg != "" {
			err = errors.New(msg)
		}
		got := StartHint(err)
		if want == "" && got != "" {
			t.Errorf("StartHint(%q) = %q, want empty", msg, got)
		}
		if want != "" && !strings.Contains(got, want) {
			t.Errorf("StartHint(%q) = %q, want it to mention %q", msg, got, want)
		}
	}
	if !strings.Contains(StartHint(ErrBrowserNotFound), "embedded browser") {
		t.Error("ErrBrowserNotFound hint should mention the embedded browser")
	}
}
