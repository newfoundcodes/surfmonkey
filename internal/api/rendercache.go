package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/rendercache"
)

// The render cache keeps the answer to a one-shot request for a while and gives it to the next request that is the
// same, so a page that is asked for again and again is opened once per TTL. It is off unless cache.enabled says
// otherwise, because what it hands out is what the page looked like when it was rendered.
//
// The cache sits in the route between the checks that every request passes (the key, the rate limit, the tenant's
// limits, the quota) and the wait for a browser slot, so a hit is counted and limited like any request and takes no
// slot. What goes in is only what is certain to be the same answer: see cacheRequest for what makes two requests
// the same and what makes a request ineligible, and cacheStore for what is kept.

// What the cache did with a request. The first three are the values of the Surfmonkey-Cache header together
// with "bypass".
const (
	cacheHit     = "hit"     // answered from a stored answer, without opening the page
	cacheMiss    = "miss"    // rendered, and kept for the next request
	cacheRefresh = "refresh" // rendered because the request asked for a fresh answer, and kept
	cacheBypass  = "bypass"  // rendered and not kept: the request is not one whose answer can be kept
)

// cacheHeader tells a request what the cache did with it.
const cacheHeader = "Surfmonkey-Cache"

// cacheMaxWaits is how many times a request waits for the render of the same request that another one has in
// progress, before it renders for itself: a render that keeps failing must not hold the others up for ever.
const cacheMaxWaits = 3

// cacheSweepEvery is how often entries that have expired are dropped, so that answers nobody asks for again do not
// hold memory. It is a variable for the tests.
var cacheSweepEvery = 30 * time.Second

// cachedHeaders are the headers of an answer that describe its body. They are stored with it and sent again; every
// other header of a response belongs to the request that it answers (its id, its timing, the node, the rate limit
// figures) and is written afresh.
var cachedHeaders = []string{
	"Content-Type", "Content-Disposition", "Vary", "X-Surfmonkey-Content-Type", "X-Surfmonkey-Final-URL",
	"X-Surfmonkey-Status", "X-Surfmonkey-Width", "X-Surfmonkey-Height", "X-Surfmonkey-Pages",
}

// cacheUnkeyed are the query parameters that carry a credential: whoever sends one is let in by the checks before
// the cache, and the answer is the same for all of them.
var cacheUnkeyed = []string{"api_key", "token"}

// renderCache is the cache of the server: the store, and the settings that say what goes into it. It always
// exists, so that a reload can switch it on and off; while it is off nothing reaches the store.
type renderCache struct {
	store *rendercache.Cache
	state atomic.Pointer[cacheState]

	// What requests found, by result, since the start.
	results [4]atomic.Int64
	// waiting counts the requests that wait for the render of the same request by another.
	waiting atomic.Int32

	janitor    sync.Once
	sweepEvery time.Duration
	stop       chan struct{}
	closed     sync.Once
}

// cacheState is the part of the configuration that decides what a request does. It is replaced as a whole, so a
// request sees one configuration and not a mixture of two.
type cacheState struct {
	enabled    bool
	operations map[string]bool
}

func newRenderCache(cfg config.CacheConfig) *renderCache {
	rc := &renderCache{store: rendercache.New(cacheLimits(cfg)), sweepEvery: cacheSweepEvery, stop: make(chan struct{})}
	rc.apply(cfg)
	return rc
}

func cacheLimits(cfg config.CacheConfig) rendercache.Limits {
	return rendercache.Limits{TTL: cfg.TTL.Std(), MaxEntries: cfg.MaxEntries, MaxBytes: cfg.MaxBytes, MaxEntryBytes: cfg.MaxEntryBytes}
}

// apply puts a configuration into force. What it no longer allows is dropped: all of it when the cache is
// switched off, the entries of the operations that are no longer listed otherwise.
func (rc *renderCache) apply(cfg config.CacheConfig) {
	next := &cacheState{enabled: cfg.Enabled, operations: make(map[string]bool, len(cfg.Operations))}
	for _, name := range cfg.Operations {
		next.operations[name] = true
	}
	rc.store.SetLimits(cacheLimits(cfg))
	rc.state.Store(next)
	if !next.enabled {
		rc.store.Purge(nil)
		return
	}
	rc.store.Purge(func(e *rendercache.Entry) bool { return !next.operations[e.Operation] })
	rc.janitor.Do(func() { go rc.sweep() })
}

func (rc *renderCache) sweep() {
	t := time.NewTicker(rc.sweepEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			rc.store.Sweep()
		case <-rc.stop:
			return
		}
	}
}

// Close stops the sweeper.
func (rc *renderCache) Close() error {
	rc.closed.Do(func() { close(rc.stop) })
	return nil
}

