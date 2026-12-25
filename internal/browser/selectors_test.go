package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func selectorServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Selectors</title></head><body>
<h1>Selector engines</h1>
<nav aria-label="Main"><a href="/a" id="a1">Docs</a><a href="/b" id="a2">Pricing plans</a></nav>
<button id="save" data-testid="save-btn" aria-label="Save changes">Save</button>
<button id="cancel" disabled>Cancel</button>
<label for="email">Email address</label><input id="email" name="email" placeholder="you@example.com">
<label>Nickname <input name="nick"></label>
<img id="logo" src="/img.png" alt="Company logo" title="Logo">
<ul id="list"><li>one</li><li>two</li><li style="display:none">three</li></ul>
<my-widget id="w"></my-widget>
<iframe id="outer" src="/outer" style="position:absolute;left:40px;top:300px;width:400px;height:300px;border:4px solid red;padding:6px"></iframe>
<p id="clicked"></p>
<script>
  customElements.define('my-widget', class extends HTMLElement {
    constructor() { super(); const r = this.attachShadow({mode:'open'}); r.innerHTML = '<div class="inner"><button id="shadow-btn">Shadow button</button></div>'; }
  });
  document.getElementById('save').addEventListener('click', () => { document.getElementById('clicked').textContent = 'saved'; });
  setTimeout(() => { const p = document.createElement('p'); p.id = 'late'; p.textContent = 'late arrival'; document.body.appendChild(p); }, 300);
  window.addEventListener('message', (e) => { document.getElementById('clicked').textContent = 'frame:' + e.data; });
</script></body></html>`)
	})
	mux.HandleFunc("/outer", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body style="margin:0">
<p id="outer-text">outer frame</p>
<button id="fbtn" style="position:absolute;left:20px;top:40px;width:100px;height:30px" onclick="parent.postMessage('outer-click','*')">Frame button</button>
<input id="fin">
<iframe id="inner" src="/inner" style="position:absolute;left:10px;top:120px;width:300px;height:120px;border:0"></iframe>
</body></html>`)
	})
	mux.HandleFunc("/inner", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body style="margin:0">
<button id="deep" style="position:absolute;left:30px;top:30px;width:80px;height:30px" onclick="parent.parent.postMessage('inner-click','*')">Deep</button>
<span id="deep-text">inner frame text</span>
</body></html>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestIntegrationSelectorEngines(t *testing.T) {
	eng := testEngine(t)
	srv := selectorServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		selector string
		wantID   string
	}{
		{"#save", "save"},
		{"text=Pricing", "a2"},
		{`text="Docs"`, "a1"},
		{"role=button[name=Save changes]", "save"},
		{"role=button[name*=cancel]", "cancel"},
		{"role=link[name^=Pric]", "a2"},
		{"role=navigation[name=Main] >> a >> nth=1", "a2"},
		{"testid=save-btn", "save"},
		{"aria=Save changes", "save"},
		{"label=Email", "email"},
		{"label=Nickname", ""},
		{"placeholder=you@", "email"},
		{"name=email", "email"},
		{"alt=Company", "logo"},
		{"title=Logo", "logo"},
		{"id=logo", "logo"},
		{"xpath=//button[@id='cancel']", "cancel"},
		{"//input[@name='email']", "email"},
		{"#list li >> nth=-1", ""},
		{"#list li >> visible=true >> nth=1", ""},
		{"my-widget >>> #shadow-btn", "shadow-btn"},
		{"#shadow-btn", "shadow-btn"},
		{"text=Shadow button", "shadow-btn"},
	}
	for _, c := range cases {
		res, err := pg.Query(ctx, ElementQuery{Selector: c.selector, Limit: 5})
		if err != nil {
			t.Errorf("%s: %v", c.selector, err)
			continue
		}
		if res.Count == 0 {
			t.Errorf("%s: no match", c.selector)
			continue
		}
		if c.wantID != "" && res.Elements[0].ID != c.wantID {
			t.Errorf("%s: matched #%s, want #%s", c.selector, res.Elements[0].ID, c.wantID)
		}
	}
	// nth and visible filters narrow the list.
	res, err := pg.Query(ctx, ElementQuery{Selector: "#list li >> visible=true", Limit: 10})
	if err != nil || res.Count != 2 {
		t.Fatalf("visible filter: %+v %v", res, err)
	}
	res, err = pg.Query(ctx, ElementQuery{Selector: "#list li >> nth=-1", Limit: 10})
	if err != nil || res.Count != 1 || !strings.Contains(res.Elements[0].Text, "three") {
		t.Fatalf("nth=-1: %+v %v", res, err)
	}
	// Engine errors are reported, not swallowed.
	if _, err := pg.Query(ctx, ElementQuery{Selector: "bogus=thing"}); err == nil {
		t.Fatal("expected an error for an unknown engine body treated as css")
	}
	// Clicking through text= and role= selectors dispatches real mouse events.
	if _, err := pg.Click(ctx, ClickOptions{Selector: "role=button[name=Save changes]"}); err != nil {
		t.Fatalf("click: %v", err)
	}
	if txt, _ := pg.Text(ctx, ElementRef{Selector: "#clicked"}, false); txt != "saved" {
		t.Fatalf("click did not register: %q", txt)
	}
	// Waiting for a late element polls inside the page.
	wr, err := pg.WaitFor(ctx, WaitOptions{Selector: "text=late arrival", State: "visible", Timeout: 5000})
	if err != nil {
		t.Fatalf("wait late: %v", err)
	}
	if wr.Condition != "selector" {
		t.Fatalf("condition %q", wr.Condition)
	}
	// Disabled state and timeouts.
	if _, err := pg.WaitFor(ctx, WaitOptions{Selector: "#cancel", State: "disabled", Timeout: 2000}); err != nil {
		t.Fatalf("disabled: %v", err)
	}
	_, err = pg.WaitFor(ctx, WaitOptions{Selector: "#cancel", State: "enabled", Timeout: 400})
	if err == nil || AsError(err).Code != CodeTimeout {
		t.Fatalf("expected timeout, got %v", err)
	}
	// Unknown states are invalid arguments.
	if _, err := pg.WaitFor(ctx, WaitOptions{Selector: "#cancel", State: "glowing", Timeout: 400}); err == nil || AsError(err).Code != CodeInvalidArgument {
		t.Fatalf("expected invalid argument, got %v", err)
	}
	// Function waits with a bare expression and a function.
	if res, err := pg.WaitFor(ctx, WaitOptions{Function: "document.querySelectorAll('li').length === 3", Timeout: 2000}); err != nil || string(res.Value) != "true" {
		t.Fatalf("function wait: %v %s", err, res.Value)
	}
	if res, err := pg.WaitFor(ctx, WaitOptions{Function: "() => document.title", Timeout: 2000}); err != nil || string(res.Value) != `"Selectors"` {
		t.Fatalf("function wait value: %v %s", err, res.Value)
	}
}

