package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const site = "https://docs.example.test"

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type harness struct {
	t     *testing.T
	c     *Collector
	store *Store
	clock *clock
	logs  []string
}

func newHarness(t *testing.T, mutate ...func(*Config)) *harness {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "feedback.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := &harness{t: t, store: store, clock: &clock{t: time.Date(2026, 11, 27, 23, 59, 30, 0, time.UTC)}}
	cfg := Config{Origins: []string{site, "http://127.0.0.1:4321"}, PerMinute: 30, Now: h.clock.now, Logf: func(f string, a ...any) { h.logs = append(h.logs, f) }}
	for _, m := range mutate {
		m(&cfg)
	}
	h.c = NewCollector(store, cfg)
	return h
}

// send makes a request to the collector. Headers are given as pairs.
func (h *harness) send(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "203.0.113.7:51000"
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.c.ServeHTTP(rec, req)
	return rec
}

// post sends an event from the site.
func (h *harness) post(path, body string, headers ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.send(http.MethodPost, path, body, append([]string{"Origin", site, "Content-Type", "application/json"}, headers...)...)
}

func (h *harness) rows() (feedback, searches int) {
	h.t.Helper()
	f, s, err := h.store.Count(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return f, s
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, want, rec.Body.String())
	}
}

func TestAVoteIsKeptWithTheDayAndNothingElse(t *testing.T) {
	h := newHarness(t)
	rec := h.post("/v1/feedback", `{"page":"/guides/pdf/","helpful":false,"lang":"es","comment":"The margins example is wrong."}`)
	wantStatus(t, rec, http.StatusNoContent)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != site {
		t.Errorf("Access-Control-Allow-Origin = %q, want the origin of the site", got)
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Error("the collector set a cookie")
	}

	var d, page, lang, comment string
	var helpful int
	if err := h.store.db.QueryRow(`SELECT day, page, lang, helpful, comment FROM feedback`).Scan(&d, &page, &lang, &helpful, &comment); err != nil {
		t.Fatal(err)
	}
	// 23:59:30 UTC on the 27th is the 27th: a day, and not a time.
	if d != "2026-11-27" || page != "/guides/pdf/" || lang != "es" || helpful != 0 || comment != "The margins example is wrong." {
		t.Errorf("kept %q %q %q %d %q", d, page, lang, helpful, comment)
	}
	// The day moves with the clock.
	h.clock.add(time.Minute)
	wantStatus(t, h.post("/v1/feedback", `{"page":"/","helpful":true}`), http.StatusNoContent)
	var next string
	if err := h.store.db.QueryRow(`SELECT day FROM feedback WHERE helpful = 1`).Scan(&next); err != nil || next != "2026-11-28" {
		t.Errorf("day = %q, %v; want 2026-11-28", next, err)
	}
}