// purge removes what matches: everything when both filters are empty.
func (rc *renderCache) purge(operation, host string) int {
	return rc.store.Purge(func(e *rendercache.Entry) bool {
		return (operation == "" || e.Operation == operation) && (host == "" || e.Host == host)
	})
}

// allows reports whether answers to the operation are kept now.
func (rc *renderCache) allows(operation string) bool {
	st := rc.state.Load()
	return st != nil && st.enabled && st.operations[operation]
}

func resultIndex(result string) int {
	switch result {
	case cacheHit:
		return 0
	case cacheMiss:
		return 1
	case cacheRefresh:
		return 2
	}
	return 3
}

// count records what the cache did with a request.
func (s *Server) countCache(operation, result string) {
	s.rcache.results[resultIndex(result)].Add(1)
	if s.mCache != nil {
		s.mCache.Inc(operation, result)
	}
}

// cacheControl is what a request asks of the cache with its Cache-Control header.
type cacheControl struct {
	noStore bool          // neither look for an answer nor keep this one
	noCache bool          // do not use a stored answer; render one, and keep it
	maxAge  time.Duration // use a stored answer only if it is at most this old (zero: any age)
}

func parseCacheControl(v string) cacheControl {
	var cc cacheControl
	for _, part := range strings.Split(v, ",") {
		name, val, _ := strings.Cut(strings.ToLower(strings.TrimSpace(part)), "=")
		switch strings.TrimSpace(name) {
		case "no-store":
			cc.noStore = true
		case "no-cache":
			cc.noCache = true
		case "max-age":
			secs, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(val), `"`), 10, 64)
			switch {
			case err != nil || secs < 0:
			case secs == 0:
				cc.noCache = true
			default:
				cc.maxAge = time.Duration(min(secs, math.MaxInt32)) * time.Second
			}
		}
	}
	return cc
}

// cacheRequest is a request that the cache can serve and keep an answer for.
type cacheRequest struct {
	key       string
	operation string
	host      string // host of the page that is asked for, for purging by host
	url       string
	baseURL   string
}

// cacheProbe holds the fields of a request that decide whether its answer can be kept. It is decoded the way the
// handler decodes the request, with field names that match without regard to case, so that the two read a request
// in the same way.
type cacheProbe struct {
	URL       string            `json:"url"`
	HTML      string            `json:"html"`
	BaseURL   string            `json:"baseUrl"`
	Method    string            `json:"method"`
	Body      string            `json:"body"`
	SessionID string            `json:"sessionId"`
	PageID    string            `json:"pageId"`
	Actions   []json.RawMessage `json:"actions"`
	KeepPage  bool              `json:"keepPage"`
}

// keepable reports whether the answer to a request like this is the same whenever it is asked for, and the request
// has no effect that a stored answer would skip. A request that works inside a session or on a page of one, that
// runs steps (a click can submit a form), that sends a body or a method other than GET to the page, or that keeps
// its page open does more than ask for what a page shows.
func (p *cacheProbe) keepable() bool {
	switch {
	case p.URL == "" && p.HTML == "":
		return false // the handler refuses it
	case p.SessionID != "", p.PageID != "", p.KeepPage, len(p.Actions) > 0:
		return false
	case p.Method != "" && !strings.EqualFold(p.Method, http.MethodGet), p.Body != "":
		return false
	}
	return true
}

// probeQuery reads the same of a GET request, whose parameters are the fields of the request. The parameters that
// would make a request ineligible are looked for by name, with the case ignored as the handler does, and a request
// that carries one is not kept without looking at its value.
func probeQuery(q url.Values) (cacheProbe, bool) {
	var p cacheProbe
	for name, vals := range q {
		if len(vals) == 0 {
			continue
		}
		field, rest, _ := strings.Cut(strings.ToLower(name), ".")
		last := vals[len(vals)-1]
		switch field {
		case "method", "body", "bodybase64", "sessionid", "pageid", "keeppage", "actions":
			return p, false
		case "url":
			if rest == "" {
				p.URL = last
			}
		case "html":
			if rest == "" {
				p.HTML = last
			}
		case "baseurl":
			if rest == "" {
				p.BaseURL = last
			}
		}
	}
	return p, p.keepable()
}

// canonicalQuery writes the query parameters in one order, without the ones that carry credentials.
func canonicalQuery(q url.Values) string {
	kept := url.Values{}
	for name, vals := range q {
		if !slices.Contains(cacheUnkeyed, name) {
			kept[name] = vals
		}
	}
	return kept.Encode()
}

