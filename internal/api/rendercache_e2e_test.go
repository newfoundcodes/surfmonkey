package api

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// A pixel, for the page of the counting site to show.
var onePixelPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")

// countingSite is a site that counts how often the browser came for each page, so that a test can tell a page that
// was opened from one that was kept.
type countingSite struct {
	*httptest.Server
	mu      sync.Mutex
	visits  map[string]int // by path and query
	answers map[string]int // the status a path answers with; 200 when it is not there
	delay   map[string]time.Duration
}

func newCountingSite(t testing.TB) *countingSite {
	t.Helper()
	cs := &countingSite{visits: map[string]int{}, answers: map[string]int{}, delay: map[string]time.Duration{}}
	cs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.mu.Lock()
		cs.visits[r.URL.RequestURI()]++
		n, status, delay := cs.visits[r.URL.RequestURI()], cs.answers[r.URL.Path], cs.delay[r.URL.Path]
		cs.mu.Unlock()
		switch r.URL.Path {
		case "/pixel.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(onePixelPNG)
			return
		case "/favicon.ico":
			http.NotFound(w, r)
			return
		}
		time.Sleep(delay)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if status != 0 {
			w.WriteHeader(status)
		}
		fmt.Fprintf(w, `<!doctype html><html lang="en"><head><title>Counting page</title>
<meta name="description" content="A page that counts how often it was opened">
<script type="application/ld+json">{"@context":"https://schema.org","@type":"Thing","name":"Counted"}</script></head>
<body><h1 id="h">Render %d</h1><h2>Second heading</h2><p>Some text to find in the page.</p><a href="/other">other</a>
<img src="/pixel.png" alt="a pixel" width="10" height="10">
<table><tr><th>a</th><th>b</th></tr><tr><td>1</td><td>2</td></tr></table>
<form action="/submit"><label>Name <input name="q"></label><button>Go</button></form></body></html>`, n)
	}))
	t.Cleanup(cs.Close)
	return cs
}

func (cs *countingSite) seen(uri string) int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.visits[uri]
}

func (cs *countingSite) answerWith(path string, status int) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.answers[path] = status
}

func (cs *countingSite) slow(path string, d time.Duration) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.delay[path] = d
}

// cacheAPI starts a server with a browser and the render cache switched on.
func cacheAPI(t testing.TB, mutate func(*config.Config)) *apiHarness {
	t.Helper()
	return startAPIWith(t, func(c *config.Config) {
		c.Cache.Enabled = true
		if mutate != nil {
			mutate(c)
		}
	})
}

// call sends a request with extra headers and returns the response and its whole body.
func (h *apiHarness) call(method, path string, body any, headers ...string) (*http.Response, []byte) {
	h.t.Helper()
	var rd *strings.Reader
	switch b := body.(type) {
	case nil:
		rd = strings.NewReader("")
	case string:
		rd = strings.NewReader(b)
	default:
		rd = strings.NewReader(mustJSON(b))
	}
	req, err := http.NewRequest(method, h.base+path, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		h.t.Fatal(err)
	}
	return resp, buf.Bytes()
}