func TestIntegrationFrameScoping(t *testing.T) {
	eng := testEngine(t)
	srv := selectorServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	// Wait until the nested frames have loaded.
	if _, err := pg.WaitFor(ctx, WaitOptions{Selector: "#deep", FrameRef: FrameRef{FrameSelector: "#outer >> #inner"}, State: "visible", Timeout: 10000}); err != nil {
		t.Fatalf("wait in nested frame: %v", err)
	}
	outer := FrameRef{FrameSelector: "iframe#outer"}
	nested := FrameRef{FrameSelector: "#outer >> #inner"}

	txt, err := pg.Text(ctx, ElementRef{Selector: "#outer-text", FrameRef: outer}, false)
	if err != nil || txt != "outer frame" {
		t.Fatalf("outer text: %q %v", txt, err)
	}
	txt, err = pg.Text(ctx, ElementRef{Selector: "#deep-text", FrameRef: nested}, false)
	if err != nil || txt != "inner frame text" {
		t.Fatalf("nested text: %q %v", txt, err)
	}
	// Whole frame document.
	html, err := pg.Content(ctx, ElementRef{FrameRef: nested})
	if err != nil || !strings.Contains(html, `id="deep"`) {
		t.Fatalf("frame content: %v %.80s", err, html)
	}
	// Frame ids from the frame tree work too.
	frames, err := pg.FrameTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var innerID string
	var walk func(f *FrameInfo)
	walk = func(f *FrameInfo) {
		if strings.HasSuffix(f.URL, "/inner") {
			innerID = f.ID
		}
		for i := range f.Children {
			walk(&f.Children[i])
		}
	}
	walk(frames)
	if innerID == "" {
		t.Fatalf("inner frame not in tree: %+v", frames)
	}
	txt, err = pg.Text(ctx, ElementRef{Selector: "#deep-text", FrameRef: FrameRef{FrameID: innerID}}, false)
	if err != nil || txt != "inner frame text" {
		t.Fatalf("text by frame id: %q %v", txt, err)
	}
	// Rects are translated to main-frame coordinates: outer iframe at
	// (40,300) + 4px border + 6px padding, button at (20,40) inside.
	rect, _, err := pg.ElementRect(ctx, ElementRef{Selector: "#fbtn", FrameRef: outer}, false)
	if err != nil {
		t.Fatal(err)
	}
	if rect.X < 69 || rect.X > 71 || rect.Y < 349 || rect.Y > 351 {
		t.Fatalf("frame rect not translated: %+v", rect)
	}
	// Clicking inside frames dispatches at the translated point.
	if _, err := pg.Click(ctx, ClickOptions{Selector: "#fbtn", FrameRef: outer}); err != nil {
		t.Fatalf("click in frame: %v", err)
	}
	if _, err := pg.WaitFor(ctx, WaitOptions{Function: "document.getElementById('clicked').textContent === 'frame:outer-click'", Timeout: 3000}); err != nil {
		t.Fatalf("outer click did not land: %v", err)
	}
	if _, err := pg.Click(ctx, ClickOptions{Selector: "text=Deep", FrameRef: nested}); err != nil {
		t.Fatalf("click in nested frame: %v", err)
	}
	if _, err := pg.WaitFor(ctx, WaitOptions{Function: "document.getElementById('clicked').textContent === 'frame:inner-click'", Timeout: 3000}); err != nil {
		t.Fatalf("nested click did not land: %v", err)
	}
	// Typing and filling inside a frame.
	if _, err := pg.Type(ctx, TypeOptions{Selector: "#fin", FrameRef: outer, Text: "hi"}); err != nil {
		t.Fatalf("type in frame: %v", err)
	}
	if _, err := pg.Fill(ctx, FillOptions{Selector: "#fin", FrameRef: outer, Value: "framed"}); err != nil {
		t.Fatalf("fill in frame: %v", err)
	}
	ev, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "document.getElementById('fin')"})
	if err != nil {
		t.Fatal(err)
	}
	if string(ev.Result) != "null" {
		t.Fatalf("main frame should not see the frame input: %s", ev.Result)
	}
	val, err := pg.Query(ctx, ElementQuery{Selector: "#fin", FrameRef: outer})
	if err != nil || val.Count != 1 || val.Elements[0].Value != "framed" {
		t.Fatalf("frame input value: %+v %v", val, err)
	}
	txt, err = pg.Text(ctx, ElementRef{FrameRef: outer}, false)
	if err != nil || !strings.Contains(txt, "outer frame") {
		t.Fatalf("frame text: %q %v", txt, err)
	}
	v, err := pg.Query(ctx, ElementQuery{Selector: "#fin", FrameRef: outer, Attributes: []string{"value"}})
	if err != nil || v.Count != 1 {
		t.Fatalf("query in frame: %+v %v", v, err)
	}
	// Errors for missing frames and elements.
	if _, err := pg.Text(ctx, ElementRef{Selector: "#x", FrameRef: FrameRef{FrameSelector: "iframe#nope"}}, false); err == nil || AsError(err).Code != CodeElementNotFound {
		t.Fatalf("missing frame selector: %v", err)
	}
	if _, err := pg.Text(ctx, ElementRef{Selector: "#x", FrameRef: FrameRef{FrameSelector: "#outer-text"}}, false); err == nil {
		t.Fatal("non-iframe frame selector should fail")
	}
	if _, err := pg.Text(ctx, ElementRef{Selector: "#x", FrameRef: FrameRef{FrameID: "DEADBEEF"}}, false); err == nil {
		t.Fatal("unknown frame id should fail")
	}
	if _, err := pg.Text(ctx, ElementRef{Selector: "#x", FrameRef: FrameRef{FrameID: "a", FrameSelector: "b"}}, false); err == nil || AsError(err).Code != CodeInvalidArgument {
		t.Fatalf("both frame fields: %v", err)
	}
}

