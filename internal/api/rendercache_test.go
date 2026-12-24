package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

const (
	cacheUserKey  = "reload-user-key-12345"
	cacheOtherKey = "another-user-key-1234567"
	pageURL       = "http://127.0.0.1:1/page"
)

// cacheFixture is a server whose cacheable operations are routes of the test. They do what a handler does (read the
// request the way the handlers do, record how the page loaded, answer) without a browser, and count how often they
// run, so that a test can tell an answer that was rendered from one that was kept.
type cacheFixture struct {
	t    *testing.T
	srv  *Server
	h    http.Handler
	runs atomic.Int32
	base int32 // the renders before the scenario that is running began

	mu      sync.Mutex
	status  int                 // status the page answered with
	errText string              // what the browser reported when the page did not load
	failed  func(n int32) error // an error for the n-th run, or nil
	gate    chan struct{}       // a render waits for it to be closed
	entered chan struct{}       // a render says it started
}

func newCacheFixture(t *testing.T, mutate func(*config.Config)) *cacheFixture {
	t.Helper()
	cfg := reloadBase(t.TempDir())
	if err := os.MkdirAll(cfg.Security.Scripts.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Security.URLPolicy.AllowLocalhost = true
	cfg.Security.APIKeys = []string{cacheUserKey, cacheOtherKey}
	cfg.Cache.Enabled = true
	if mutate != nil {
		mutate(cfg)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	policy := urlpolicy.New(cfg.Security.URLPolicy)
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: quiet, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Config: cfg, Engine: eng, Logger: quiet, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	shutDownAtEnd(t, srv)
	f := &cacheFixture{t: t, status: 200}
	f.attach(srv)
	return f
}

// attach adds the routes of the test to a server and takes it as the server of the fixture.
func (f *cacheFixture) attach(srv *Server) {
	f.srv, f.h = srv, srv.Handler()
	f.t.Cleanup(func() { _ = srv.rcache.Close() })
	op := func(id, name string) openapi.Op {
		return openapi.Op{ID: id, Cacheable: name, Heavy: true, Summary: id, Tags: []string{"Extract"}}
	}
	srv.router.Handle("POST", "/api/v1/test/json", f.page, op("testJSON", "text"))
	srv.router.Handle("GET", "/api/v1/test/json", f.page, op("testJSONGet", "text"))
	srv.router.Handle("POST", "/api/v1/test/image", f.image, op("testImage", "screenshot"))
	srv.router.Handle("POST", "/api/v1/test/pdf", f.page, op("testPDF", "pdf"))
	srv.router.Handle("POST", "/api/v1/test/nonav", f.noNav, op("testNoNav", "text"))
	srv.router.Handle("POST", "/api/v1/test/partial", f.partial, op("testPartial", "text"))
}

// render is the part of a handler that the cache has to be placed around: the page is opened.
func (f *cacheFixture) render(c *Ctx) (int32, *browser.NavigateResult, *RenderRequest, error) {
	var req RenderRequest
	if err := c.BindAny(&req, false); err != nil {
		return 0, nil, nil, err
	}
	n := f.runs.Add(1)
	c.target(req.URL)
	f.mu.Lock()
	gate, entered, status, errText, failed := f.gate, f.entered, f.status, f.errText, f.failed
	f.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	if failed != nil {
		if err := failed(n); err != nil {
			return n, nil, nil, err
		}
	}
	nav := &browser.NavigateResult{URL: req.URL, Status: status, ErrorText: errText}
	c.nav = nav
	return n, nav, &req, nil
}

// page answers with the number of the render, and with as much filler as the HTML of the request is long.
func (f *cacheFixture) page(c *Ctx) error {
	n, _, req, err := f.render(c)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"render": n, "filler": strings.Repeat("x", len(req.HTML))})
}

// partial answers with a status that is a success but not a complete answer.
func (f *cacheFixture) partial(c *Ctx) error {
	n, _, _, err := f.render(c)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", "application/json")
	c.W.WriteHeader(http.StatusPartialContent)
	_, err = io.WriteString(c.W, `{"render":`+strconv.Itoa(int(n))+`}`)
	return err
}

// noNav is an operation that answers without having opened a page as far as the server can tell.
func (f *cacheFixture) noNav(c *Ctx) error {
	var req RenderRequest
	if err := c.BindAny(&req, false); err != nil {
		return err
	}
	return c.OK(map[string]any{"render": f.runs.Add(1)})
}

func (f *cacheFixture) image(c *Ctx) error {
	n, nav, _, err := f.render(c)
	if err != nil {
		return err
	}
	return c.Capture(&browser.Capture{Data: []byte("PNG-" + strconv.Itoa(int(n))), ContentType: "image/png", Extension: "png", Width: 800, Height: 600, URL: pageURL + "/final"}, "", nav, "shot")
}

func (f *cacheFixture) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// ask sends a request as the caller with the given key.
func (f *cacheFixture) ask(key, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	h := map[string]string{"X-API-Key": key}
	for i := 0; i+1 < len(headers); i += 2 {
		h[headers[i]] = headers[i+1]
	}
	return do(f.t, f.h, method, path, body, h)
}

// text asks for the page the way the first caller does.
func (f *cacheFixture) text(body string, headers ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.ask(cacheUserKey, "POST", "/api/v1/test/json", body, headers...)
}

// recv takes a value from a channel, and fails the test when it takes too long instead of leaving it to hang.
func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// until waits for a condition, and fails the test when it does not come.
func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// testClock is a time the tests move by hand.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock() *testClock { return &testClock{t: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)} }
func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func pageBody(extra string) string {
	if extra != "" {
		extra = "," + extra
	}
	return `{"url":"` + pageURL + `"` + extra + `}`
}

func result(rec *httptest.ResponseRecorder) string { return rec.Header().Get(cacheHeader) }

// begin starts a scenario: the renders it checks are counted from here, so that scenarios can share one server.
func (f *cacheFixture) begin() { f.base = f.runs.Load() }

// want checks the status, what the response says about the cache and how many pages were rendered since begin.
func (f *cacheFixture) want(rec *httptest.ResponseRecorder, status int, cache string, runs int32) {
	f.t.Helper()
	if got := f.runs.Load() - f.base; rec.Code != status || result(rec) != cache || got != runs {
		f.t.Fatalf("status %d, cache %q, %d renders; want %d, %q, %d\n%s", rec.Code, result(rec), got, status, cache, runs, rec.Body.String())
	}
}

// bodyAt is the body of a request for the page at site.
func bodyAt(site, extra string) string {
	if extra != "" {
		extra = "," + extra
	}
	return `{"url":"` + site + `"` + extra + `}`
}