// A request for every operation that the render cache can keep, as a client would make it.
func cacheableRequests(page string) map[string]map[string]any {
	req := func(extra map[string]any) map[string]any {
		out := map[string]any{"url": page}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	return map[string]map[string]any{
		"accessibility":   req(nil),
		"content":         req(nil),
		"extract":         req(map[string]any{"fields": []map[string]any{{"name": "t", "selector": "h1"}}}),
		"find":            req(map[string]any{"text": "Some text"}),
		"forms":           req(nil),
		"headings":        req(nil),
		"images":          req(nil),
		"info":            req(nil),
		"links":           req(nil),
		"metadata":        req(nil),
		"mhtml":           req(nil),
		"pdf":             req(nil),
		"query":           req(map[string]any{"selector": "h1"}),
		"screenshot":      req(nil),
		"seo":             req(nil),
		"structured-data": req(nil),
		"tables":          req(nil),
		"text":            req(nil),
	}
}

// Every operation that the configuration offers answers the second request from what the first made, with the
// same body, and the site is not visited again.
func TestTheRenderCacheKeepsTheAnswerOfEveryOperationItOffers(t *testing.T) {
	h := cacheAPI(t, nil)
	site := newCountingSite(t)

	requests := cacheableRequests("")
	for _, name := range config.CacheableOperations {
		if requests[name] == nil {
			t.Errorf("the configuration offers %q, and this test does not ask for it", name)
		}
	}
	for _, name := range config.CacheableOperations {
		page := site.URL + "/page?op=" + url.QueryEscape(name)
		body := cacheableRequests(page)[name]
		path := "/api/v1/" + name

		first, firstBody := h.call("POST", path, body)
		if first.StatusCode != 200 || first.Header.Get("Surfmonkey-Cache") != "miss" {
			t.Errorf("%s: first request: %d, cache %q: %.300s", name, first.StatusCode, first.Header.Get("Surfmonkey-Cache"), firstBody)
			continue
		}
		visits := site.seen("/page?op=" + url.QueryEscape(name))
		if visits < 1 {
			t.Errorf("%s: the page was not opened", name)
		}
		second, secondBody := h.call("POST", path, body)
		if second.StatusCode != 200 || second.Header.Get("Surfmonkey-Cache") != "hit" {
			t.Errorf("%s: second request: %d, cache %q: %.300s", name, second.StatusCode, second.Header.Get("Surfmonkey-Cache"), secondBody)
			continue
		}
		if got := site.seen("/page?op=" + url.QueryEscape(name)); got != visits {
			t.Errorf("%s: the page was opened again (%d visits, %d before)", name, got, visits)
		}
		if !bytes.Equal(firstBody, secondBody) {
			t.Errorf("%s: the answers differ (%d and %d bytes)", name, len(firstBody), len(secondBody))
		}
		for _, hd := range []string{"Content-Type", "Content-Disposition", "X-Surfmonkey-Final-Url", "X-Surfmonkey-Status", "X-Surfmonkey-Width", "X-Surfmonkey-Height", "X-Surfmonkey-Pages"} {
			if a, b := first.Header.Get(hd), second.Header.Get(hd); a != b {
				t.Errorf("%s: %s is %q, then %q", name, hd, a, b)
			}
		}
		if second.Header.Get("Age") == "" || second.Header.Get("X-Request-Id") == first.Header.Get("X-Request-Id") {
			t.Errorf("%s: a hit says how old it is and which request it answers: %v", name, second.Header)
		}
	}
	st := h.srv.cacheStatus()
	if st.Hits != int64(len(config.CacheableOperations)) || st.Misses != int64(len(config.CacheableOperations)) || st.Entries != len(config.CacheableOperations) {
		t.Fatalf("%+v", st)
	}
}

// The GET form of an operation is answered by the same handler and kept on its own.
func TestTheRenderCacheKeepsWhatAGETAsksFor(t *testing.T) {
	h := cacheAPI(t, nil)
	site := newCountingSite(t)
	for _, name := range []string{"text", "content", "metadata", "screenshot", "pdf"} {
		page := site.URL + "/page?get=" + name
		path := "/api/v1/" + name + "?url=" + url.QueryEscape(page)
		first, firstBody := h.call("GET", path, nil)
		second, secondBody := h.call("GET", path, nil)
		if first.StatusCode != 200 || first.Header.Get("Surfmonkey-Cache") != "miss" || second.Header.Get("Surfmonkey-Cache") != "hit" || !bytes.Equal(firstBody, secondBody) {
			t.Errorf("GET %s: %d %q then %d %q (%d and %d bytes)", name, first.StatusCode, first.Header.Get("Surfmonkey-Cache"), second.StatusCode, second.Header.Get("Surfmonkey-Cache"), len(firstBody), len(secondBody))
		}
		if got := site.seen("/page?get=" + name); got != 1 {
			t.Errorf("GET %s: the page was opened %d times", name, got)
		}
	}
}

func TestTheRenderCacheIsOffUntilItIsSwitchedOn(t *testing.T) {
	h := startAPI(t)
	site := newCountingSite(t)
	for i := 1; i <= 2; i++ {
		resp, body := h.call("POST", "/api/v1/text", map[string]any{"url": site.URL + "/page"})
		if resp.StatusCode != 200 || resp.Header.Get("Surfmonkey-Cache") != "" || resp.Header.Get("Age") != "" {
			t.Fatalf("request %d: %d %v: %s", i, resp.StatusCode, resp.Header, body)
		}
	}
	if got := site.seen("/page"); got != 2 {
		t.Fatalf("the page was opened %d times, want 2", got)
	}
}

// What the client asks of the cache is honoured by the real thing: a fresh answer on request, and no answer kept.
func TestTheRenderCacheFollowsWhatTheClientAsksFor(t *testing.T) {
	h := cacheAPI(t, nil)
	site := newCountingSite(t)
	body := map[string]any{"url": site.URL + "/page", "selector": "h1"}
	ask := func(cc string) (string, string) {
		var resp *http.Response
		var data []byte
		if cc == "" {
			resp, data = h.call("POST", "/api/v1/text", body)
		} else {
			resp, data = h.call("POST", "/api/v1/text", body, "Cache-Control", cc)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("%q: %d: %s", cc, resp.StatusCode, data)
		}
		return resp.Header.Get("Surfmonkey-Cache"), string(data)
	}
	if got, data := ask(""); got != "miss" || !strings.Contains(data, "Render 1") {
		t.Fatalf("%q %s", got, data)
	}
	if got, data := ask("no-store"); got != "bypass" || !strings.Contains(data, "Render 2") {
		t.Fatalf("%q %s", got, data)
	}
	if got, data := ask(""); got != "hit" || !strings.Contains(data, "Render 1") {
		t.Fatalf("no-store replaced what was kept: %q %s", got, data)
	}
	if got, data := ask("no-cache"); got != "refresh" || !strings.Contains(data, "Render 3") {
		t.Fatalf("%q %s", got, data)
	}
	if got, data := ask("max-age=60"); got != "hit" || !strings.Contains(data, "Render 3") {
		t.Fatalf("a fresh answer was not what the client got afterwards: %q %s", got, data)
	}
	if got := site.seen("/page"); got != 3 {
		t.Fatalf("the page was opened %d times, want 3", got)
	}
}

// A request that does more than read a page is not kept, and a page that did not give a good answer is not either.
func TestTheRenderCacheKeepsOnlyGoodAnswersToPlainRequests(t *testing.T) {
	h := cacheAPI(t, nil)
	site := newCountingSite(t)
	cacheOf := func(body map[string]any) string {
		resp, data := h.call("POST", "/api/v1/text", body)
		if resp.StatusCode != 200 {
			t.Fatalf("%v: %d: %s", body, resp.StatusCode, data)
		}
		return resp.Header.Get("Surfmonkey-Cache")
	}

	// Steps can change the page, so what comes out of them is not what the next request would get.
	steps := map[string]any{"url": site.URL + "/page?steps", "actions": []map[string]any{{"type": "sleep", "ms": 10}}}
	if a, b := cacheOf(steps), cacheOf(steps); a != "bypass" || b != "bypass" || site.seen("/page?steps") != 2 {
		t.Fatalf("a request with steps: %q %q, %d visits", a, b, site.seen("/page?steps"))
	}

	// A page that answers with an error is looked at again until it does not.
	site.answerWith("/missing", 404)
	site.answerWith("/boom", 500)
	for _, path := range []string{"/missing", "/boom"} {
		page := map[string]any{"url": site.URL + path}
		if a, b := cacheOf(page), cacheOf(page); a != "miss" || b != "miss" || site.seen(path) != 2 {
			t.Fatalf("%s: %q %q, %d visits", path, a, b, site.seen(path))
		}
	}
	site.answerWith("/missing", 0)
	page := map[string]any{"url": site.URL + "/missing"}
	if a, b := cacheOf(page), cacheOf(page); a != "miss" || b != "hit" || site.seen("/missing") != 3 {
		t.Fatalf("once the page answers: %q %q, %d visits", a, b, site.seen("/missing"))
	}

	// A page that could not be loaded at all, when the request asks for the error page that the browser shows.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + ln.Addr().String() + "/"
	_ = ln.Close()
	failing := map[string]any{"url": dead, "failOnNetworkError": false}
	if a, b := cacheOf(failing), cacheOf(failing); a != "miss" || b != "miss" {
		t.Fatalf("a page that was not loaded: %q %q", a, b)
	}
	// And one that fails the request does not leave anything behind either.
	resp, _ := h.call("POST", "/api/v1/text", map[string]any{"url": dead})
	if resp.StatusCode < 400 || resp.Header.Get("Surfmonkey-Cache") != "" {
		t.Fatalf("%d, cache %q", resp.StatusCode, resp.Header.Get("Surfmonkey-Cache"))
	}
	if st := h.srv.cacheStatus(); st.Entries != 1 {
		t.Fatalf("%+v: only the answer of the page that loaded is kept", st)
	}
}

// Requests for one page that come together open it once, and all of them get the answer.
func TestTheRenderCacheOpensAPageOnceForRequestsThatComeTogether(t *testing.T) {
	h := cacheAPI(t, nil)
	site := newCountingSite(t)
	site.slow("/page", 600*time.Millisecond)
	const clients = 6
	var wg sync.WaitGroup
	results := make(chan string, clients)
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, data := h.call("POST", "/api/v1/text", map[string]any{"url": site.URL + "/page"})
			if resp.StatusCode != 200 || !strings.Contains(string(data), "Render 1") {
				results <- fmt.Sprintf("failed: %d %s", resp.StatusCode, data)
				return
			}
			results <- resp.Header.Get("Surfmonkey-Cache")
		}()
	}
	wg.Wait()
	close(results)
	counts := map[string]int{}
	for r := range results {
		counts[r]++
	}
	if counts["miss"] != 1 || counts["hit"] != clients-1 || site.seen("/page") != 1 {
		t.Fatalf("%v, %d visits", counts, site.seen("/page"))
	}
}

