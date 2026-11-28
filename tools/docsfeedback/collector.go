package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxBody is the most that a request may be: a vote with the longest comment is under a kilobyte.
const maxBody = 4096

// Config is how a collector behaves.
type Config struct {
	// Origins are the sites whose pages may send to it, as a browser writes an origin: https://surfmonkey.newfoundcodes.com.
	// A request from any other origin, or from none, is refused.
	Origins []string
	// IPHeader is the header in which a proxy in front of the collector puts the address of the client (the last of its
	// values is used, which is the one that the nearest proxy added). Empty means the address of the connection.
	IPHeader string
	// PerMinute is how many events one client may send in a minute; it may send a third of that at once.
	PerMinute int
	// Now is the clock, for the tests.
	Now func() time.Time
	// Logf is where it says what went wrong. It never says who sent anything.
	Logf func(format string, args ...any)
}

// Collector takes the votes and the searches that the documentation sends and keeps them in a Store.
//
// What it will not do is part of what it is: it keeps no address, no user agent and no time of day, it sets no cookie, it logs
// nothing about a request that was well made, and it keeps nothing from a request that says Do Not Track (DNT: 1) or Global
// Privacy Control (Sec-GPC: 1), whichever the browser sends. The page does not send either, so the header is a second lock.
type Collector struct {
	store   *Store
	origins []string
	ipHdr   string
	limit   *limiter
	now     func() time.Time
	logf    func(string, ...any)
}

// NewCollector makes a collector.
func NewCollector(store *Store, cfg Config) *Collector {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.PerMinute <= 0 {
		cfg.PerMinute = 30
	}
	return &Collector{
		store:   store,
		origins: slices.Clone(cfg.Origins),
		ipHdr:   cfg.IPHeader,
		limit:   newLimiter(cfg.PerMinute, cfg.Now),
		now:     cfg.Now,
		logf:    cfg.Logf,
	}
}

type feedbackIn struct {
	Page    string `json:"page"`
	Helpful *bool  `json:"helpful"`
	Lang    string `json:"lang"`
	Comment string `json:"comment"`
}

type searchIn struct {
	Query   string `json:"query"`
	Results *int   `json:"results"`
	Lang    string `json:"lang"`
}

// ServeHTTP routes a request.
func (c *Collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")

	switch r.URL.Path {
	case "/healthz":
		c.health(w, r)
	case "/v1/feedback", "/v1/search":
		c.event(w, r)
	default:
		problem(w, http.StatusNotFound, "there is nothing at this address")
	}
}

func (c *Collector) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		problem(w, http.StatusMethodNotAllowed, "use GET")
		return
	}
	if err := c.store.Ping(r.Context()); err != nil {
		problem(w, http.StatusServiceUnavailable, "the database does not answer")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, "ok\n")
}

func (c *Collector) allowed(origin string) bool {
	return origin != "" && slices.Contains(c.origins, origin)
}

// event takes one vote or one search, or answers the preflight of the browser that is about to send it.
func (c *Collector) event(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if !c.allowed(origin) {
		problem(w, http.StatusForbidden, "this origin may not send")
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Add("Vary", "Origin")

	if r.Method == http.MethodOptions {
		h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type")
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		h.Set("Allow", "POST, OPTIONS")
		problem(w, http.StatusMethodNotAllowed, "use POST")
		return
	}

	// A reader who has asked not to be tracked is answered as if it had worked, and nothing is kept.
	if r.Header.Get("DNT") == "1" || r.Header.Get("Sec-GPC") == "1" {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if ok, wait := c.limit.allow(c.client(r)); !ok {
		h.Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
		problem(w, http.StatusTooManyRequests, "too many requests; try again later")
		return
	}

	var err error
	if r.URL.Path == "/v1/feedback" {
		err = c.feedback(w, r)
	} else {
		err = c.search(w, r)
	}
	if err != nil {
		c.logf("could not keep an event: %v", err)
		problem(w, http.StatusInternalServerError, "it could not be kept")
		return
	}
}

// feedback keeps a vote. It answers by itself when the request is not one; it returns an error only when the store fails.
func (c *Collector) feedback(w http.ResponseWriter, r *http.Request) error {
	var in feedbackIn
	if !decode(w, r, &in) {
		return nil
	}
	page, ok := cleanPage(in.Page)
	if !ok {
		problem(w, http.StatusBadRequest, "page is the path of a page of the documentation")
		return nil
	}
	lang, ok := cleanLang(in.Lang)
	if !ok {
		problem(w, http.StatusBadRequest, "lang is a language tag such as en or es")
		return nil
	}
	if in.Helpful == nil {
		problem(w, http.StatusBadRequest, "helpful is true or false")
		return nil
	}
	comment, ok := cleanComment(in.Comment)
	if !ok {
		problem(w, http.StatusBadRequest, "comment is text of at most 500 characters")
		return nil
	}
	// A comment with an address of e-mail, a long number or a key in it is not kept; the vote is.
	if looksPrivate(comment) {
		comment = ""
	}
	if err := c.store.AddFeedback(context.WithoutCancel(r.Context()), day(c.now()), page, lang, *in.Helpful, comment); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// search keeps a search. A search that looks like something else (a key that was pasted into the box) is answered as kept and is not.
func (c *Collector) search(w http.ResponseWriter, r *http.Request) error {
	var in searchIn
	if !decode(w, r, &in) {
		return nil
	}
	lang, ok := cleanLang(in.Lang)
	if !ok {
		problem(w, http.StatusBadRequest, "lang is a language tag such as en or es")
		return nil
	}
	if in.Results == nil || *in.Results < 0 || *in.Results > 10000 {
		problem(w, http.StatusBadRequest, "results is how many results were shown, from 0 to 10000")
		return nil
	}
	query, ok := cleanQuery(in.Query)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if err := c.store.AddSearch(context.WithoutCancel(r.Context()), day(c.now()), query, lang, *in.Results); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// client is what the rate limit tells clients apart by, and goes no further than that.
func (c *Collector) client(r *http.Request) string {
	if c.ipHdr != "" {
		values := r.Header.Values(c.ipHdr)
		if len(values) > 0 {
			parts := strings.Split(values[len(values)-1], ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
				return last
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// decode reads the JSON body of a request into v, or answers that it is not what the endpoint takes and returns false.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		// One object and nothing after it.
		if _, more := dec.Token(); !errors.Is(more, io.EOF) {
			err = errors.New("something follows the object")
		}
	}
	if err != nil {
		if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
			problem(w, http.StatusRequestEntityTooLarge, "the request is larger than 4 KiB")
		} else {
			problem(w, http.StatusBadRequest, "the body is not the JSON object that this endpoint takes")
		}
		return false
	}
	return true
}

// problem answers with an error, as JSON.
func problem(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "error": message})
}