func TestIntegrationPopups(t *testing.T) {
	eng := testEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body>
<a id="blank" href="/child" target="_blank">open in new tab</a>
<button id="open" onclick="window.__w = window.open('/child?via=open', 'child')">window.open</button>
</body></html>`)
	})
	mux.HandleFunc("/child", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><head><title>Child %s</title></head><body><h1 id="h">child %s</h1></body></html>`, r.URL.Query().Get("via"), r.URL.Query().Get("via"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	sess, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	before := pg.PopupCount()
	if _, err := pg.Click(ctx, ClickOptions{Selector: "#open"}); err != nil {
		t.Fatalf("click: %v", err)
	}
	popup, err := pg.WaitForPopup(ctx, before, 15*time.Second)
	if err != nil {
		t.Fatalf("wait for popup: %v", err)
	}
	if popup.Summary().OpenerID != pg.ID {
		t.Fatalf("opener not recorded: %+v", popup.Summary())
	}
	if _, err := popup.WaitFor(ctx, WaitOptions{Selector: "#h", State: "visible", Timeout: 10000}); err != nil {
		t.Fatalf("popup content: %v", err)
	}
	txt, err := popup.Text(ctx, ElementRef{Selector: "#h"}, false)
	if err != nil || txt != "child open" {
		t.Fatalf("popup text %q %v", txt, err)
	}
	// The popup is a normal page of the session.
	if _, err := sess.Page(popup.ID); err != nil {
		t.Fatalf("popup not registered in session: %v", err)
	}
	if n := len(pg.Popups()); n != 1 {
		t.Fatalf("popups: %d", n)
	}
	// target=_blank links are adopted too.
	before = pg.PopupCount()
	if _, err := pg.Click(ctx, ClickOptions{Selector: "#blank"}); err != nil {
		t.Fatalf("click blank: %v", err)
	}
	second, err := pg.WaitForPopup(ctx, before, 15*time.Second)
	if err != nil {
		t.Fatalf("wait for second popup: %v", err)
	}
	if second.ID == popup.ID {
		t.Fatal("expected a new popup")
	}
	if _, err := second.WaitFor(ctx, WaitOptions{URL: "*/child", Timeout: 10000}); err != nil {
		t.Fatalf("second popup url: %v %s", err, second.CurrentURL())
	}
	if pg.PopupCount() != 2 || len(pg.Popups()) != 2 {
		t.Fatalf("popup bookkeeping: %d %d", pg.PopupCount(), len(pg.Popups()))
	}
	// Closing a popup drops it from the open list but keeps the cursor.
	if err := sess.ClosePage(second.ID); err != nil {
		t.Fatal(err)
	}
	if len(pg.Popups()) != 1 || pg.PopupCount() != 2 {
		t.Fatalf("after close: %d %d", len(pg.Popups()), pg.PopupCount())
	}
	// Waiting for a popup that never comes times out.
	if _, err := pg.WaitForPopup(ctx, pg.PopupCount(), 300*time.Millisecond); err == nil || AsError(err).Code != CodeTimeout {
		t.Fatalf("expected timeout, got %v", err)
	}
}

func TestIntegrationStorageState(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	sess, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.StorageSet(ctx, "local", map[string]string{"token": "abc", "theme": "dark"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.StorageSet(ctx, "session", map[string]string{"tab": "1"}); err != nil {
		t.Fatal(err)
	}
	if err := pg.SetCookies(ctx, []Cookie{{Name: "sid", Value: "42", URL: srv.URL, HTTPOnly: true}}); err != nil {
		t.Fatal(err)
	}
	state, err := sess.StorageState(ctx, StorageStateOptions{IncludeSessionStorage: true})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	origin := webOriginOf(srv.URL)
	var found *StorageStateOrigin
	for i := range state.Origins {
		if state.Origins[i].Origin == origin {
			found = &state.Origins[i]
		}
	}
	if found == nil || len(found.LocalStorage) != 2 || found.LocalStorage[0].Name != "theme" || found.LocalStorage[1].Value != "abc" {
		t.Fatalf("origins: %+v", state.Origins)
	}
	if len(found.SessionStorage) != 1 || found.SessionStorage[0].Name != "tab" {
		t.Fatalf("session storage: %+v", found.SessionStorage)
	}
	var sid *StorageStateCookie
	for i := range state.Cookies {
		if state.Cookies[i].Name == "sid" {
			sid = &state.Cookies[i]
		}
	}
	if sid == nil || sid.Value != "42" || !sid.HTTPOnly || sid.Expires != -1 || sid.Domain == "" {
		t.Fatalf("cookies: %+v", state.Cookies)
	}

	// Import into a fresh session: storage is present before any navigation.
	sess2, err := eng.Sessions.Create(ctx, SessionOptions{Name: "import"}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Sessions.Close(sess2.ID, "done") }()
	state.Origins[0].LocalStorage = append(state.Origins[0].LocalStorage, StorageItem{Name: "imported", Value: "yes"})
	nCookies, nItems, err := sess2.SetStorageState(ctx, *state, false)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if nCookies < 1 || nItems < 3 {
		t.Fatalf("import counts: %d %d", nCookies, nItems)
	}
	pg2, err := sess2.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg2.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	items, err := pg2.StorageList(ctx, "local")
	if err != nil || items["token"] != "abc" || items["imported"] != "yes" {
		t.Fatalf("imported localStorage: %v %v", items, err)
	}
	cookies, err := pg2.Cookies(ctx, []string{srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	var sawSid bool
	for _, c := range cookies {
		if c.Name == "sid" && c.Value == "42" && c.HTTPOnly {
			sawSid = true
		}
	}
	if !sawSid {
		t.Fatalf("imported cookies: %+v", cookies)
	}
	// Replace mode drops items that are not in the import.
	_, _, err = sess2.SetStorageState(ctx, StorageState{Origins: []StorageStateOrigin{{Origin: origin, LocalStorage: []StorageItem{{Name: "only", Value: "1"}}}}}, true)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	items, _ = pg2.StorageList(ctx, "local")
	if len(items) != 1 || items["only"] != "1" {
		t.Fatalf("after replace: %v", items)
	}
	if cookies, _ := pg2.Cookies(ctx, nil); len(cookies) != 0 {
		t.Fatalf("cookies should be cleared by replace: %+v", cookies)
	}
	// Bad input.
	if _, _, err := sess2.SetStorageState(ctx, StorageState{Origins: []StorageStateOrigin{{Origin: "file:///tmp"}}}, false); err == nil || AsError(err).Code != CodeInvalidArgument {
		t.Fatalf("expected invalid origin, got %v", err)
	}
}

// authProxy is a forward HTTP proxy that demands Proxy-Authorization.
func authProxy(t *testing.T, user, pass string, hits *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := parseProxyAuth(r.Header.Get("Proxy-Authorization"))
		if !ok || u != user || p != pass {
			w.Header().Set("Proxy-Authenticate", `Basic realm="proxy"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		atomic.AddInt32(hits, 1)
		if r.Method == http.MethodConnect {
			http.Error(w, "no tunnels in this test", http.StatusMethodNotAllowed)
			return
		}
		// Plain HTTP forwarding.
		req, err := http.NewRequest(r.Method, r.URL.String(), r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header = r.Header.Clone()
		req.Header.Del("Proxy-Authorization")
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vs := range resp.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.Header().Set("X-Proxied", "1")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
}

func parseProxyAuth(h string) (string, string, bool) {
	if !strings.HasPrefix(h, "Basic ") {
		return "", "", false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(h, "Basic "))
	if err != nil {
		return "", "", false
	}
	u, p, ok := strings.Cut(string(raw), ":")
	return u, p, ok
}

func TestIntegrationProxyAuthentication(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	var hits int32
	proxy := authProxy(t, "alice", "s3cret", &hits)
	defer proxy.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// Credentials embedded in the proxy URL.
	u, _ := url.Parse(proxy.URL)
	sess, err := eng.Sessions.Create(ctx, SessionOptions{Name: "proxied", Proxy: "http://alice:s3cret@" + u.Host, ProxyBypass: "<-loopback>"}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Sessions.Close(sess.ID, "done") }()
	if sess.Info().Proxy != "http://alice:s3cret@"+u.Host {
		t.Logf("info proxy: %s", sess.Info().Proxy)
	}
	pg, err := sess.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// httptest serves on 127.0.0.1; Chromium bypasses loopback proxies by
	// default, hence the <-loopback> bypass rule above.
	target := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	nav, err := pg.Navigate(ctx, NavigateOptions{URL: target + "/", WaitUntil: "load", Timeout: 20000})
	if err != nil {
		t.Fatalf("navigate through proxy: %v", err)
	}
	if nav.Status != 200 {
		t.Fatalf("status %d", nav.Status)
	}
	if atomic.LoadInt32(&hits) == 0 {
		t.Fatal("request did not go through the proxy")
	}
	if nav.Headers["X-Proxied"] != "1" && nav.Headers["x-proxied"] != "1" {
		t.Fatalf("proxy header missing: %v", nav.Headers)
	}

	// Wrong credentials fail the challenge.
	var misses int32
	bad := authProxy(t, "bob", "other", &misses)
	defer bad.Close()
	bu, _ := url.Parse(bad.URL)
	sess2, err := eng.Sessions.Create(ctx, SessionOptions{Name: "wrong", Proxy: "http://" + bu.Host, ProxyBypass: "<-loopback>", ProxyCredentials: &Credentials{Username: "alice", Password: "nope"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Sessions.Close(sess2.ID, "done") }()
	pg2, err := sess2.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	nav2, err := pg2.Navigate(ctx, NavigateOptions{URL: target + "/", WaitUntil: "load", Timeout: 20000})
	if err == nil && nav2.Status == 200 {
		t.Fatalf("expected the proxy to reject bad credentials, got %+v", nav2)
	}
	if atomic.LoadInt32(&misses) != 0 {
		t.Fatal("bad credentials were accepted")
	}
}

func TestIntegrationScreenshotExtras(t *testing.T) {
	eng := testEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><style>
body { margin: 0; background: white; }
@media (prefers-color-scheme: dark) { body { background: rgb(10, 10, 10); } }
@media print { body { background: rgb(0, 128, 0); } }
#box { position: absolute; left: 100px; top: 100px; width: 100px; height: 100px; background: rgb(255, 0, 0); }
#secret { position: absolute; left: 300px; top: 100px; width: 50px; height: 50px; background: rgb(0, 0, 255); }
</style></head><body><div id="box"></div><div id="secret"></div><input id="in" autofocus></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	// Padding grows the element clip.
	shot, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "png", Selector: "#box"})
	if err != nil {
		t.Fatal(err)
	}
	if shot.Width != 100 || shot.Height != 100 {
		t.Fatalf("element shot %dx%d", shot.Width, shot.Height)
	}
	padded, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "png", Selector: "#box", Padding: 20})
	if err != nil {
		t.Fatal(err)
	}
	if padded.Width != 140 || padded.Height != 140 {
		t.Fatalf("padded shot %dx%d", padded.Width, padded.Height)
	}
	// Masks cover elements and are removed afterwards.
	masked, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "png", MaskSelectors: []string{"#secret"}, MaskColor: "rgb(1, 2, 3)", HideCaret: true})
	if err != nil {
		t.Fatal(err)
	}
	if masked.Size == 0 {
		t.Fatal("empty masked capture")
	}
	ev, _ := pg.Evaluate(ctx, EvaluateOptions{Expression: "document.querySelectorAll('[data-surfmonkey-mask]').length"})
	if string(ev.Result) != "0" {
		t.Fatalf("mask overlays left behind: %s", ev.Result)
	}
	// Per-capture media and colour scheme are restored afterwards.
	bg := func() string {
		ev, err := pg.Evaluate(ctx, EvaluateOptions{Expression: "getComputedStyle(document.body).backgroundColor"})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Trim(string(ev.Result), `"`)
	}
	if _, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "png", ColorScheme: "dark"}); err != nil {
		t.Fatal(err)
	}
	if bg() != "rgb(255, 255, 255)" {
		t.Fatalf("colour scheme not restored: %s", bg())
	}
	if _, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "png", Media: "print"}); err != nil {
		t.Fatal(err)
	}
	if bg() != "rgb(255, 255, 255)" {
		t.Fatalf("media not restored: %s", bg())
	}
	// And they do apply during the capture: emulate dark persistently and compare.
	if err := pg.ApplyEmulation(ctx, EmulationOptions{ColorScheme: "dark"}); err != nil {
		t.Fatal(err)
	}
	if bg() != "rgb(10, 10, 10)" {
		t.Fatalf("dark scheme: %s", bg())
	}
	if _, err := pg.Screenshot(ctx, ScreenshotOptions{Format: "png", ColorScheme: "light"}); err != nil {
		t.Fatal(err)
	}
	if bg() != "rgb(10, 10, 10)" {
		t.Fatalf("persistent scheme lost after capture: %s", bg())
	}
	// New media features are accepted.
	if err := pg.ApplyEmulation(ctx, EmulationOptions{ReducedTransparency: "reduce"}); err != nil {
		t.Fatalf("new media features: %v", err)
	}
	ev, _ = pg.Evaluate(ctx, EvaluateOptions{Expression: "matchMedia('(prefers-reduced-transparency: reduce)').matches"})
	if string(ev.Result) != "true" {
		t.Fatalf("media features not applied: %s", ev.Result)
	}
}

func TestIntegrationServiceWorkersAndCaches(t *testing.T) {
	eng := testEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><p id="s">init</p><script>
window.__reg = navigator.serviceWorker.register('/sw.js').then(r => { document.getElementById('s').textContent = 'registered'; return r; }).catch(e => { document.getElementById('s').textContent = 'blocked:' + e.name; });
caches.open('assets-v1').then(c => c.put('/cached.txt', new Response('hello', {headers: {'Content-Type': 'text/plain'}}))).then(() => { window.__cached = true; });
</script></body></html>`)
	})
	mux.HandleFunc("/sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		fmt.Fprint(w, `self.addEventListener('install', () => self.skipWaiting()); self.addEventListener('activate', (e) => e.waitUntil(clients.claim()));`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.WaitFor(ctx, WaitOptions{Function: "document.getElementById('s').textContent === 'registered' && window.__cached === true", Timeout: 15000}); err != nil {
		t.Fatalf("registration: %v", err)
	}
	raw, err := pg.ServiceWorkers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sw struct {
		Supported     bool `json:"supported"`
		Registrations []struct {
			Scope string `json:"scope"`
		} `json:"registrations"`
	}
	if err := json.Unmarshal(raw, &sw); err != nil || !sw.Supported || len(sw.Registrations) != 1 || !strings.HasSuffix(sw.Registrations[0].Scope, "/") {
		t.Fatalf("service workers: %s %v", raw, err)
	}
	// Cache API inspection.
	caches, err := pg.CacheStorageList(ctx, "")
	if err != nil || len(caches) != 1 || caches[0].Name != "assets-v1" {
		t.Fatalf("caches: %+v %v", caches, err)
	}
	entries, total, err := pg.CacheStorageEntries(ctx, "", "assets-v1", 0, "")
	if err != nil || total != 1 || len(entries) != 1 || !strings.HasSuffix(entries[0].RequestURL, "/cached.txt") || entries[0].Status != 200 {
		t.Fatalf("entries: %+v %d %v", entries, total, err)
	}
	if _, _, err := pg.CacheStorageEntries(ctx, "", "nope", 0, ""); err == nil || AsError(err).Code != CodeNotFound {
		t.Fatalf("missing cache: %v", err)
	}
	n, err := pg.CacheStorageDelete(ctx, "", "assets-v1")
	if err != nil || n != 1 {
		t.Fatalf("delete cache: %d %v", n, err)
	}
	if caches, _ := pg.CacheStorageList(ctx, ""); len(caches) != 0 {
		t.Fatalf("cache still listed: %+v", caches)
	}
	// Unregister, then block re-registration.
	raw, err = pg.UnregisterServiceWorkers(ctx, "")
	if err != nil || !strings.Contains(string(raw), `"unregistered":1`) {
		t.Fatalf("unregister: %s %v", raw, err)
	}
	if err := pg.ApplyEmulation(ctx, EmulationOptions{ServiceWorkers: "block"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.WaitFor(ctx, WaitOptions{Function: "document.getElementById('s').textContent.startsWith('blocked:')", Timeout: 15000}); err != nil {
		txt, _ := pg.Text(ctx, ElementRef{Selector: "#s"}, false)
		t.Fatalf("registration not blocked: %v (%q)", err, txt)
	}
	// Allow again restores registration.
	if err := pg.ApplyEmulation(ctx, EmulationOptions{ServiceWorkers: "allow"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.WaitFor(ctx, WaitOptions{Function: "document.getElementById('s').textContent === 'registered'", Timeout: 15000}); err != nil {
		t.Fatalf("registration not restored: %v", err)
	}
	// HTTP cache toggle.
	if err := pg.SetCacheEnabled(ctx, false); err != nil || !pg.Emulation().DisableCache {
		t.Fatalf("disable cache: %v", err)
	}
	if err := pg.SetCacheEnabled(ctx, true); err != nil || pg.Emulation().DisableCache {
		t.Fatalf("enable cache: %v", err)
	}
	if err := pg.ApplyEmulation(ctx, EmulationOptions{BypassServiceWorker: ptr(true)}); err != nil {
		t.Fatalf("bypass: %v", err)
	}
}

// A busy page does not answer the commands of a start in time. The next stop must not then ask the browser for a
// collection that it never began.
func TestIntegrationCoverageStartThatRunsOutOfTime(t *testing.T) {
	eng := testEngine(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	busy := `setTimeout(() => { const end = Date.now() + 3000; while (Date.now() < end) {} }, 0)`
	if _, err := pg.Evaluate(ctx, EvaluateOptions{Expression: busy}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	short, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if err := pg.StartCoverage(short, CoverageOptions{}); err == nil {
		t.Fatal("the start answered while the page was busy")
	}
	if _, err := pg.StopCoverage(ctx); err == nil || AsError(err).Code != CodeConflict {
		t.Fatalf("stop after a start that failed: %v", err)
	}
	// The page can still be measured afterwards.
	if err := pg.StartCoverage(ctx, CoverageOptions{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := pg.StopCoverage(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

func TestIntegrationCoverageAndHeap(t *testing.T) {
	eng := testEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><link rel="stylesheet" href="/style.css"><style>.used { color: red } .unused-inline { color: blue }</style></head>
<body><p class="used" id="p">x</p><button id="b">go</button><script src="/app.js"></script></body></html>`)
	})
	mux.HandleFunc("/style.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		fmt.Fprint(w, `body { margin: 0 } .never { display: none } #p { font-weight: bold }`)
	})
	mux.HandleFunc("/app.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		fmt.Fprint(w, `function used() { return 1; }
function unused() { return 2; }
document.getElementById('b').addEventListener('click', () => { window.__clicked = used(); });
used();`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := pg.StartCoverage(ctx, CoverageOptions{IncludeSource: true}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := pg.StartCoverage(ctx, CoverageOptions{}); err == nil || AsError(err).Code != CodeConflict {
		t.Fatalf("double start: %v", err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Click(ctx, ClickOptions{Selector: "#b"}); err != nil {
		t.Fatal(err)
	}
	report, err := pg.StopCoverage(ctx)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	var js, cssFile, cssInline *CoverageEntry
	for i := range report.Entries {
		e := &report.Entries[i]
		switch {
		case e.Type == "js" && strings.HasSuffix(e.URL, "/app.js"):
			js = e
		case e.Type == "css" && strings.HasSuffix(e.URL, "/style.css"):
			cssFile = e
		case e.Type == "css" && e.URL == "" || (e.Type == "css" && strings.HasSuffix(e.URL, "/")):
			cssInline = e
		}
	}
	if js == nil || cssFile == nil {
		t.Fatalf("entries missing: %+v", report.Entries)
	}
	if js.Length == 0 || js.UsedBytes == 0 || js.UnusedBytes == 0 || !strings.Contains(js.Source, "function unused") {
		t.Fatalf("js coverage: %+v", js)
	}
	// "unused" must fall into an uncovered range.
	idx := strings.Index(js.Source, "function unused")
	inUnused := false
	for _, r := range js.UnusedRanges {
		if idx >= r.Start && idx < r.End {
			inUnused = true
		}
	}
	if !inUnused {
		t.Fatalf("unused function not reported as uncovered: %+v", js.UnusedRanges)
	}
	if cssFile.UsedBytes == 0 || cssFile.UnusedBytes == 0 || !strings.Contains(cssFile.Source, ".never") {
		t.Fatalf("css coverage: %+v", cssFile)
	}
	if cssInline != nil && cssInline.UsedBytes == 0 {
		t.Fatalf("inline css: %+v", cssInline)
	}
	if report.TotalBytes == 0 || report.UsedPercent <= 0 || report.UsedPercent > 100 {
		t.Fatalf("totals: %+v", report)
	}
	if _, err := pg.StopCoverage(ctx); err == nil || AsError(err).Code != CodeConflict {
		t.Fatalf("double stop: %v", err)
	}
	// Heap.
	usage, err := pg.HeapUsage(ctx)
	if err != nil || usage.UsedBytes <= 0 || usage.TotalBytes < usage.UsedBytes {
		t.Fatalf("heap usage: %+v %v", usage, err)
	}
	snap, err := pg.HeapSnapshot(ctx, HeapSnapshotOptions{})
	if err != nil {
		t.Fatalf("heap snapshot: %v", err)
	}
	var parsed struct {
		Snapshot struct {
			NodeCount int `json:"node_count"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(snap, &parsed); err != nil || parsed.Snapshot.NodeCount == 0 {
		t.Fatalf("snapshot json: %v (%d bytes)", err, len(snap))
	}
}