// canonicalJSON writes a JSON object with its keys in one order and its numbers as they were written, so that
// two bodies that say the same thing are the same bytes. It reports false for anything that is not one object.
func canonicalJSON(body []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return nil, false
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, false
	}
	out, err := json.Marshal(v)
	return out, err == nil
}

// canonicalHostLists writes the host restrictions of a caller in one order. Callers under different restrictions
// never share an answer: the browser that made it was held to the restrictions of the caller it was made for, and
// what it was allowed to load (a redirect, an image) went into the answer.
func canonicalHostLists(lists [][]string) string {
	var parts []string
	for _, l := range lists {
		if len(l) == 0 {
			continue
		}
		norm := make([]string, len(l))
		for i, h := range l {
			norm[i] = strings.ToLower(strings.TrimSpace(h))
		}
		slices.Sort(norm)
		parts = append(parts, strings.Join(norm, ","))
	}
	slices.Sort(parts)
	return strings.Join(parts, ";")
}

// cacheKey is what two requests have in common when the same answer serves both: the operation and how it was
// asked (method, parameters, the formats the caller accepts), the tenant, whose defaults fill in what the request
// leaves out, the host restrictions of the caller, and the body. Who the caller is does not matter beyond that:
// whoever passed the checks before the cache gets the answer that was made for the same request.
func (s *Server) cacheKey(c *Ctx, operation string, body []byte) string {
	h := sha256.New()
	field := func(name, value string) {
		_, _ = io.WriteString(h, name+":"+strconv.Itoa(len(value))+":"+value+"\n")
	}
	field("operation", operation)
	field("method", c.R.Method)
	field("query", canonicalQuery(c.R.URL.Query()))
	field("accept", strings.ToLower(strings.TrimSpace(c.R.Header.Get("Accept"))))
	if c.Tenant != nil {
		field("tenant", c.Tenant.Name)
	}
	field("hosts", canonicalHostLists(c.hostLists()))
	field("body", string(body))
	return hex.EncodeToString(h.Sum(nil))
}

// cacheRequest looks at a request and returns what the cache needs of it, or nil when the request is not one whose
// answer can be kept. The body is read and put back for the handler.
func (s *Server) cacheRequest(c *Ctx, operation string) (*cacheRequest, error) {
	var probe cacheProbe
	var body []byte
	switch c.R.Method {
	case http.MethodGet:
		var ok bool
		if probe, ok = probeQuery(c.R.URL.Query()); !ok {
			return nil, nil
		}
	case http.MethodPost:
		raw := []byte(nil)
		if c.R.Body != nil {
			var err error
			if raw, err = io.ReadAll(c.R.Body); err != nil {
				return nil, err
			}
			c.R.Body = io.NopCloser(bytes.NewReader(raw))
		}
		canonical, ok := canonicalJSON(raw)
		if !ok {
			return nil, nil
		}
		if err := json.Unmarshal(raw, &probe); err != nil || !probe.keepable() {
			// A body that does not read as a request is not kept, and the handler says what is wrong with it.
			return nil, nil //nolint:nilerr // the request is rendered as it would be without the cache
		}
		body = canonical
	default:
		return nil, nil
	}
	req := &cacheRequest{key: s.cacheKey(c, operation, body), operation: operation, url: probe.URL, baseURL: probe.BaseURL}
	if u, err := url.Parse(probe.URL); err == nil {
		req.host = strings.ToLower(u.Hostname())
	}
	return req, nil
}

// cacheableNavigation reports whether the page that was opened gave an answer worth keeping: it loaded, and the
// site did not answer with an error. A page that failed, or answered 404 or 503, is what the next request should
// look at again and not what it should be handed for five minutes.
func cacheableNavigation(nav *browser.NavigateResult) bool {
	return nav != nil && nav.ErrorText == "" && nav.Status < http.StatusBadRequest
}

// cached answers a request of a cacheable operation: from the cache when it can, by rendering otherwise. render
// does the work of the operation, including the wait for a browser slot.
func (s *Server) cached(c *Ctx, op openapi.Op, render func(*Ctx) error) error {
	rc := s.rcache
	if rc == nil || !rc.allows(op.Cacheable) {
		return render(c)
	}
	cc := parseCacheControl(c.R.Header.Get("Cache-Control"))
	if cc.noStore {
		return s.passThrough(c, op.Cacheable, render)
	}
	req, err := s.cacheRequest(c, op.Cacheable)
	if err != nil {
		return err
	}
	if req == nil {
		return s.passThrough(c, op.Cacheable, render)
	}
	if cc.noCache {
		return s.renderAndKeep(c, req, nil, cacheRefresh, render)
	}
	for waited := 0; ; waited++ {
		a := rc.store.Acquire(req.key, cc.maxAge)
		switch {
		case a.Entry != nil:
			return s.replay(c, req, a.Entry, a.Age)
		case a.Lead != nil:
			return s.renderAndKeep(c, req, a.Lead, cacheMiss, render)
		case waited >= cacheMaxWaits:
			return s.renderAndKeep(c, req, nil, cacheMiss, render)
		}
		if err := rc.wait(c, a.Wait); err != nil {
			return err
		}
	}
}