func TestAnAnswerIsKeptAndGivenOutAgainWithoutRendering(t *testing.T) {
	f := newCacheFixture(t, nil)
	clock := newTestClock()
	f.srv.rcache.store.SetClock(clock.now)

	first := f.text(pageBody(""))
	f.want(first, 200, cacheMiss, 1)
	if first.Header().Get("Age") != "" {
		t.Error("an answer that was just rendered has no age")
	}
	clock.advance(90 * time.Second)
	second := f.text(pageBody(""))
	f.want(second, 200, cacheHit, 1)
	if second.Body.String() != first.Body.String() || !strings.Contains(second.Body.String(), `"render":1`) {
		t.Fatalf("a hit is the answer that was stored: %q then %q", first.Body.String(), second.Body.String())
	}
	if second.Header().Get("Age") != "90" {
		t.Errorf("Age = %q, want 90", second.Header().Get("Age"))
	}
	for _, h := range []string{"X-Surfmonkey-Duration", "Server-Timing", "X-Request-ID"} {
		if second.Header().Get(h) == "" {
			t.Errorf("a hit lacks %s, which describes the request it answers", h)
		}
	}
	if second.Header().Get("Content-Type") != first.Header().Get("Content-Type") {
		t.Errorf("content types differ: %q %q", first.Header().Get("Content-Type"), second.Header().Get("Content-Type"))
	}
	if n, _ := strconv.Atoi(second.Header().Get("Content-Length")); n != second.Body.Len() {
		t.Errorf("Content-Length %q for a body of %d", second.Header().Get("Content-Length"), second.Body.Len())
	}
	// Once the TTL has passed the page is opened again.
	clock.advance(5 * time.Minute)
	f.want(f.text(pageBody("")), 200, cacheMiss, 2)
}

func TestTheCacheIsOffUntilItIsAskedFor(t *testing.T) {
	f := newCacheFixture(t, func(c *config.Config) { c.Cache.Enabled = false })
	for i := int32(1); i <= 2; i++ {
		f.want(f.text(pageBody("")), 200, "", i)
	}
	if st := f.srv.cacheStatus(); st.Enabled || st.Entries != 0 || st.Hits+st.Misses+st.Bypasses != 0 {
		t.Fatalf("%+v", st)
	}
}

func TestOnlyTheOperationsThatAreListedAreKept(t *testing.T) {
	f := newCacheFixture(t, func(c *config.Config) { c.Cache.Operations = []string{"pdf"} })
	f.want(f.text(pageBody("")), 200, "", 1)
	f.want(f.text(pageBody("")), 200, "", 2)
	f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/pdf", pageBody("")), 200, cacheMiss, 3)
	f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/pdf", pageBody("")), 200, cacheHit, 3)
}

// Two requests are the same when nothing that can change the answer differs. Reordering the keys of the body, or
// writing it with other spaces, changes nothing; anything else does.
func TestWhatMakesTwoRequestsTheSame(t *testing.T) {
	f := newCacheFixture(t, nil)
	load := `"waitUntil":"load"`
	type second func(site string) *httptest.ResponseRecorder
	for i, tc := range []struct {
		name    string
		second  func(f *cacheFixture) second
		wantHit bool
	}{
		{"the same body", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder { return f.text(bodyAt(site, load)) }
		}, true},
		{"keys in another order, other spaces", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder {
				return f.text(`{ "waitUntil" : "load", "url" : "` + site + `" }`)
			}
		}, true},
		{"nested objects in another order", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder {
				f.text(bodyAt(site, `"viewport":{"width":800,"height":600}`))
				return f.text(`{"viewport":{"height":600,"width":800},"url":"` + site + `"}`)
			}
		}, true},
		{"another caller with another key", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder {
				return f.ask(cacheOtherKey, "POST", "/api/v1/test/json", bodyAt(site, load))
			}
		}, true},
		{"a credential sent in the query", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder {
				return f.ask(cacheOtherKey, "POST", "/api/v1/test/json?api_key=whatever", bodyAt(site, load))
			}
		}, true},
		{"another page", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder { return f.text(bodyAt(site+"/other", load)) }
		}, false},
		{"another option", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder { return f.text(bodyAt(site, `"waitUntil":"networkidle"`)) }
		}, false},
		{"an option that was not there", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder { return f.text(bodyAt(site, load+`,"timeout":5000`)) }
		}, false},
		{"another list order", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder {
				f.text(bodyAt(site, `"blockUrls":["a","b"]`))
				return f.text(bodyAt(site, `"blockUrls":["b","a"]`))
			}
		}, false},
		{"another format asked for", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder {
				return f.text(bodyAt(site, load), "Accept", "application/cbor")
			}
		}, false},
		{"another parameter of the response", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder {
				return f.ask(cacheUserKey, "POST", "/api/v1/test/json?pretty=true", bodyAt(site, load))
			}
		}, false},
		{"another number written", func(f *cacheFixture) second {
			return func(site string) *httptest.ResponseRecorder {
				f.text(bodyAt(site, `"cpuThrottlingRate":4`))
				return f.text(bodyAt(site, `"cpuThrottlingRate":4.0`))
			}
		}, false},
	} {
		site := fmt.Sprintf("http://127.0.0.1:1/case%d", i) // every case has a page of its own, so none depends on another
		if rec := f.text(bodyAt(site, load)); result(rec) != cacheMiss {
			t.Fatalf("%s: the first request is %q, not a miss", tc.name, result(rec))
		}
		rec := tc.second(f)(site)
		if hit := result(rec) == cacheHit; hit != tc.wantHit {
			t.Errorf("%s: hit = %v, want %v (cache %q): %s", tc.name, hit, tc.wantHit, result(rec), rec.Body.String())
		}
	}
}

func TestTheParametersOfAGETAreTheRequestInAnyOrder(t *testing.T) {
	f := newCacheFixture(t, nil)
	q := url.Values{"url": {pageURL}, "waitUntil": {"load"}}
	first := f.ask(cacheUserKey, "GET", "/api/v1/test/json?"+q.Encode(), "")
	f.want(first, 200, cacheMiss, 1)
	f.want(f.ask(cacheUserKey, "GET", "/api/v1/test/json?waitUntil=load&url="+url.QueryEscape(pageURL), ""), 200, cacheHit, 1)
	f.want(f.ask(cacheUserKey, "GET", "/api/v1/test/json?waitUntil=load&url="+url.QueryEscape(pageURL)+"&api_key=abc", ""), 200, cacheHit, 1)
	// The GET and the POST of one operation are different requests: they are answered by the same handler, but
	// what the response says about how it was asked for is not the same.
	f.want(f.text(pageBody(`"waitUntil":"load"`)), 200, cacheMiss, 2)
}

// A request that does more than ask for what a page shows is rendered every time, however it is written.
func TestARequestThatDoesMoreThanReadAPageIsNotKept(t *testing.T) {
	f := newCacheFixture(t, nil)
	bodies := map[string]string{
		"a session":                pageBody(`"sessionId":"s1"`),
		"a session in other case":  pageBody(`"SessionID":"s1"`),
		"a page":                   pageBody(`"pageId":"p1","sessionId":"s1"`),
		"a page without a session": pageBody(`"pageId":"p1"`),
		"actions":                  pageBody(`"actions":[{"type":"wait","ms":10}]`),
		"actions in capitals":      pageBody(`"ACTIONS":[{"type":"wait"}]`),
		"a kept page":              pageBody(`"keepPage":true`),
		"a method":                 pageBody(`"method":"POST"`),
		"a body":                   pageBody(`"body":"a=1"`),
		"no page at all":           `{"waitUntil":"load"}`,
		"not an object":            `[1,2]`,
		"not json":                 `url=1`,
		"a wrong type":             pageBody(`"keepPage":"yes"`),
	}
	tried := 0
	for name, body := range bodies {
		for i := 1; i <= 2; i++ {
			rec := f.text(body)
			tried++
			if result(rec) != cacheBypass {
				t.Errorf("%s, request %d: cache %q (status %d): %s", name, i, result(rec), rec.Code, rec.Body.String())
			}
		}
	}
	for _, q := range []string{"sessionId=s1", "SESSIONID=s1", "pageId=p", "keepPage=true", "method=POST", "body=x", "bodyBase64=true", "actions=x", "Actions.0.type=wait"} {
		rec := f.ask(cacheUserKey, "GET", "/api/v1/test/json?url="+url.QueryEscape(pageURL)+"&"+q, "")
		tried++
		if result(rec) != cacheBypass {
			t.Errorf("?%s: cache %q (%d): %s", q, result(rec), rec.Code, rec.Body.String())
		}
	}
	if st := f.srv.cacheStatus(); st.Entries != 0 || st.Bypasses != int64(tried) || st.Hits+st.Misses != 0 {
		t.Fatalf("%d requests that must not be kept: %+v", tried, st)
	}
	// A method that is the default is nothing to be careful about.
	f.begin()
	f.want(f.text(pageBody(`"method":"get"`)), 200, cacheMiss, 1)
	f.want(f.text(pageBody(`"method":"get"`)), 200, cacheHit, 1)
}