func TestFlattenCoverage(t *testing.T) {
	// Whole script executed once, inner function never: nested range wins.
	covered, unused, used := flattenCoverage([]CoverageRange{{0, 100, 1}, {20, 40, 0}, {60, 70, 3}}, 100)
	if used != 80 {
		t.Fatalf("used %d", used)
	}
	if len(unused) != 1 || unused[0].Start != 20 || unused[0].End != 40 {
		t.Fatalf("unused %+v", unused)
	}
	if len(covered) != 4 || covered[1].Start != 40 || covered[1].End != 60 || covered[2].Count != 3 || covered[3].Start != 70 {
		t.Fatalf("covered %+v", covered)
	}
	covered, unused, used = flattenCoverage(nil, 10)
	if used != 0 || len(covered) != 0 || len(unused) != 1 {
		t.Fatalf("empty: %+v %+v %d", covered, unused, used)
	}
}

// editKeys returns the keys that select the text of a field, copy it and paste. Chromium on macOS leaves Ctrl+A, Ctrl+C and
// Ctrl+V to the menu of the window, so a headless one does nothing with them; the older keys work on every system.
func editKeys() (selectAll []string, copyKey, pasteKey string) {
	if runtime.GOOS == "darwin" {
		return []string{"Home", "Shift+End"}, "Control+Insert", "Shift+Insert"
	}
	return []string{"Control+a"}, "Control+c", "Control+v"
}

