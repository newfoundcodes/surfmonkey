package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// These tests run the picker in a real browser, the one that Surfmonkey drives,
// against pages served from this machine. They load the code that the
// bookmarklet holds (the scripts after the generator has made them into the URL),
// click elements as a person would, and then send the request that the picker
// built to the API of a real server: what comes back has to be what the picker
// said it would give.

// harness is a Surfmonkey server with a browser, in this process, and the pages
// that the tests look at, served from the same address so that a page may call
// the server without CORS.
type harness struct {
	base string

	srv    *api.Server
	site   *httptest.Server
	dir    string
	client *http.Client

	mu    sync.Mutex
	pages map[string]fixture
	calls []recordedCall
}

// fixture is a page of the tests, with the headers that it is served with.
type fixture struct {
	html    string
	headers map[string]string
}

// recordedCall is a request that reached POST /api/v1/extract.
type recordedCall struct {
	Header http.Header
	Body   []byte
}

var (
	sharedOnce sync.Once
	shared     *harness
	sharedErr  error
)

// TestMain stops the browser that the tests share.
func TestMain(m *testing.M) {
	code := m.Run()
	if shared != nil {
		shared.close()
	}
	os.Exit(code)
}

// browserHarness returns the server of the tests, starting it the first time
// and skipping the test when no browser can be started here.
func browserHarness(t *testing.T) *harness {
	t.Helper()
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if _, err := browser.FindExecutable(""); err != nil && !bundled.Available() {
		t.Skipf("no browser: %v", err)
	}
	sharedOnce.Do(func() { shared, sharedErr = newHarness() })
	if sharedErr != nil {
		t.Fatalf("cannot start the server: %v", sharedErr)
	}
	return shared
}

func newHarness() (*harness, error) {
	dir, err := os.MkdirTemp("", "surfmonkey-picker-test-")
	if err != nil {
		return nil, err
	}
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Browser.NoSandbox = true
	cfg.Security.URLPolicy.AllowLocalhost = true
	cfg.Jobs.Enabled = false
	cfg.Sessions.Persistence.Enabled = false
	cfg.Security.Tokens.Enabled = false
	cfg.Logging.RequestLogging = false
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	policy := urlpolicy.New(cfg.Security.URLPolicy)
	engine, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: logger, Policy: policy, Egress: cfg.Security.Egress})
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Browser.StartupTimeout.Std()+30*time.Second)
	defer cancel()
	if err := engine.Start(ctx); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	srv, err := api.New(api.Options{Config: cfg, Engine: engine, Logger: logger, Policy: policy})
	if err != nil {
		_ = engine.Stop(context.Background())
		_ = os.RemoveAll(dir)
		return nil, err
	}
	srv.StartBackground()
	h := &harness{srv: srv, dir: dir, pages: map[string]fixture{}}
	h.site = httptest.NewServer(http.HandlerFunc(h.serve))
	h.base = h.site.URL
	h.client = h.site.Client()
	return h, nil
}

func (h *harness) close() {
	h.site.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = h.srv.Shutdown(ctx)
	_ = os.RemoveAll(h.dir)
}

// serve answers for the pages of the tests, under /fixture/, and for the API.
func (h *harness) serve(w http.ResponseWriter, r *http.Request) {
	if name, ok := strings.CutPrefix(r.URL.Path, "/fixture/"); ok {
		h.mu.Lock()
		page, found := h.pages[name]
		h.mu.Unlock()
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		for k, v := range page.headers {
			w.Header().Set(k, v)
		}
		_, _ = io.WriteString(w, page.html)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/img/") {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/api/v1/extract" && r.Method == http.MethodPost {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.mu.Lock()
		h.calls = append(h.calls, recordedCall{Header: r.Header.Clone(), Body: body})
		h.mu.Unlock()
	}
	h.srv.Handler().ServeHTTP(w, r)
}

// page registers a page and returns its address.
func (h *harness) page(name, html string) string {
	return h.pageWith(name, html, nil)
}

// pageWith registers a page that is served with headers.
func (h *harness) pageWith(name, html string, headers map[string]string) string {
	h.mu.Lock()
	h.pages[name] = fixture{html: html, headers: headers}
	h.mu.Unlock()
	return h.base + "/fixture/" + name
}

func (h *harness) recorded() []recordedCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]recordedCall(nil), h.calls...)
}