func TestWhatTheClientAsksOfTheCache(t *testing.T) {
	f := newCacheFixture(t, nil)
	clock := newTestClock()
	f.srv.rcache.store.SetClock(clock.now)
	ask := func(cc string) *httptest.ResponseRecorder {
		if cc == "" {
			return f.text(pageBody(""))
		}
		return f.text(pageBody(""), "Cache-Control", cc)
	}

	f.want(ask(""), 200, cacheMiss, 1)
	f.want(ask("no-store"), 200, cacheBypass, 2)
	f.want(ask(""), 200, cacheHit, 2) // no-store did not touch what was kept, and kept nothing
	if !strings.Contains(ask("").Body.String(), `"render":1`) {
		t.Fatal("no-store replaced the stored answer")
	}

	f.want(ask("no-cache"), 200, cacheRefresh, 3)
	if rec := ask(""); result(rec) != cacheHit || !strings.Contains(rec.Body.String(), `"render":3`) {
		t.Fatalf("an answer that was asked for fresh must replace the stored one: %q %s", result(rec), rec.Body.String())
	}
	f.want(ask("max-age=0"), 200, cacheRefresh, 4)
	f.want(ask("No-Cache, max-age=3600"), 200, cacheRefresh, 5)
	f.want(ask("no-cache, no-store"), 200, cacheBypass, 6)

	clock.advance(30 * time.Second)
	f.want(ask("max-age=60"), 200, cacheHit, 6)
	f.want(ask("max-age=\"60\""), 200, cacheHit, 6)
	f.want(ask("max-age=10"), 200, cacheMiss, 7) // 30s old, and this request takes 10s
	f.want(ask("max-age=10"), 200, cacheHit, 7)  // the answer it made is fresh
	f.want(ask("max-age=soon"), 200, cacheHit, 7)
	f.want(ask("only-if-cached, public"), 200, cacheHit, 7)
	st := f.srv.cacheStatus()
	if st.Hits != 8 || st.Misses != 2 || st.Refreshes != 3 || st.Bypasses != 2 {
		t.Fatalf("%+v", st)
	}
}

func TestAnAnswerThatIsNotCleanIsNotKept(t *testing.T) {
	f := newCacheFixture(t, nil)

	// The site answered with an error: the page is opened again, until it answers well.
	for _, status := range []int{404, 500, 503} {
		f.begin()
		site := fmt.Sprintf("http://127.0.0.1:1/status%d", status)
		f.set(func() { f.status = status })
		f.want(f.text(bodyAt(site, "")), 200, cacheMiss, 1)
		f.want(f.text(bodyAt(site, "")), 200, cacheMiss, 2)
		f.set(func() { f.status = 200 })
		f.want(f.text(bodyAt(site, "")), 200, cacheMiss, 3)
		f.want(f.text(bodyAt(site, "")), 200, cacheHit, 3)
	}

	// A redirect is not an error.
	f.begin()
	f.set(func() { f.status = 302 })
	f.want(f.text(bodyAt("http://127.0.0.1:1/redirect", "")), 200, cacheMiss, 1)
	f.want(f.text(bodyAt("http://127.0.0.1:1/redirect", "")), 200, cacheHit, 1)
	f.set(func() { f.status = 200 })

	// The page did not load but the request went on (failOnNetworkError is off): there is nothing to hand out later.
	f.begin()
	site := "http://127.0.0.1:1/never-loaded"
	f.set(func() { f.status, f.errText = 0, "net::ERR_CONNECTION_REFUSED" })
	f.want(f.text(bodyAt(site, "")), 200, cacheMiss, 1)
	f.want(f.text(bodyAt(site, "")), 200, cacheMiss, 2)
	f.set(func() { f.status, f.errText = 200, "" })

	// Only a complete answer is kept.
	f.begin()
	f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/partial", bodyAt(site+"/partial", "")), 206, cacheMiss, 1)
	f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/partial", bodyAt(site+"/partial", "")), 206, cacheMiss, 2)

	// The request failed, and an error carries no word about the cache.
	f.begin()
	site = "http://127.0.0.1:1/refused"
	start := f.runs.Load()
	f.set(func() {
		f.failed = func(n int32) error {
			if n-start <= 2 {
				return Errorf(http.StatusBadGateway, "navigation_failed", "net::ERR_CONNECTION_REFUSED")
			}
			return nil
		}
	})
	f.want(f.text(bodyAt(site, "")), 502, "", 1)
	f.want(f.text(bodyAt(site, "")), 502, "", 2)
	f.want(f.text(bodyAt(site, "")), 200, cacheMiss, 3)
	f.want(f.text(bodyAt(site, "")), 200, cacheHit, 3)
	f.set(func() { f.failed = nil })

	// A request the handler refuses.
	entries := f.srv.cacheStatus().Entries
	for i := 0; i < 2; i++ {
		rec := f.text(bodyAt(site, `"noSuchField":1`))
		if rec.Code != 400 || result(rec) != "" {
			t.Fatalf("%d %q: %s", rec.Code, result(rec), rec.Body.String())
		}
	}
	if f.srv.cacheStatus().Entries != entries {
		t.Fatal("an error was kept")
	}
}

func TestAnAnswerThatIsTooLargeIsNotKept(t *testing.T) {
	f := newCacheFixture(t, func(c *config.Config) { c.Cache.MaxEntryBytes = 2000 })
	small := `{"html":"<p>small</p>"}`
	f.want(f.text(small), 200, cacheMiss, 1)
	f.want(f.text(small), 200, cacheHit, 1)
	// A body longer than the limit is not even collected as it goes out; one that is shorter but that costs more
	// with what the entry needs besides it is turned down when it is stored.
	for _, size := range []int{3000, 1700} {
		f.begin()
		big := `{"html":"` + strings.Repeat("x", size) + `"}`
		f.want(f.text(big), 200, cacheMiss, 1)
		f.want(f.text(big), 200, cacheMiss, 2)
	}
	if st := f.srv.cacheStatus(); st.Entries != 1 {
		t.Fatalf("%+v", st)
	}
}