func TestIntegrationClipboardAndTypingModes(t *testing.T) {
	eng := testEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><input id="q"><textarea id="t"></textarea><p id="log"></p><script>
const log = [];
for (const ev of ["compositionstart", "compositionupdate", "compositionend", "input"]) document.getElementById("t").addEventListener(ev, (e) => { log.push(ev); document.getElementById("log").textContent = log.join(","); });
</script></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	if err := pg.ClipboardWrite(ctx, "from api", "<b>from api</b>"); err != nil {
		t.Fatalf("write: %v", err)
	}
	content, err := pg.ClipboardRead(ctx)
	if err != nil || content.Text != "from api" || content.HTML == "" {
		t.Fatalf("read: %+v %v", content, err)
	}
	if _, err := pg.Click(ctx, ClickOptions{Selector: "#q"}); err != nil {
		t.Fatal(err)
	}
	selectAll, copyKey, pasteKey := editKeys()
	if _, err := pg.Press(ctx, PressOptions{Key: pasteKey}); err != nil {
		t.Fatal(err)
	}
	val, _ := pg.Query(ctx, ElementQuery{Selector: "#q"})
	if val.Count != 1 || val.Elements[0].Value != "from api" {
		t.Fatalf("paste: %+v", val.Elements)
	}
	// Copy from the page updates the clipboard.
	if _, err := pg.Fill(ctx, FillOptions{Selector: "#q", Value: "copied text"}); err != nil {
		t.Fatal(err)
	}
	for _, key := range selectAll {
		if _, err := pg.Press(ctx, PressOptions{Key: key, Selector: "#q"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pg.Press(ctx, PressOptions{Key: copyKey}); err != nil {
		t.Fatal(err)
	}
	content, err = pg.ClipboardRead(ctx)
	if err != nil || content.Text != "copied text" {
		t.Fatalf("after copy: %+v %v", content, err)
	}
	// Insert and IME typing modes.
	if _, err := pg.Type(ctx, TypeOptions{Selector: "#t", Text: "日本語テキスト", Mode: "insert"}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := pg.Type(ctx, TypeOptions{Selector: "#t", Text: "かな", Mode: "ime", Clear: true}); err != nil {
		t.Fatalf("ime: %v", err)
	}
	val, _ = pg.Query(ctx, ElementQuery{Selector: "#t"})
	if val.Count != 1 || val.Elements[0].Value != "かな" {
		t.Fatalf("ime value: %+v", val.Elements)
	}
	logTxt, _ := pg.Text(ctx, ElementRef{Selector: "#log"}, false)
	if !strings.Contains(logTxt, "compositionstart") || !strings.Contains(logTxt, "compositionend") {
		t.Fatalf("composition events: %q", logTxt)
	}
	if _, err := pg.Type(ctx, TypeOptions{Selector: "#t", Text: "x", Mode: "morse"}); err == nil || AsError(err).Code != CodeInvalidArgument {
		t.Fatalf("bad mode: %v", err)
	}
}

// A popup that closes itself (an OAuth window does, when it is done) is ended by the browser. The page of the session
// is then a closed one, and every operation on it says so: a 409, whichever operation it is.
func TestIntegrationAPopupThatClosesItselfIsClosedForEveryOperation(t *testing.T) {
	eng := testEngine(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><button id="open" onclick="window.open('/child', 'child')">open</button></body></html>`)
	})
	mux.HandleFunc("/child", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Child</title></head><body><h1 id="h">child</h1></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	sess, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	before := pg.PopupCount()
	if _, err := pg.Click(ctx, ClickOptions{Selector: "#open"}); err != nil {
		t.Fatal(err)
	}
	popup, err := pg.WaitForPopup(ctx, before, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := popup.WaitFor(ctx, WaitOptions{Selector: "#h", State: "visible", Timeout: 10000}); err != nil {
		t.Fatal(err)
	}
	_, _ = popup.Evaluate(ctx, EvaluateOptions{Expression: "window.close()"}) // the answer may not arrive: the tab is going

	// Nothing tells the server that the tab is gone but the first command that reaches it.
	gone := func() error {
		_, err := popup.NavigationHistory(ctx)
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	var first error
	for first = gone(); first == nil; first = gone() {
		if time.Now().After(deadline) {
			t.Fatal("the popup did not close")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if e := AsError(first); e.Code != CodeSessionClosed {
		t.Fatalf("the first command to find the tab gone: %v (%s)", first, e.Code)
	}
	if !popup.Dead() {
		t.Fatal("the page is not marked closed")
	}
	if _, err := sess.Page(popup.ID); AsError(err).Code != CodeSessionClosed {
		t.Fatalf("the session hands out a page that is closed: %v", err)
	}
	for name, run := range map[string]func() error{
		"set viewport":    func() error { return popup.SetViewport(ctx, Viewport{Width: 800, Height: 600, DeviceScaleFactor: 1}) },
		"bring to front":  func() error { return popup.BringToFront(ctx) },
		"user agent":      func() error { return popup.SetUserAgent(ctx, "x", "", "") },
		"blocked urls":    func() error { return popup.SetBlockedURLs(ctx, []string{"*x*"}) },
		"screenshot":      func() error { _, err := popup.Screenshot(ctx, ScreenshotOptions{}); return err },
		"pdf":             func() error { _, err := popup.PDF(ctx, PDFOptions{}); return err },
		"reload":          func() error { _, err := popup.Reload(ctx, false, "load", 5*time.Second); return err },
		"content":         func() error { _, err := popup.Content(ctx, ElementRef{}); return err },
		"navigate":        func() error { _, err := popup.Navigate(ctx, NavigateOptions{URL: srv.URL + "/child"}); return err },
		"history":         func() error { _, err := popup.NavigationHistory(ctx); return err },
		"apply emulation": func() error { return popup.ApplyEmulation(ctx, EmulationOptions{ColorScheme: "dark"}) },
	} {
		if e := AsError(run()); e == nil || e.Code != CodeSessionClosed {
			t.Errorf("%s on a page that closed: %v", name, e)
		}
	}
	// The opener is not affected.
	if _, err := pg.NavigationHistory(ctx); err != nil {
		t.Errorf("the opener of the popup: %v", err)
	}
}