// wait holds a request until the render that it waits for is over, or the client gives up.
func (rc *renderCache) wait(c *Ctx, done <-chan struct{}) error {
	rc.waiting.Add(1)
	defer rc.waiting.Add(-1)
	select {
	case <-done:
		return nil
	case <-c.R.Context().Done():
		return c.R.Context().Err()
	}
}

// say records what became of a request in the cache: in the response, in the metrics and in the audit event, where
// an answer that came from the cache is told from one that was rendered.
func (s *Server) say(c *Ctx, operation, result string) {
	s.countCache(operation, result)
	c.W.Header().Set(cacheHeader, result)
	c.auditField("cache", result)
}

// passThrough renders a request that the cache is not used for.
func (s *Server) passThrough(c *Ctx, operation string, render func(*Ctx) error) error {
	s.say(c, operation, cacheBypass)
	return render(c)
}

// renderAndKeep renders a request and keeps the answer when it is a clean 200 that fits. lead is the right to make
// the entry of a key that nobody else is making (nil: the entry is put in, replacing what is there).
func (s *Server) renderAndKeep(c *Ctx, req *cacheRequest, lead *rendercache.Lead, result string, render func(*Ctx) error) error {
	rc := s.rcache
	if lead != nil {
		defer lead.Abandon() // wakes the requests that wait, whatever happens below, a panic included
	}
	s.say(c, req.operation, result)
	rec := &responseRecorder{ResponseWriter: c.W, limit: int(min(rc.store.EntryLimit(), math.MaxInt32))}
	c.W = rec
	err := render(c)
	c.W = rec.ResponseWriter
	if err != nil {
		if rec.status == 0 {
			// Nothing was sent: the error is written next, and it is not an answer that was kept or found.
			c.W.Header().Del(cacheHeader)
		}
		return err
	}
	if rec.over || rec.status != http.StatusOK || !cacheableNavigation(c.nav) || !rc.allows(req.operation) {
		return nil
	}
	header := http.Header{}
	for _, name := range cachedHeaders {
		values := rec.Header().Values(name)
		if name == "Vary" {
			values = withoutEncodingVary(values)
		}
		for _, v := range values {
			header.Add(name, v)
		}
	}
	if header.Get("Content-Type") == "" {
		return nil
	}
	e := &rendercache.Entry{Status: http.StatusOK, Header: header, Body: slices.Clone(rec.body.Bytes()), Operation: req.operation, Host: req.host}
	if lead != nil {
		lead.Store(e)
	} else {
		rc.store.Put(req.key, e)
	}
	return nil
}

// withoutEncodingVary takes Accept-Encoding out of the Vary headers of an answer. The compression of the response
// is decided for each request that is answered, by the writer that sends it, and it adds its own Vary when it
// compresses; the stored body is the one that was made before compression.
func withoutEncodingVary(values []string) []string {
	var out []string
	for _, v := range values {
		var keep []string
		for _, token := range strings.Split(v, ",") {
			if t := strings.TrimSpace(token); t != "" && !strings.EqualFold(t, "Accept-Encoding") {
				keep = append(keep, t)
			}
		}
		if len(keep) > 0 {
			out = append(out, strings.Join(keep, ", "))
		}
	}
	return out
}

// replay sends a stored answer. Before it does, the request is held to what a render would have checked before it
// opened the page: a stored answer is not a way around the URL policy, whether the policy changed since or the name
// now points somewhere else.
func (s *Server) replay(c *Ctx, req *cacheRequest, e *rendercache.Entry, age time.Duration) error {
	ctx := c.R.Context()
	c.target(req.url)
	if req.url != "" {
		if err := s.policy.Check(ctx, req.url); err != nil {
			return err
		}
	}
	if req.baseURL != "" {
		if err := s.policy.Check(ctx, req.baseURL); err != nil {
			return err
		}
	}
	s.say(c, req.operation, cacheHit)
	h := c.W.Header()
	for name, vals := range e.Header {
		h.Del(name)
		for _, v := range vals {
			h.Add(name, v)
		}
	}
	c.durationHeaders(h)
	h.Set("Age", strconv.FormatInt(int64(age/time.Second), 10))
	h.Set("Content-Length", strconv.Itoa(len(e.Body)))
	c.W.WriteHeader(e.Status)
	_, err := c.W.Write(e.Body)
	return err
}