// What the request says it is allowed to see is part of what it is asking for.
func TestCallersWhoMaySeeDifferentThingsDoNotShareAnswers(t *testing.T) {
	f := newCacheFixture(t, func(c *config.Config) {
		c.Security.APIKeys = nil
		c.Security.Tenants = []config.TenantConfig{
			{Name: "acme", Keys: []string{"acme-key-1234567890-aaaa"}, Defaults: config.TenantDefaults{ViewportWidth: 800, ViewportHeight: 600}},
			{Name: "globex", Keys: []string{"globex-key-1234567890-bbbb"}, Defaults: config.TenantDefaults{ViewportWidth: 1280, ViewportHeight: 800}},
		}
		c.Security.Keys = []config.KeyConfig{
			{Name: "plain-one", Key: "plain-one-key-1234567890"},
			{Name: "plain-two", Key: "plain-two-key-1234567890"},
			{Name: "narrow-one", Key: "narrow-one-key-1234567890", AllowedHosts: []string{"127.0.0.1", "example.com"}},
			{Name: "narrow-two", Key: "narrow-two-key-1234567890", AllowedHosts: []string{"example.com", "127.0.0.1"}},
			{Name: "narrow-other", Key: "narrow-other-key-1234567890", AllowedHosts: []string{"127.0.0.1"}},
		}
	})
	ask := func(key string) *httptest.ResponseRecorder {
		return f.ask(key, "POST", "/api/v1/test/json", pageBody(""))
	}
	// Tenants fill in what a request leaves out differently, so what one rendered is not what the other asked for.
	f.want(ask("acme-key-1234567890-aaaa"), 200, cacheMiss, 1)
	f.want(ask("globex-key-1234567890-bbbb"), 200, cacheMiss, 2)
	f.want(ask("acme-key-1234567890-aaaa"), 200, cacheHit, 2)
	f.want(ask("globex-key-1234567890-bbbb"), 200, cacheHit, 2)
	// Callers who are not tenants are one party: whoever passes the checks gets what was made for the same request.
	f.want(ask("plain-one-key-1234567890"), 200, cacheMiss, 3)
	f.want(ask("plain-two-key-1234567890"), 200, cacheHit, 3)
	// A host restriction shapes what the browser may load while it renders; callers under different ones do not
	// share, and callers under the same one do, whatever order it is written in.
	f.want(ask("narrow-one-key-1234567890"), 200, cacheMiss, 4)
	f.want(ask("narrow-two-key-1234567890"), 200, cacheHit, 4)
	f.want(ask("narrow-other-key-1234567890"), 200, cacheMiss, 5)
	f.want(ask("narrow-other-key-1234567890"), 200, cacheHit, 5)
}

// A stored answer is no way around the URL policy: the request is held to what a render checks first.
func TestAHitIsHeldToTheURLPolicy(t *testing.T) {
	f := newCacheFixture(t, nil)
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)
	f.want(f.text(pageBody("")), 200, cacheHit, 1)

	allowed := f.srv.policy.Config()
	denied := allowed
	denied.DeniedHosts = append(append([]string{}, allowed.DeniedHosts...), "127.0.0.1")
	f.srv.policy.Update(denied)
	rec := f.text(pageBody(""))
	if rec.Code < 400 || result(rec) != "" || f.runs.Load() != 1 {
		t.Fatalf("status %d, cache %q, %d renders: %s", rec.Code, result(rec), f.runs.Load(), rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "url_denied") && !strings.Contains(rec.Body.String(), "denied") {
		t.Errorf("the refusal does not say what the policy said: %s", rec.Body.String())
	}
	f.srv.policy.Update(allowed)
	f.want(f.text(pageBody("")), 200, cacheHit, 1)

	// The base URL of an HTML request is held to the policy as well.
	html := `{"html":"<p>x</p>","baseUrl":"http://127.0.0.1:1/base/"}`
	f.want(f.text(html), 200, cacheMiss, 2)
	f.want(f.text(html), 200, cacheHit, 2)
	f.srv.policy.Update(denied)
	if rec := f.text(html); rec.Code < 400 || result(rec) == cacheHit {
		t.Fatalf("a base URL that the policy denies was served from the cache: %d %q", rec.Code, result(rec))
	}
}

// A hit is a request like any other as far as limits go; it only does not need a browser.
func TestAHitCountsAgainstTheQuota(t *testing.T) {
	f := newCacheFixture(t, func(c *config.Config) {
		c.Security.Quotas = config.QuotaConfig{Enabled: true, Daily: 3}
	})
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)
	f.want(f.text(pageBody("")), 200, cacheHit, 1)
	third := f.text(pageBody(""))
	f.want(third, 200, cacheHit, 1)
	if rl := third.Header().Get("RateLimit"); !strings.Contains(rl, "r=0") {
		t.Errorf("the answers that were kept were not counted: RateLimit %q", rl)
	}
	rec := f.text(pageBody(""))
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), "quota_exceeded") {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
}

func TestAHitIsLimitedByTheRateLimit(t *testing.T) {
	f := newCacheFixture(t, func(c *config.Config) {
		c.Security.RateLimit = config.RateLimitConfig{Enabled: true, RequestsPerSecond: 0.001, Burst: 2, MaxClients: 100}
	})
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)
	f.want(f.text(pageBody("")), 200, cacheHit, 1)
	if rec := f.text(pageBody("")); rec.Code != 429 {
		t.Fatalf("the third request in a burst of 2: %d %q", rec.Code, result(rec))
	}
}

func TestAHitNeedsNoBrowserSlot(t *testing.T) {
	f := newCacheFixture(t, func(c *config.Config) { c.Security.MaxConcurrentRequests = 1 })
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)

	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	f.set(func() { f.gate, f.entered = gate, entered })
	t.Cleanup(func() { f.set(func() { f.gate = nil }) })
	other := make(chan *httptest.ResponseRecorder, 1)
	go func() { other <- f.text(`{"url":"http://127.0.0.1:1/other"}`) }()
	recv(t, entered, "the render that holds the only slot") // the only slot is taken

	hit := make(chan *httptest.ResponseRecorder, 1)
	go func() { hit <- f.text(pageBody("")) }()
	select {
	case rec := <-hit:
		if result(rec) != cacheHit || rec.Code != 200 {
			t.Fatalf("%d %q", rec.Code, result(rec))
		}
	case <-time.After(5 * time.Second):
		close(gate)
		t.Fatal("a hit waited for a browser slot")
	}
	close(gate)
	if rec := recv(t, other, "the render"); rec.Code != 200 {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
}