// A document too large to keep is still sent whole, as it is made.
func TestTheRenderCacheLetsALargeDocumentThrough(t *testing.T) {
	pics := noiseSite(t, 3)
	h := cacheAPI(t, func(c *config.Config) { c.Cache.MaxEntryBytes = 1 << 20 })
	small := newCountingSite(t)

	for i := 0; i < 2; i++ {
		resp, data := h.call("POST", "/api/v1/pdf", map[string]any{"url": pics.URL})
		if resp.StatusCode != 200 || resp.Header.Get("Surfmonkey-Cache") != "miss" {
			t.Fatalf("request %d: %d, cache %q", i+1, resp.StatusCode, resp.Header.Get("Surfmonkey-Cache"))
		}
		if !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.Contains(data[max(0, len(data)-64):], []byte("%%EOF")) || len(data) < 3<<20 {
			t.Fatalf("request %d: a document of %d bytes that is not whole", i+1, len(data))
		}
	}
	if st := h.srv.cacheStatus(); st.Entries != 0 || st.Misses != 2 {
		t.Fatalf("%+v", st)
	}
	// What fits is kept as before.
	for i, want := range []string{"miss", "hit"} {
		resp, _ := h.call("POST", "/api/v1/text", map[string]any{"url": small.URL + "/page"})
		if resp.Header.Get("Surfmonkey-Cache") != want {
			t.Fatalf("request %d: %q, want %q", i+1, resp.Header.Get("Surfmonkey-Cache"), want)
		}
	}
}