func (h *harness) post(path string, body any) (int, []byte) {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		js, err := json.Marshal(b)
		if err != nil {
			panic(err)
		}
		rd = bytes.NewReader(js)
	}
	req, err := http.NewRequest(http.MethodPost, h.base+path, rd)
	if err != nil {
		panic(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

// evaluate runs a script in the page, as the API's evaluate does, and returns
// what it returns.
func (h *harness) evaluate(t *testing.T, pageURL, expression string) json.RawMessage {
	t.Helper()
	status, body := h.post("/api/v1/evaluate", map[string]any{"url": pageURL, "expression": expression, "waitUntil": "load"})
	if status != 200 {
		t.Fatalf("evaluate: HTTP %d\n%s", status, body)
	}
	var out struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("evaluate: %v\n%s", err, body)
	}
	return out.Result
}

// extractResponse is what POST /api/v1/extract answers.
type extractResponse struct {
	Total int                      `json:"total"`
	Count int                      `json:"count"`
	Items []map[string]interface{} `json:"items"`
}

func (h *harness) extract(t *testing.T, request any) extractResponse {
	t.Helper()
	status, body := h.post("/api/v1/extract", request)
	if status != 200 {
		js, _ := json.Marshal(request)
		t.Fatalf("extract: HTTP %d\nrequest %s\n%s", status, js, body)
	}
	var out extractResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("extract: %v\n%s", err, body)
	}
	return out
}

// ---------------------------------------------------------------------------
// Driving the picker.

// pickerState is what the driver reads from the picker after the steps.
type pickerState struct {
	Request map[string]any `json:"request"`
	Preview struct {
		Total int              `json:"total"`
		Items []map[string]any `json:"items"`
	} `json:"preview"`
	Mode    string `json:"mode"`
	Single  bool   `json:"single"`
	Note    string `json:"note"`
	Root    string `json:"root"`
	Items   int    `json:"items"`
	Choice  int    `json:"choice"`
	Choices []struct {
		Selector string `json:"selector"`
		Count    int    `json:"count"`
		Kind     string `json:"kind"`
	} `json:"choices"`
	Fields []pickedField `json:"fields"`
	Out    string        `json:"out"`
	Extra  any           `json:"extra"`
}

type pickedField struct {
	Name      string `json:"name"`
	Selector  string `json:"selector"`
	Single    string `json:"single"`
	Attribute string `json:"attribute"`
	Multiple  bool   `json:"multiple"`
	Hits      int    `json:"hits"`
	Total     int    `json:"total"`
	List      *struct {
		Selector string `json:"selector"`
		Count    int    `json:"count"`
	} `json:"list"`
}