// Requests for the same answer that come while it is being made wait for it, and one render serves them all.
func TestRequestsForTheSameAnswerShareOneRender(t *testing.T) {
	f := newCacheFixture(t, nil)
	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	f.set(func() { f.gate, f.entered = gate, entered })
	const followers = 8
	all := make(chan *httptest.ResponseRecorder, followers+1)
	go func() { all <- f.text(pageBody("")) }()
	recv(t, entered, "the render to start")
	for i := 0; i < followers; i++ {
		go func() { all <- f.text(pageBody("")) }()
	}
	until(t, "the others to wait", func() bool { return f.srv.rcache.waiting.Load() == followers })
	close(gate)
	counts := map[string]int{}
	for i := 0; i < followers+1; i++ {
		rec := recv(t, all, "an answer")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"render":1`) {
			t.Fatalf("%d: %s", rec.Code, rec.Body.String())
		}
		counts[result(rec)]++
	}
	if f.runs.Load() != 1 || counts[cacheMiss] != 1 || counts[cacheHit] != followers {
		t.Fatalf("%d renders, results %v", f.runs.Load(), counts)
	}
	if f.srv.rcache.waiting.Load() != 0 {
		t.Fatal("requests are still counted as waiting")
	}
}

// When the render they wait for fails, one of them takes over; the others wait for that one.
func TestWhenTheRenderFailsOneOfTheOthersMakesTheAnswer(t *testing.T) {
	f := newCacheFixture(t, nil)
	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	f.set(func() {
		f.gate, f.entered = gate, entered
		f.failed = func(n int32) error {
			if n == 1 {
				return Errorf(http.StatusBadGateway, "navigation_failed", "refused")
			}
			return nil
		}
	})
	const followers = 5
	all := make(chan *httptest.ResponseRecorder, followers+1)
	go func() { all <- f.text(pageBody("")) }()
	recv(t, entered, "the render to start")
	for i := 0; i < followers; i++ {
		go func() { all <- f.text(pageBody("")) }()
	}
	until(t, "the others to wait", func() bool { return f.srv.rcache.waiting.Load() == followers })
	close(gate) // the first render fails; the second finds the gate open
	codes := map[int]int{}
	for i := 0; i < followers+1; i++ {
		codes[recv(t, all, "an answer").Code]++
	}
	if codes[502] != 1 || codes[200] != followers || f.runs.Load() != 2 {
		t.Fatalf("%v, %d renders: one render fails and one more makes the answer for everybody else", codes, f.runs.Load())
	}
}

func TestARequestThatGivesUpWhileItWaitsLeavesTheOthersAlone(t *testing.T) {
	f := newCacheFixture(t, nil)
	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	f.set(func() { f.gate, f.entered = gate, entered })
	leader := make(chan *httptest.ResponseRecorder, 1)
	go func() { leader <- f.text(pageBody("")) }()
	recv(t, entered, "the render to start")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		req := httptest.NewRequest("POST", "/api/v1/test/json", strings.NewReader(pageBody(""))).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", cacheUserKey)
		f.h.ServeHTTP(httptest.NewRecorder(), req)
	}()
	until(t, "the request to wait", func() bool { return f.srv.rcache.waiting.Load() == 1 })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		close(gate)
		t.Fatal("a request whose client left kept waiting")
	}
	if f.srv.rcache.waiting.Load() != 0 {
		t.Fatal("it is still counted as waiting")
	}
	close(gate)
	if rec := recv(t, leader, "the render"); rec.Code != 200 || result(rec) != cacheMiss {
		t.Fatalf("%d %q", rec.Code, result(rec))
	}
	f.want(f.text(pageBody("")), 200, cacheHit, 1)
}

// A hit describes the body that was stored the way the render did, and the request it answers the way a render of
// it would: nothing that belonged to the request that made the answer is handed to another.
func TestAHitCarriesTheHeadersOfTheAnswerAndNotOfTheRequestThatMadeIt(t *testing.T) {
	f := newCacheFixture(t, func(c *config.Config) { c.Security.Quotas = config.QuotaConfig{Enabled: true, Daily: 100} })
	post := func() *httptest.ResponseRecorder {
		return f.ask(cacheUserKey, "POST", "/api/v1/test/image", pageBody(""))
	}
	miss, hit := post(), post()
	f.want(hit, 200, cacheHit, 1)
	if hit.Body.String() != "PNG-1" || miss.Body.String() != "PNG-1" {
		t.Fatalf("bodies %q %q", miss.Body.String(), hit.Body.String())
	}
	own := map[string]bool{ // what belongs to the request that is answered
		"Surfmonkey-Cache": true, "Age": true, "X-Request-Id": true, "X-Surfmonkey-Duration": true, "Server-Timing": true,
		"Ratelimit": true, "Ratelimit-Policy": true, "Date": true, "Content-Length": true,
	}
	for name, vals := range miss.Header() {
		if own[http.CanonicalHeaderKey(name)] {
			continue
		}
		if got := hit.Header().Values(name); strings.Join(got, "|") != strings.Join(vals, "|") {
			t.Errorf("%s: the render sent %q and the hit %q", name, vals, got)
		}
	}
	for name := range hit.Header() {
		if own[http.CanonicalHeaderKey(name)] {
			continue
		}
		if len(miss.Header().Values(name)) == 0 {
			t.Errorf("the hit carries %s, which the render did not send", name)
		}
	}
	for _, name := range []string{"X-Surfmonkey-Final-Url", "X-Surfmonkey-Status", "X-Surfmonkey-Width", "X-Surfmonkey-Height", "Content-Disposition"} {
		if hit.Header().Get(name) == "" {
			t.Errorf("the hit lacks %s: %v", name, hit.Header())
		}
	}
	if hit.Header().Get("X-Request-Id") == miss.Header().Get("X-Request-Id") {
		t.Error("a hit carries the id of the request that made the answer")
	}
	if rl := hit.Header().Get("RateLimit"); rl == "" || rl == miss.Header().Get("RateLimit") {
		t.Errorf("the rate limit figures of a hit are the ones of its own request, not the stored ones: %q after %q", rl, miss.Header().Get("RateLimit"))
	}
	if hit.Header().Get("Content-Length") != strconv.Itoa(len(hit.Body.Bytes())) {
		t.Errorf("Content-Length %q", hit.Header().Get("Content-Length"))
	}
}

// An operation that cannot say it opened a page and got a good answer from it has nothing the cache can vouch for.
func TestAnAnswerThatDoesNotSayWhatPageItCameFromIsNotKept(t *testing.T) {
	f := newCacheFixture(t, nil)
	for i := int32(1); i <= 2; i++ {
		f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/nonav", pageBody("")), 200, cacheMiss, i)
	}
	if f.srv.cacheStatus().Entries != 0 {
		t.Fatal("an answer without a page was kept")
	}
}

// What the audit log says about a request is the same whether the answer was rendered or kept.
func TestTheAuditLogTellsAHitFromARenderAndNamesWhatItWasFor(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit", "audit.log")
	f := newCacheFixture(t, func(c *config.Config) {
		c.Logging.Audit = config.AuditConfig{Enabled: true, Path: auditPath, MaxSizeMb: 8, MaxFiles: 2}
	})
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)
	f.want(f.text(pageBody("")), 200, cacheHit, 1)
	f.want(f.text(pageBody(""), "Cache-Control", "no-store"), 200, cacheBypass, 2)
	if rec := f.ask(reloadAdminKey, "DELETE", "/api/v1/admin/cache?operation=text&host=127.0.0.1", ""); rec.Code != 200 {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	if err := f.srv.auditLog.log.Flush(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	var seen, purges []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var ev struct {
			Action  string         `json:"action"`
			Status  int            `json:"status"`
			Targets []string       `json:"targets"`
			Fields  map[string]any `json:"fields"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if ev.Action == "cache.purge" {
			purges = append(purges, fmt.Sprint(ev.Fields["operation"], " ", ev.Fields["host"], " ", ev.Fields["count"]))
		}
		if ev.Action != "testJSON" {
			continue
		}
		if ev.Status != 200 || len(ev.Targets) != 1 || ev.Targets[0] != pageURL {
			t.Errorf("an event does not say what the request was for: %+v", ev)
		}
		seen = append(seen, fmt.Sprint(ev.Fields["cache"]))
	}
	if strings.Join(seen, " ") != "miss hit bypass" {
		t.Fatalf("the events say %v, want one for each of miss, hit, bypass", seen)
	}
	// A purge is something an operator did, and the log says what was asked for and how much it removed.
	if len(purges) != 1 || purges[0] != "text 127.0.0.1 1" {
		t.Fatalf("the log of the purge: %q", purges)
	}
}