// What a batch or a job renders is its own request, and the cache is left alone by both.
func TestTheRenderCacheIsNotUsedByBatchesAndJobs(t *testing.T) {
	h := cacheAPI(t, nil)
	site := newCountingSite(t)
	page := site.URL + "/page"
	if resp, _ := h.call("POST", "/api/v1/text", map[string]any{"url": page}); resp.Header.Get("Surfmonkey-Cache") != "miss" {
		t.Fatal("the page was not kept")
	}
	out := h.json("POST", "/api/v1/batch", map[string]any{"operations": []map[string]any{
		{"id": "a", "type": "text", "request": map[string]any{"url": page}},
	}}, 200)
	if out["succeeded"] != float64(1) || site.seen("/page") != 2 {
		t.Fatalf("a batch of one request for a page that is kept: %d visits, want 2: %v", site.seen("/page"), out)
	}
	// A job renders the page on its own as well.
	job := h.json("POST", "/api/v1/jobs", map[string]any{"type": "text", "request": map[string]any{"url": page}}, 202)
	id, _ := job["id"].(string)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if st, _ := h.json("GET", "/api/v1/jobs/"+id, nil, 200)["status"].(string); st == "succeeded" || st == "failed" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if site.seen("/page") != 3 {
		t.Fatalf("a job for a page that is kept opened it %d times in all, want 3", site.seen("/page"))
	}
	if st := h.srv.cacheStatus(); st.Hits != 0 || st.Entries != 1 {
		t.Fatalf("%+v", st)
	}
}