func TestNothingThatIdentifiesAReaderHasAColumn(t *testing.T) {
	h := newHarness(t)
	rows, err := h.store.db.Query(`SELECT m.name, p.name FROM sqlite_master m, pragma_table_info(m.name) p WHERE m.type = 'table' ORDER BY 1, p.cid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string][]string{}
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			t.Fatal(err)
		}
		got[table] = append(got[table], column)
	}
	want := map[string]string{"feedback": "day page lang helpful comment", "searches": "day query lang results"}
	if len(got) != len(want) {
		t.Fatalf("tables = %v, want %d of them", got, len(want))
	}
	for table, columns := range want {
		if strings.Join(got[table], " ") != columns {
			t.Errorf("%s has the columns %v, want %s: anything else is something that could identify a reader", table, got[table], columns)
		}
	}
}

func TestASearchIsKept(t *testing.T) {
	h := newHarness(t)
	wantStatus(t, h.post("/v1/search", `{"query":"  PDF   margins ","results":0,"lang":"en"}`), http.StatusNoContent)
	var d, q, lang string
	var results int
	if err := h.store.db.QueryRow(`SELECT day, query, lang, results FROM searches`).Scan(&d, &q, &lang, &results); err != nil {
		t.Fatal(err)
	}
	if d != "2026-11-27" || q != "pdf margins" || lang != "en" || results != 0 {
		t.Errorf("kept %q %q %q %d", d, q, lang, results)
	}
}

func TestWhatLooksPrivateIsNotKept(t *testing.T) {
	h := newHarness(t)
	// A search that is a key or an address is answered as if it was kept, and is not.
	wantStatus(t, h.post("/v1/search", `{"query":"nathanne@nthnn.dev","results":0}`), http.StatusNoContent)
	wantStatus(t, h.post("/v1/search", `{"query":"abcdefghijklmnop0123456789","results":2}`), http.StatusNoContent)
	if _, s := h.rows(); s != 0 {
		t.Errorf("%d searches were kept, want none", s)
	}
	// A comment like that is dropped and the vote is kept.
	wantStatus(t, h.post("/v1/feedback", `{"page":"/guides/pdf/","helpful":false,"comment":"write to me at someone@example.com"}`), http.StatusNoContent)
	var comment string
	if err := h.store.db.QueryRow(`SELECT comment FROM feedback`).Scan(&comment); err != nil || comment != "" {
		t.Errorf("comment = %q, %v; want the vote without it", comment, err)
	}
}

func TestOnlyTheSiteMaySend(t *testing.T) {
	h := newHarness(t)
	for name, origin := range map[string][]string{
		"no origin":      nil,
		"another origin": {"Origin", "https://evil.example"},
		"null":           {"Origin", "null"},
		"a prefix":       {"Origin", site + ".evil.example"},
		"a path":         {"Origin", site + "/"},
	} {
		headers := append([]string{"Content-Type", "application/json"}, origin...)
		rec := h.send(http.MethodPost, "/v1/feedback", `{"page":"/","helpful":true}`, headers...)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", name, rec.Code)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: the answer allows an origin", name)
		}
	}
	if f, _ := h.rows(); f != 0 {
		t.Errorf("%d votes were kept from origins that may not send", f)
	}
	// Both of the configured origins may.
	wantStatus(t, h.send(http.MethodPost, "/v1/feedback", `{"page":"/","helpful":true}`, "Origin", "http://127.0.0.1:4321"), http.StatusNoContent)
}

func TestThePreflightOfTheBrowser(t *testing.T) {
	h := newHarness(t)
	rec := h.send(http.MethodOptions, "/v1/feedback", "", "Origin", site, "Access-Control-Request-Method", "POST", "Access-Control-Request-Headers", "content-type")
	wantStatus(t, rec, http.StatusNoContent)
	got := rec.Header()
	if got.Get("Access-Control-Allow-Origin") != site || got.Get("Access-Control-Allow-Methods") != "POST, OPTIONS" || got.Get("Access-Control-Allow-Headers") != "Content-Type" {
		t.Errorf("headers = %v", got)
	}
	if !strings.Contains(got.Get("Vary"), "Origin") {
		t.Error("the answer depends on the origin and does not say so")
	}
	if got.Get("Access-Control-Allow-Credentials") != "" {
		t.Error("credentials are allowed: nothing here takes any")
	}
	wantStatus(t, h.send(http.MethodOptions, "/v1/feedback", "", "Origin", "https://evil.example"), http.StatusForbidden)
}

func TestDoNotTrackAndGlobalPrivacyControlAreKept(t *testing.T) {
	h := newHarness(t)
	for _, header := range [][]string{{"DNT", "1"}, {"Sec-GPC", "1"}} {
		wantStatus(t, h.post("/v1/feedback", `{"page":"/","helpful":true}`, header...), http.StatusNoContent)
		wantStatus(t, h.post("/v1/search", `{"query":"pdf","results":1}`, header...), http.StatusNoContent)
	}
	if f, s := h.rows(); f != 0 || s != 0 {
		t.Errorf("kept %d votes and %d searches from readers who asked not to be tracked", f, s)
	}
	// "0" is a reader who has not asked.
	wantStatus(t, h.post("/v1/feedback", `{"page":"/","helpful":true}`, "DNT", "0", "Sec-GPC", "0"), http.StatusNoContent)
	if f, _ := h.rows(); f != 1 {
		t.Errorf("%d votes kept, want 1", f)
	}
}

func TestWhatIsNotAnEventIsRefused(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.PerMinute = 6000 }) // the limit is for another test
	long := `{"page":"/","helpful":true,"comment":"` + strings.Repeat("x", 5000) + `"}`
	cases := []struct {
		name, path, body string
		want             int
	}{
		{"not JSON", "/v1/feedback", `helpful`, 400},
		{"empty", "/v1/feedback", ``, 400},
		{"an array", "/v1/feedback", `[]`, 400},
		{"an unknown field", "/v1/feedback", `{"page":"/","helpful":true,"ip":"203.0.113.7"}`, 400},
		{"data after the object", "/v1/feedback", `{"page":"/","helpful":true}{"page":"/"}`, 400},
		{"no page", "/v1/feedback", `{"helpful":true}`, 400},
		{"a page with a query", "/v1/feedback", `{"page":"/?a=b","helpful":true}`, 400},
		{"no vote", "/v1/feedback", `{"page":"/"}`, 400},
		{"a vote that is not a boolean", "/v1/feedback", `{"page":"/","helpful":"yes"}`, 400},
		{"a language that is not one", "/v1/feedback", `{"page":"/","helpful":true,"lang":"English"}`, 400},
		{"a comment that is too long", "/v1/feedback", `{"page":"/","helpful":true,"comment":"` + strings.Repeat("x", 501) + `"}`, 400},
		{"a body that is too large", "/v1/feedback", long, 413},
		{"no result count", "/v1/search", `{"query":"pdf"}`, 400},
		{"a negative result count", "/v1/search", `{"query":"pdf","results":-1}`, 400},
		{"an absurd result count", "/v1/search", `{"query":"pdf","results":100000}`, 400},
		{"a search with a language that is not one", "/v1/search", `{"query":"pdf","results":1,"lang":"x y"}`, 400},
	}
	for _, tc := range cases {
		rec := h.post(tc.path, tc.body)
		if rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d (%s)", tc.name, rec.Code, tc.want, strings.TrimSpace(rec.Body.String()))
		}
		if tc.want >= 400 && !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s: the error is not JSON: %q", tc.name, rec.Header().Get("Content-Type"))
		}
	}
	if f, s := h.rows(); f != 0 || s != 0 {
		t.Errorf("kept %d votes and %d searches from requests that were refused", f, s)
	}
}

func TestOtherMethodsAndPaths(t *testing.T) {
	h := newHarness(t)
	rec := h.send(http.MethodGet, "/v1/feedback", "", "Origin", site)
	wantStatus(t, rec, http.StatusMethodNotAllowed)
	if rec.Header().Get("Allow") != "POST, OPTIONS" {
		t.Errorf("Allow = %q", rec.Header().Get("Allow"))
	}
	wantStatus(t, h.send(http.MethodGet, "/v1/nothing", ""), http.StatusNotFound)
	wantStatus(t, h.send(http.MethodGet, "/", ""), http.StatusNotFound)
	wantStatus(t, h.send(http.MethodGet, "/healthz", ""), http.StatusOK)
	wantStatus(t, h.send(http.MethodHead, "/healthz", ""), http.StatusOK)
	rec = h.send(http.MethodPost, "/healthz", "")
	wantStatus(t, rec, http.StatusMethodNotAllowed)
	// Every answer says what a browser should not do with it.
	for _, name := range []string{"Cache-Control", "X-Content-Type-Options", "Referrer-Policy", "Content-Security-Policy"} {
		if rec.Header().Get(name) == "" {
			t.Errorf("no %s", name)
		}
	}
}

func TestAClientThatSendsTooMuchWaits(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.PerMinute = 30 }) // a burst of 10, then one every two seconds
	ok := 0
	var limited *httptest.ResponseRecorder
	for range 20 {
		rec := h.post("/v1/search", `{"query":"pdf","results":1}`)
		if rec.Code == http.StatusNoContent {
			ok++
		} else {
			limited = rec
			break
		}
	}
	if ok != 10 || limited == nil || limited.Code != http.StatusTooManyRequests {
		t.Fatalf("%d events went through before the limit, then %v; want 10 and a 429", ok, limited)
	}
	if limited.Header().Get("Retry-After") != "3" {
		t.Errorf("Retry-After = %q, want 3 (two seconds, and a part of a second that is not there yet)", limited.Header().Get("Retry-After"))
	}
	// Another client is not held back by the first.
	rec := h.send(http.MethodPost, "/v1/search", `{"query":"pdf","results":1}`, "Origin", site)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("the same address was let through: %d", rec.Code)
	}
	h.c.limit.now = h.clock.now
	h.clock.add(3 * time.Second)
	wantStatus(t, h.post("/v1/search", `{"query":"pdf","results":1}`), http.StatusNoContent)
}

func TestTheLimitIsPerClientAndTheHeaderOfAProxyIsTheLastOfItsValues(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.PerMinute = 3; c.IPHeader = "X-Forwarded-For" })
	send := func(forwarded string) int {
		return h.post("/v1/search", `{"query":"pdf","results":1}`, "X-Forwarded-For", forwarded).Code
	}
	// A burst of one: the second event of a client is refused; the left-most value is whatever the client wrote, so it is ignored.
	if send("198.51.100.1, 10.0.0.1") != 204 || send("evil, 10.0.0.1") != 429 {
		t.Error("the value that the client wrote counted as its address")
	}
	if send("198.51.100.1, 10.0.0.2") != 204 {
		t.Error("another client behind the same proxy was held back")
	}
}

func TestTheTableOfClientsDoesNotGrowWithoutEnd(t *testing.T) {
	l := newLimiter(30, time.Now)
	l.maxKeys = 50
	for i := range 500 {
		l.allow(string(rune('a'+i%26)) + strings.Repeat("x", i))
		if len(l.buckets) > 50 {
			t.Fatalf("%d clients are remembered", len(l.buckets))
		}
	}
	// The salt is made at random and the key is not the address.
	for k := range l.buckets {
		if strings.Contains(string(k[:]), "xxxx") {
			t.Error("a key holds a part of an address")
		}
	}
	if newLimiter(30, time.Now).salt == l.salt {
		t.Error("two limiters have the same salt")
	}
}

func TestAFailingStoreIsAnErrorAndSaysNothingOfIt(t *testing.T) {
	h := newHarness(t)
	_ = h.store.Close()
	rec := h.post("/v1/feedback", `{"page":"/","helpful":true,"comment":"private words"}`)
	wantStatus(t, rec, http.StatusInternalServerError)
	if strings.Contains(rec.Body.String(), "sql") || strings.Contains(rec.Body.String(), "private words") {
		t.Errorf("the answer says more than it should: %s", rec.Body.String())
	}
	if len(h.logs) != 1 {
		t.Errorf("logs = %v, want the one line about the store", h.logs)
	}
	wantStatus(t, h.send(http.MethodGet, "/healthz", ""), http.StatusServiceUnavailable)
}

func TestTheAddressOfAClientIsNotInAnyLog(t *testing.T) {
	var lines []string
	h := newHarness(t, func(c *Config) { c.Logf = func(f string, a ...any) { lines = append(lines, f) } })
	h.post("/v1/feedback", `{"page":"/","helpful":true}`)
	h.post("/v1/feedback", `broken`)
	if len(lines) != 0 {
		t.Errorf("a request that was well made, or one that was not, was logged: %v", lines)
	}
}

func TestADatabaseFileIsPrivate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "feedback.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.AddFeedback(context.Background(), "2026-11-27", "/", "en", true, ""); err != nil {
		t.Fatal(err)
	}
	if mode := statMode(t, path); runtime.GOOS != "windows" && mode != "-rw-------" { // Windows has no permission bits
		t.Errorf("mode = %s, want -rw-------: what readers typed is for the operator alone", mode)
	}
}

func TestTheDefaultsOfACollector(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "feedback.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c := NewCollector(store, Config{Origins: []string{site}})
	if c.limit.burst != 10 {
		t.Errorf("a collector without a limit allows a burst of %v, want 10 (30 a minute)", c.limit.burst)
	}
	// The clock is the real one and nothing is logged to nowhere.
	req := httptest.NewRequest(http.MethodPost, "/v1/feedback", strings.NewReader(`{"page":"/","helpful":true}`))
	req.Header.Set("Origin", site)
	rec := httptest.NewRecorder()
	c.ServeHTTP(rec, req)
	wantStatus(t, rec, http.StatusNoContent)
	var d string
	if err := store.db.QueryRow(`SELECT day FROM feedback`).Scan(&d); err != nil || d != day(time.Now()) {
		t.Errorf("day = %q, %v; want today", d, err)
	}
}

func TestTheClientOfARequest(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.IPHeader = "X-Real-IP" })
	for name, tc := range map[string]struct {
		remote  string
		headers map[string][]string
		want    string
	}{
		"the connection":              {"203.0.113.7:51000", nil, "203.0.113.7"},
		"an address without a port":   {"203.0.113.7", nil, "203.0.113.7"},
		"a header":                    {"10.0.0.1:1", map[string][]string{"X-Real-Ip": {"198.51.100.9"}}, "198.51.100.9"},
		"the last of two headers":     {"10.0.0.1:1", map[string][]string{"X-Real-Ip": {"1.1.1.1", "198.51.100.9"}}, "198.51.100.9"},
		"the last of a list":          {"10.0.0.1:1", map[string][]string{"X-Real-Ip": {"1.1.1.1, 198.51.100.9 "}}, "198.51.100.9"},
		"a header with nothing in it": {"10.0.0.1:1", map[string][]string{"X-Real-Ip": {" , "}}, "10.0.0.1"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/feedback", nil)
		req.RemoteAddr = tc.remote
		req.Header = http.Header(tc.headers)
		if tc.headers == nil {
			req.Header = http.Header{}
		}
		if got := h.c.client(req); got != tc.want {
			t.Errorf("%s: client = %q, want %q", name, got, tc.want)
		}
	}
}