// The answer is kept as the handler made it. Whether it is compressed is decided for each response, by the client
// that gets it, and not by the one that made the answer.
func TestAHitIsCompressedForTheClientThatAsksAndOnlyThen(t *testing.T) {
	f := newCacheFixture(t, nil)
	body := `{"html":"` + strings.Repeat("x", 4000) + `"}`
	unzip := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		if rec.Header().Get("Content-Encoding") != "gzip" {
			return rec.Body.String()
		}
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		return string(plain)
	}
	miss := f.text(body, "Accept-Encoding", "gzip")
	f.want(miss, 200, cacheMiss, 1)
	hit := f.text(body, "Accept-Encoding", "gzip")
	f.want(hit, 200, cacheHit, 1)
	plain := f.text(body)
	f.want(plain, 200, cacheHit, 1)
	if miss.Header().Get("Content-Encoding") != "gzip" || hit.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("the answer was not compressed for the clients that ask: %q %q", miss.Header().Get("Content-Encoding"), hit.Header().Get("Content-Encoding"))
	}
	if plain.Header().Get("Content-Encoding") != "" {
		t.Fatalf("a client that does not accept gzip got %q", plain.Header().Get("Content-Encoding"))
	}
	if a, b, c := unzip(miss), unzip(hit), unzip(plain); a != b || b != c || !strings.Contains(a, `"render":1`) {
		t.Fatalf("the bodies differ: %.80q %.80q %.80q", a, b, c)
	}
	if a, b := miss.Header().Values("Vary"), hit.Header().Values("Vary"); strings.Join(a, "|") != strings.Join(b, "|") {
		t.Errorf("Vary: %q for the render, %q for the hit", a, b)
	}
	if got := plain.Header().Values("Vary"); strings.Contains(strings.Join(got, ","), "Accept-Encoding") {
		t.Errorf("a response that is not compressed says it varies by encoding: %q", got)
	}
}

func TestEverythingTheCacheHoldsIsKeptSeparatelyPerOperation(t *testing.T) {
	f := newCacheFixture(t, nil)
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)
	f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/image", pageBody("")), 200, cacheMiss, 2)
	f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/pdf", pageBody("")), 200, cacheMiss, 3)
	f.want(f.text(pageBody("")), 200, cacheHit, 3)
}

func TestParsingCacheControl(t *testing.T) {
	for in, want := range map[string]cacheControl{
		"":                                 {},
		"no-store":                         {noStore: true},
		"No-Store":                         {noStore: true},
		"no-cache":                         {noCache: true},
		"max-age=0":                        {noCache: true},
		"max-age=30":                       {maxAge: 30 * time.Second},
		"max-age = 30":                     {maxAge: 30 * time.Second},
		`max-age="30"`:                     {maxAge: 30 * time.Second},
		"max-age=-5":                       {},
		"max-age=lots":                     {},
		"max-age=99999999999999999":        {maxAge: 2147483647 * time.Second},
		"public, max-age=10, no-transform": {maxAge: 10 * time.Second},
		"no-cache, no-store":               {noStore: true, noCache: true},
		"only-if-cached":                   {},
	} {
		if got := parseCacheControl(in); got != want {
			t.Errorf("%q: got %+v, want %+v", in, got, want)
		}
	}
}

func TestCanonicalJSON(t *testing.T) {
	same := [][2]string{
		{`{"a":1,"b":[1,2]}`, `{ "b" : [1, 2], "a":1 }`},
		{`{"a":{"x":1,"y":2}}`, `{"a":{"y":2,"x":1}}`},
		{"{\"a\":\"\\u00e9\"}", `{"a":"é"}`},
	}
	for _, p := range same {
		a, ok1 := canonicalJSON([]byte(p[0]))
		b, ok2 := canonicalJSON([]byte(p[1]))
		if !ok1 || !ok2 || string(a) != string(b) {
			t.Errorf("%s and %s should be the same request: %s / %s", p[0], p[1], a, b)
		}
	}
	different := [][2]string{
		{`{"a":[1,2]}`, `{"a":[2,1]}`},
		{`{"a":1}`, `{"a":1.0}`},
		{`{"a":"1"}`, `{"a":1}`},
		{`{"a":1}`, `{"a":1,"b":null}`},
		{`{"a":"x"}`, `{"A":"x"}`},
	}
	for _, p := range different {
		a, _ := canonicalJSON([]byte(p[0]))
		b, _ := canonicalJSON([]byte(p[1]))
		if string(a) == string(b) {
			t.Errorf("%s and %s are different requests", p[0], p[1])
		}
	}
	// Numbers keep the digits they were written with: a large id must not turn into a float.
	if out, _ := canonicalJSON([]byte(`{"n":12345678901234567890}`)); string(out) != `{"n":12345678901234567890}` {
		t.Errorf("a large number changed: %s", out)
	}
	for _, bad := range []string{``, `null`, `[]`, `"x"`, `1`, `{`, `{"a":1} {"b":2}`, `{"a":1}x`} {
		if _, ok := canonicalJSON([]byte(bad)); ok {
			t.Errorf("%q is not one JSON object", bad)
		}
	}
}

func TestCanonicalHostLists(t *testing.T) {
	for _, tc := range []struct {
		a, b [][]string
		same bool
	}{
		{nil, [][]string{{}}, true},
		{[][]string{{"a.com", "B.com"}}, [][]string{{"b.com", "a.com"}}, true},
		{[][]string{{"a.com"}, {"b.com"}}, [][]string{{"b.com"}, {"a.com"}}, true},
		{[][]string{{}, {"a.com"}}, [][]string{{"a.com"}}, true}, // a layer that does not restrict adds nothing
		{[][]string{{"a.com"}}, [][]string{{"a.com", "b.com"}}, false},
		{[][]string{{"a.com", "b.com"}}, [][]string{{"a.com"}, {"b.com"}}, false}, // two lists that both must allow a host are not one that lists both
		{nil, [][]string{{"a.com"}}, false},
	} {
		if got := canonicalHostLists(tc.a) == canonicalHostLists(tc.b); got != tc.same {
			t.Errorf("%v and %v: same = %v, want %v", tc.a, tc.b, got, tc.same)
		}
	}
}

func TestWhichQueriesCanBeKept(t *testing.T) {
	keep := func(raw string) bool {
		q, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		_, ok := probeQuery(q)
		return ok
	}
	for raw, want := range map[string]bool{
		"url=http://a.example/":                     true,
		"html=%3Cp%3E":                              true,
		"url=http://a.example/&waitUntil=load":      true,
		"url=http://a.example/&fullPage=true":       true,
		"":                                          false,
		"waitUntil=load":                            false,
		"url=http://a.example/&sessionId=s":         false,
		"url=http://a.example/&SessionId=s":         false,
		"url=http://a.example/&keepPage=false":      false, // not worth working out what it means
		"url=http://a.example/&Method=GET":          false,
		"url=http://a.example/&body.x=1":            false,
		"url=http://a.example/&actions.0.type=wait": false,
	} {
		if got := keep(raw); got != want {
			t.Errorf("?%s: keepable = %v, want %v", raw, got, want)
		}
	}

	// What the page is comes from the parameters that are named so, and only from those: a parameter with a dot in its
	// name is a field inside something, and url.x is not the URL, whatever it holds.
	read := func(raw string) cacheProbe {
		t.Helper()
		q, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		p, ok := probeQuery(q)
		if !ok {
			t.Fatalf("?%s: not keepable", raw)
		}
		return p
	}
	if p := read("html=%3Cp%3E&url.x=http%3A%2F%2Fa.example%2F&baseUrl.y=http%3A%2F%2Fb.example%2F&html.z=1"); p.URL != "" || p.BaseURL != "" || p.HTML != "<p>" {
		t.Errorf("a field inside another was taken for the field itself: %+v", p)
	}
	if p := read("URL=http%3A%2F%2Fa.example%2F&Html=x&BaseURL=http%3A%2F%2Fb.example%2F"); p.URL != "http://a.example/" || p.HTML != "x" || p.BaseURL != "http://b.example/" {
		t.Errorf("the names were not read as the handler reads them: %+v", p)
	}
}