// driver is what the steps of a test use: pick clicks an element by its
// selector in the page, ui finds a control of the panel, press clicks it, and
// state reads what the picker has made of it all.
const driver = `
var NS = window.__surfmonkeyPicker;
var s = NS.session;
var core = NS.core;
function $(sel, root) {
  var e = (root || document).querySelector(sel);
  if (!e) throw new Error("no element for " + sel);
  return e;
}
function pick(sel) { s.pick($(sel)); }
function ui(sel) {
  var e = s.host.shadowRoot.querySelector(sel);
  if (!e) throw new Error("no control for " + sel);
  return e;
}
function press(sel) { ui(sel).click(); }
function pressText(text) {
  var all = s.host.shadowRoot.querySelectorAll("button");
  for (var i = 0; i < all.length; i++) if (all[i].textContent === text) { all[i].click(); return; }
  throw new Error("no button " + text);
}
function box(name) {
  var boxes = s.host.shadowRoot.querySelectorAll("div.field");
  for (var i = 0; i < boxes.length; i++) if (boxes[i].querySelector("input.name").value === name) return boxes[i];
  throw new Error("no value named " + name);
}
function setAttr(name, value) {
  var e = box(name).querySelector("select[aria-label='What to read']");
  e.value = value;
  e.dispatchEvent(new Event("change", { bubbles: true }));
}
function layer(kind) { return s.host.shadowRoot.querySelectorAll(".layer .box" + (kind ? "." + kind : "")).length; }
function later(ms, f) { return new Promise(function (resolve) { setTimeout(function () { resolve(f()); }, ms); }); }
function type(sel, value) {
  var e = ui(sel);
  e.value = value;
  e.dispatchEvent(new Event("input", { bubbles: true }));
}
function choose(sel, value) {
  var e = ui(sel);
  e.value = value;
  e.dispatchEvent(new Event("change", { bubbles: true }));
}
function tick(sel, on) {
  var e = ui(sel);
  if (e.checked !== on) { e.checked = on; e.dispatchEvent(new Event("change", { bubbles: true })); }
}
function state(extra) {
  var req = s.build();
  var m = s.model;
  return {
    request: req,
    preview: core.preview(m, document, 100000),
    mode: s.mode, single: s.single, note: s.note, root: m.root,
    items: s.items.length, choice: s.choice,
    choices: s.choices.map(function (c) { return { selector: c.selector, count: c.count, kind: c.kind }; }),
    fields: m.fields.map(function (f) {
      return { name: f.name, selector: f.selector, single: f.single, attribute: f.attribute, multiple: f.multiple,
               hits: f.hits, total: f.total, list: f.list ? { selector: f.list.selector, count: f.list.count } : null };
    }),
    out: ui("textarea.out").value,
    extra: extra === undefined ? null : extra
  };
}
`

// runPicker loads the bookmarklet into the page, as the browser would, runs the
// steps (the body of a function that ends by returning state()) and reads the
// state of the picker.
func (h *harness) runPicker(t *testing.T, pageURL, steps string) pickerState {
	t.Helper()
	var st pickerState
	h.script(t, pageURL, steps, &st)
	return st
}

// script is runPicker for steps that return something else than the state.
func (h *harness) script(t *testing.T, pageURL, steps string, out any) {
	t.Helper()
	code, err := bookmarkletSource()
	if err != nil {
		t.Fatal(err)
	}
	expr := "(function () {\n" + code + "\n" + driver + "\n" + steps + "\n})()"
	mustUnmarshal(t, h.evaluate(t, pageURL, expr), out)
}

// verify sends the request that the picker built to the API and checks that
// what it extracts is what the picker said that it would give.
func (h *harness) verify(t *testing.T, st pickerState) extractResponse {
	t.Helper()
	ext := h.extract(t, st.Request)
	if ext.Total != st.Preview.Total {
		t.Errorf("the API finds %d items, the picker said %d\nrequest %v", ext.Total, st.Preview.Total, st.Request)
	}
	if len(ext.Items) != len(st.Preview.Items) {
		t.Fatalf("the API returns %d items, the picker said %d", len(ext.Items), len(st.Preview.Items))
	}
	for i := range ext.Items {
		if !reflect.DeepEqual(ext.Items[i], st.Preview.Items[i]) {
			t.Errorf("item %d: the API gives %v, the picker said %v", i, ext.Items[i], st.Preview.Items[i])
		}
	}
	return ext
}

func fieldNamed(t *testing.T, st pickerState, name string) pickedField {
	t.Helper()
	for _, f := range st.Fields {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("no value named %q among %v", name, fieldNames(st))
	return pickedField{}
}

func fieldNames(st pickerState) []string {
	out := make([]string, 0, len(st.Fields))
	for _, f := range st.Fields {
		out = append(out, f.Name)
	}
	return out
}

func requestFields(t *testing.T, st pickerState) []map[string]any {
	t.Helper()
	list, _ := st.Request["fields"].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, f := range list {
		out = append(out, f.(map[string]any))
	}
	return out
}

func describe(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func mustUnmarshal(t *testing.T, raw []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
}