// What one operation does with the cache is stated on the route, and the configuration offers exactly those.
func TestTheOperationsThatDeclareThemselvesCacheableAreTheOnesTheConfigurationOffers(t *testing.T) {
	f := newReloadFixture(t, false)
	rec := do(t, f.h, "GET", "/openapi.json", "", nil)
	if rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	var doc struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	declared := map[string]int{}
	for path, methods := range doc.Paths {
		for method, op := range methods {
			name, ok := op["x-surfmonkey-cacheable"].(string)
			if !ok {
				continue
			}
			declared[name]++
			if want := "/api/v1/" + name; path != want {
				t.Errorf("%s %s says it is %q: the name is the path after /api/v1", strings.ToUpper(method), path, name)
			}
			params, _ := op["parameters"].([]any)
			hasHeader := false
			for _, p := range params {
				if m, _ := p.(map[string]any); m["name"] == "Cache-Control" && m["in"] == "header" {
					hasHeader = true
				}
			}
			if !hasHeader {
				t.Errorf("%s %s does not document the Cache-Control request header", method, path)
			}
			headers, _ := op["responses"].(map[string]any)["200"].(map[string]any)["headers"].(map[string]any)
			if headers["Surfmonkey-Cache"] == nil || headers["Age"] == nil {
				t.Errorf("%s %s does not document Surfmonkey-Cache and Age on its 200: %v", method, path, headers)
			}
		}
	}
	for _, name := range config.CacheableOperations {
		if declared[name] == 0 {
			t.Errorf("the configuration offers %q, and no route declares it", name)
		}
		delete(declared, name)
	}
	for name := range declared {
		t.Errorf("a route declares %q, which the configuration does not offer", name)
	}
}

func TestStatusAndPurgeOfTheCache(t *testing.T) {
	f := newCacheFixture(t, nil)
	clock := newTestClock()
	f.srv.rcache.store.SetClock(clock.now)
	admin := func(method, path string) *httptest.ResponseRecorder {
		return f.ask(reloadAdminKey, method, path, "")
	}
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)
	f.want(f.text(`{"url":"http://Alpha.Test:1/b"}`), 200, cacheMiss, 2)
	f.want(f.text(`{"html":"<p>x</p>"}`), 200, cacheMiss, 3)
	f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/pdf", pageBody("")), 200, cacheMiss, 4)
	f.want(f.text(pageBody("")), 200, cacheHit, 4)

	clock.advance(2 * time.Minute)
	rec := admin("GET", "/api/v1/admin/cache")
	if rec.Code != 200 {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	var st CacheStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || st.Entries != 4 || st.Bytes <= 0 || st.Hits != 1 || st.Misses != 4 || st.TTLSeconds != 300 || st.MaxEntries != 1000 || len(st.Operations) != 2 {
		t.Fatalf("%+v", st)
	}
	if st.Operations[0].Operation != "pdf" || st.Operations[0].Entries != 1 || st.Operations[1].Operation != "text" || st.Operations[1].Entries != 3 ||
		st.Operations[0].OldestAgeSeconds != 120 || st.Operations[1].OldestAgeSeconds != 120 || st.Operations[0].Bytes <= 0 || st.Operations[0].Bytes+st.Operations[1].Bytes != st.Bytes {
		t.Fatalf("%+v", st.Operations)
	}
	for _, secret := range []string{"127.0.0.1", "alpha.test", "/page", "<p>"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("the status shows what was asked for: %s in %s", secret, rec.Body.String())
		}
	}
	if rec := f.ask(cacheUserKey, "GET", "/api/v1/admin/cache", ""); rec.Code != 403 {
		t.Errorf("a key that is not an admin's may look at the cache: %d", rec.Code)
	}
	if rec := f.ask(cacheUserKey, "DELETE", "/api/v1/admin/cache", ""); rec.Code != 403 {
		t.Errorf("a key that is not an admin's may purge the cache: %d", rec.Code)
	}

	purge := func(query string, wantCount int) {
		t.Helper()
		rec := admin("DELETE", "/api/v1/admin/cache"+query)
		var out CountResult
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Count != wantCount {
			t.Fatalf("DELETE %s: %d %s, want %d removed", query, rec.Code, rec.Body.String(), wantCount)
		}
	}
	purge("?host=ALPHA.test.", 1) // case and the trailing dot do not matter
	purge("?operation=pdf", 1)
	purge("?operation=text&host=127.0.0.1", 1)
	if st := f.srv.cacheStatus(); st.Entries != 1 || st.Purged != 3 {
		t.Fatalf("%+v", st)
	}
	purge("", 1) // everything that is left: the answer to the HTML request
	f.want(f.text(pageBody("")), 200, cacheMiss, 5)
	if rec := admin("DELETE", "/api/v1/admin/cache?operation=evaluate"); rec.Code != 400 || !strings.Contains(rec.Body.String(), "evaluate") {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
}

func TestMetricsOfTheCache(t *testing.T) {
	f := newCacheFixture(t, nil)
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)
	f.want(f.text(pageBody("")), 200, cacheHit, 1)
	f.want(f.text(pageBody("")), 200, cacheHit, 1)
	f.want(f.text(pageBody(`"sessionId":"s"`)), 200, cacheBypass, 2)
	f.srv.rcache.purge("", "")

	rec := f.ask(reloadAdminKey, "GET", "/metrics", "")
	if rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`surfmonkey_cache_requests_total{operation="text",result="miss"} 1`,
		`surfmonkey_cache_requests_total{operation="text",result="hit"} 2`,
		`surfmonkey_cache_requests_total{operation="text",result="bypass"} 1`,
		"surfmonkey_cache_entries 0",
		"surfmonkey_cache_bytes 0",
		`surfmonkey_cache_evictions_total{reason="purged"} 1`,
		`surfmonkey_cache_evictions_total{reason="expired"} 0`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("metrics lack %q", want)
		}
	}
}

// The cache follows the configuration without a restart, and drops what the new configuration would not have let in.
func TestTheCacheFollowsAReload(t *testing.T) {
	r := newReloadFixture(t, true)
	f := &cacheFixture{t: t, status: 200}
	f.attach(r.srv)
	// What every step of the test keeps the same, so that a step changes what it says it changes and nothing else.
	step := func(change func(*config.Config)) {
		r.set(func(c *config.Config) {
			c.Cache.Enabled = true
			c.Logging.Level = "debug"
			c.Limits.Guards.MinFreeShmBytes = 2
			if change != nil {
				change(c)
			}
		}, nil)
	}

	// Off at start: nothing is kept until a reload switches it on.
	f.want(f.text(pageBody("")), 200, "", 1)
	step(nil)
	resp := r.reload("", 200)
	wantPaths(t, "applied", resp.Applied, "cache.enabled", "limits.guards.minFreeShmBytes", "logging.level")
	f.want(f.text(pageBody("")), 200, cacheMiss, 2)
	f.want(f.text(pageBody("")), 200, cacheHit, 2)
	f.want(f.ask(cacheUserKey, "POST", "/api/v1/test/pdf", pageBody("")), 200, cacheMiss, 3)

	entries := func() int { return f.srv.cacheStatus().Entries }
	if entries() != 2 {
		t.Fatalf("%d entries", entries())
	}

	// A reload that changes nothing the answers depend on keeps them: the log level, the thresholds of the guards.
	step(func(c *config.Config) { c.Logging.Level = "warn"; c.Limits.Guards.MinFreeShmBytes = 3 })
	resp = r.reload("", 200)
	wantPaths(t, "applied", resp.Applied, "limits.guards.minFreeShmBytes", "logging.level")
	if entries() != 2 {
		t.Fatalf("a reload that changed neither the policy nor the limits dropped answers: %d left", entries())
	}

	// The TTL and the bounds apply to what is held.
	step(func(c *config.Config) {
		c.Cache.TTL = config.Duration(90 * time.Second)
		c.Cache.MaxEntries = 1
	})
	resp = r.reload("", 200)
	wantPaths(t, "applied", resp.Applied, "cache.maxEntries", "cache.ttl", "limits.guards.minFreeShmBytes", "logging.level")
	if l := f.srv.rcache.store.Limits(); l.TTL != 90*time.Second || l.MaxEntries != 1 {
		t.Fatalf("%+v", l)
	}
	if entries() != 1 {
		t.Fatalf("the bound of one entry left %d", entries())
	}

	// Operations that are taken off the list lose their answers at once, and the ones that stay keep theirs.
	step(nil)
	r.reload("", 200)
	f.want(f.text(pageBody("")), 200, cacheMiss, 4)
	if entries() != 2 {
		t.Fatalf("%d entries before an operation leaves the list", entries())
	}
	step(func(c *config.Config) { c.Cache.Operations = []string{"pdf"} })
	r.reload("", 200)
	if got := f.srv.cacheStatus().Operations; len(got) != 1 || got[0].Operation != "pdf" || got[0].Entries != 1 {
		t.Fatalf("an operation that left the list kept its answers, or one that stayed lost them: %+v", got)
	}
	f.want(f.text(pageBody("")), 200, "", 5)

	// A change of the URL policy, or of a limit an answer depends on, drops everything.
	step(nil)
	r.reload("", 200)
	f.want(f.text(pageBody("")), 200, cacheMiss, 6)
	f.want(f.text(pageBody("")), 200, cacheHit, 6)
	r.set(func(c *config.Config) {
		c.Cache.Enabled = true
		c.Security.URLPolicy.DeniedHosts = []string{"other.example"}
	}, nil)
	r.reload("", 200)
	if entries() != 0 {
		t.Fatalf("a new URL policy left %d answers", entries())
	}
	f.want(f.text(pageBody("")), 200, cacheMiss, 7)
	step(func(c *config.Config) {
		c.Security.URLPolicy.DeniedHosts = []string{"other.example"}
		c.Limits.MaxHTMLLength = 4096
	})
	r.reload("", 200)
	if entries() != 0 {
		t.Fatalf("a new limit left %d answers", entries())
	}

	// A dry run changes nothing.
	f.want(f.text(pageBody("")), 200, cacheMiss, 8)
	step(func(c *config.Config) {
		c.Security.URLPolicy.DeniedHosts = []string{"other.example"}
		c.Limits.MaxHTMLLength = 4096
		c.Cache.Enabled = false
	})
	r.reload("?dryRun=true", 200)
	if entries() != 1 || !f.srv.rcache.allows("text") {
		t.Fatal("a dry run switched the cache off")
	}

	// And off again: nothing is kept, and nothing that was kept is given out.
	r.reload("", 200)
	if entries() != 0 {
		t.Fatalf("%d answers are held by a cache that is off", entries())
	}
	f.want(f.text(pageBody("")), 200, "", 9)
	f.want(f.text(pageBody("")), 200, "", 10)
}

// Of the limits, the answers depend on the ones that bound a request: how long its HTML may be, how many steps it may
// have, how large a page may be. The thresholds of the resource guards say when the server refuses work, and the
// circuit breaker needs a restart: a change of those must not throw away what was kept.
func TestOnlyTheLimitsThatAnAnswerDependsOnDropWhatIsKept(t *testing.T) {
	base := config.Default().Limits
	with := func(change func(*config.LimitsConfig)) config.LimitsConfig {
		l := base
		change(&l)
		return l
	}
	same := map[string]config.LimitsConfig{
		"nothing":                    base,
		"a threshold of the guards":  with(func(l *config.LimitsConfig) { l.Guards.MinFreeShmBytes++ }),
		"the disk threshold":         with(func(l *config.LimitsConfig) { l.Guards.MinFreeDiskPercent += 5 }),
		"what the breaker counts":    with(func(l *config.LimitsConfig) { l.Breaker.MinRequests++ }),
		"the hosts the breaker lets": with(func(l *config.LimitsConfig) { l.Breaker.ExemptHosts = []string{"*.example"} }),
	}
	for name, l := range same {
		if rendersDiffer(base, l) {
			t.Errorf("%s: the answers that were kept do not depend on it", name)
		}
	}
	differ := map[string]config.LimitsConfig{
		"the length of the HTML":     with(func(l *config.LimitsConfig) { l.MaxHTMLLength-- }),
		"the length of a script":     with(func(l *config.LimitsConfig) { l.MaxScriptLength++ }),
		"the steps of a request":     with(func(l *config.LimitsConfig) { l.MaxActionsPerRequest++ }),
		"the size of a response":     with(func(l *config.LimitsConfig) { l.MaxResponseBodyBytes-- }),
		"the guards and a rule with": with(func(l *config.LimitsConfig) { l.Guards.MinFreeShmBytes++; l.MaxPDFPages++ }),
	}
	for name, l := range differ {
		if !rendersDiffer(base, l) {
			t.Errorf("%s: an answer that was kept was made under another rule", name)
		}
	}
}

// An answer that is being made when the cache is switched off is not kept after all.
func TestAnAnswerThatFinishesAfterTheCacheWasSwitchedOffIsNotKept(t *testing.T) {
	f := newCacheFixture(t, nil)
	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	f.set(func() { f.gate, f.entered = gate, entered })
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.text(pageBody("")) }()
	recv(t, entered, "the render to start")
	off := f.srv.live.Load().Cache
	off.Enabled = false
	f.srv.rcache.apply(off)
	close(gate)
	if rec := recv(t, done, "the answer"); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	if n := f.srv.cacheStatus().Entries; n != 0 {
		t.Fatalf("%d answers held by a cache that is off", n)
	}
}

func TestTheSweeperDropsWhatHasExpired(t *testing.T) {
	old := cacheSweepEvery
	cacheSweepEvery = 10 * time.Millisecond
	defer func() { cacheSweepEvery = old }()
	f := newCacheFixture(t, func(c *config.Config) { c.Cache.TTL = config.Duration(50 * time.Millisecond) })
	f.want(f.text(pageBody("")), 200, cacheMiss, 1)
	deadline := time.Now().Add(5 * time.Second)
	for f.srv.cacheStatus().Entries != 0 {
		if time.Now().After(deadline) {
			t.Fatal("an answer past its TTL is still held")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st := f.srv.cacheStatus(); st.Expired != 1 || st.Bytes != 0 {
		t.Fatalf("%+v", st)
	}
}
