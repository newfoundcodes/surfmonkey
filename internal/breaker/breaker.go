// Package breaker short-circuits navigations to hosts that keep failing. It
// keeps a sliding window of outcomes per host; when enough navigations in
// the window failed, the host is opened and further navigations are refused
// at once for a cooling period that doubles each time the host trips again.
// After the cooldown a few probe navigations are let through (half-open):
// one success closes the circuit, one failure opens it again.
package breaker

import (
	"errors"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

// State of one host's circuit.
type State string

const (
	Closed   State = "closed"
	Open     State = "open"
	HalfOpen State = "half-open"
)

// Config tunes the breaker; zero values take the defaults in New.
type Config struct {
	Window            time.Duration // sliding window of outcomes (60s)
	MinRequests       int           // navigations in the window before a host can trip (20)
	FailureRatio      float64       // share of failures that trips the host (0.75)
	Cooldown          time.Duration // first open period (30s)
	MaxCooldown       time.Duration // cap for the doubling cooldown (10m)
	HalfOpenProbes    int           // navigations allowed through while half-open (1)
	CountServerErrors bool          // HTTP 5xx documents count as failures
	MaxHosts          int           // hosts tracked at once (10000)
	Exempt            []string      // host patterns never short-circuited (*.example.com)
}

const buckets = 12

// Breaker is safe for concurrent use.
type Breaker struct {
	cfg Config
	now func() time.Time

	mu    sync.Mutex
	hosts map[string]*host

	trips  int64
	shorts int64
}

type host struct {
	name        string
	state       State
	counts      [buckets]bucket
	cursor      int // bucket of the current slot
	slot        int64
	openedAt    time.Time
	until       time.Time
	opens       int // consecutive trips, drives the backoff
	totalTrips  int
	probes      int // in-flight half-open probes
	lastFailure string
	lastFailAt  time.Time
	lastSeen    time.Time
	manual      bool
}

type bucket struct{ requests, failures int }

// New builds a breaker. now may be nil (time.Now).
func New(cfg Config, now func() time.Time) *Breaker {
	if cfg.Window <= 0 {
		cfg.Window = time.Minute
	}
	if cfg.MinRequests <= 0 {
		cfg.MinRequests = 20
	}
	if cfg.FailureRatio <= 0 || cfg.FailureRatio > 1 {
		cfg.FailureRatio = 0.75
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = 30 * time.Second
	}
	if cfg.MaxCooldown < cfg.Cooldown {
		cfg.MaxCooldown = 10 * time.Minute
		if cfg.MaxCooldown < cfg.Cooldown {
			cfg.MaxCooldown = cfg.Cooldown
		}
	}
	if cfg.HalfOpenProbes <= 0 {
		cfg.HalfOpenProbes = 1
	}
	if cfg.MaxHosts <= 0 {
		cfg.MaxHosts = 10000
	}
	if now == nil {
		now = time.Now
	}
	return &Breaker{cfg: cfg, now: now, hosts: map[string]*host{}}
}

// Config returns the effective settings.
func (b *Breaker) Config() Config { return b.cfg }

// OpenError is returned by Allow while a host is short-circuited.
type OpenError struct {
	Host       string
	RetryAfter time.Duration
	Since      time.Time
	Trips      int
	Manual     bool
	LastReason string
}

func (e *OpenError) Error() string {
	why := "after repeated failures"
	if e.Manual {
		why = "by an administrator"
	}
	return "navigations to " + e.Host + " are short-circuited " + why + "; retry in " + e.RetryAfter.Round(time.Second).String()
}

// Exempt reports whether a host is never short-circuited.
func (b *Breaker) Exempt(name string) bool {
	name = normalise(name)
	for _, pat := range b.cfg.Exempt {
		if matchHost(strings.ToLower(pat), name) {
			return true
		}
	}
	return false
}

func matchHost(pattern, name string) bool {
	if pattern == name || pattern == "*" {
		return true
	}
	if rest, ok := strings.CutPrefix(pattern, "*."); ok {
		return name == rest || strings.HasSuffix(name, "."+rest)
	}
	return false
}

func normalise(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if h, port, err := net.SplitHostPort(name); err == nil {
		if port == "80" || port == "443" || port == "" {
			return h
		}
		return net.JoinHostPort(h, port)
	}
	return strings.Trim(name, "[]")
}

// Allow decides whether a navigation to the host may start. It returns an
// *OpenError while the host is short-circuited.
func (b *Breaker) Allow(name string) error {
	if b.Exempt(name) {
		return nil
	}
	name = normalise(name)
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.hosts[name]
	if h == nil {
		return nil
	}
	h.lastSeen = now
	switch h.state {
	case Open:
		if now.Before(h.until) {
			b.shorts++
			return &OpenError{Host: name, RetryAfter: h.until.Sub(now), Since: h.openedAt, Trips: h.totalTrips, Manual: h.manual, LastReason: h.lastFailure}
		}
		h.state = HalfOpen
		h.manual = false
		h.probes = 1
		return nil
	case HalfOpen:
		if h.probes >= b.cfg.HalfOpenProbes {
			b.shorts++
			return &OpenError{Host: name, RetryAfter: time.Second, Since: h.openedAt, Trips: h.totalTrips, LastReason: h.lastFailure}
		}
		h.probes++
		return nil
	}
	return nil
}

// Record reports the outcome of a navigation that Allow let through.
// reason describes a failure ("timeout", "net::ERR_CONNECTION_REFUSED",
// "http 503"); it is empty on success.
func (b *Breaker) Record(name string, failed bool, reason string) {
	if b.Exempt(name) {
		return
	}
	if failed && !b.cfg.CountServerErrors && strings.HasPrefix(reason, "http ") {
		failed = false
	}
	name = normalise(name)
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.hosts[name]
	if h == nil {
		if !failed && len(b.hosts) >= b.cfg.MaxHosts {
			return // nothing to remember about a healthy host
		}
		if len(b.hosts) >= b.cfg.MaxHosts {
			b.evict()
		}
		h = &host{name: name, state: Closed}
		b.hosts[name] = h
	}
	h.lastSeen = now
	if failed {
		h.lastFailure, h.lastFailAt = reason, now
	}
	switch h.state {
	case HalfOpen:
		if h.probes > 0 {
			h.probes--
		}
		if failed {
			b.trip(h, now)
			return
		}
		// A probe succeeded: close and start afresh.
		h.state = Closed
		h.opens = 0
		h.counts = [buckets]bucket{}
		b.advance(h, now)
		h.counts[h.cursor].requests++
		return
	case Open:
		// Outcome of a navigation that started before the trip.
		return
	}
	b.advance(h, now)
	h.counts[h.cursor].requests++
	if failed {
		h.counts[h.cursor].failures++
	}
	req, fail := h.totals()
	if req >= b.cfg.MinRequests && float64(fail)/float64(req) >= b.cfg.FailureRatio {
		b.trip(h, now)
	}
}

func (b *Breaker) trip(h *host, now time.Time) {
	cool := b.cfg.Cooldown << uint(min(h.opens, 20))
	if cool > b.cfg.MaxCooldown || cool <= 0 {
		cool = b.cfg.MaxCooldown
	}
	h.state = Open
	h.openedAt = now
	h.until = now.Add(cool)
	h.opens++
	h.totalTrips++
	h.probes = 0
	h.manual = false
	b.trips++
}

// advance moves the bucket cursor to the slot of now, clearing the buckets
// skipped since the last outcome.
func (b *Breaker) advance(h *host, now time.Time) {
	slotLen := b.cfg.Window / buckets
	slot := now.UnixNano() / int64(slotLen)
	if h.slot == 0 {
		h.slot = slot
		h.cursor = int(slot % buckets)
		return
	}
	if slot == h.slot {
		return
	}
	steps := slot - h.slot
	if steps >= buckets {
		h.counts = [buckets]bucket{}
	} else {
		for i := int64(1); i <= steps; i++ {
			h.counts[int((h.slot+i)%buckets)] = bucket{}
		}
	}
	h.slot = slot
	h.cursor = int(slot % buckets)
}

func (h *host) totals() (requests, failures int) {
	for _, c := range h.counts {
		requests += c.requests
		failures += c.failures
	}
	return requests, failures
}

func (b *Breaker) evict() {
	var oldest *host
	for _, h := range b.hosts {
		if h.state != Closed {
			continue
		}
		if oldest == nil || h.lastSeen.Before(oldest.lastSeen) {
			oldest = h
		}
	}
	if oldest == nil {
		for _, h := range b.hosts {
			if oldest == nil || h.lastSeen.Before(oldest.lastSeen) {
				oldest = h
			}
		}
	}
	if oldest != nil {
		delete(b.hosts, oldest.name)
	}
}

// HostStatus is the JSON view of one host.
type HostStatus struct {
	Host        string     `json:"host" doc:"Host name (with port unless 80/443)."`
	State       State      `json:"state" doc:"closed, open or half-open."`
	Requests    int        `json:"requests" doc:"Navigations in the current window."`
	Failures    int        `json:"failures" doc:"Failed navigations in the current window."`
	FailureRate float64    `json:"failureRate" doc:"failures / requests."`
	Trips       int        `json:"trips" doc:"How often the host has been opened since it was first seen."`
	OpenedAt    *time.Time `json:"openedAt,omitempty" doc:"When the circuit last opened."`
	Until       *time.Time `json:"until,omitempty" doc:"When probes are let through again (open) or the current open period ends."`
	LastFailure string     `json:"lastFailure,omitempty" doc:"Reason of the latest failure."`
	LastFailAt  *time.Time `json:"lastFailureAt,omitempty" doc:"When it happened."`
	Manual      bool       `json:"manual,omitempty" doc:"Opened by an administrator."`
	Exempt      bool       `json:"exempt,omitempty" doc:"Matched limits.breaker.exemptHosts; never short-circuited."`
}

// Status reports one host (zero values when unknown).
func (b *Breaker) Status(name string) HostStatus {
	name = normalise(name)
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.hosts[name]
	if h == nil {
		return HostStatus{Host: name, State: Closed, Exempt: b.Exempt(name)}
	}
	return b.status(h)
}

func (b *Breaker) status(h *host) HostStatus {
	now := b.now()
	st := HostStatus{Host: h.name, State: h.state, Trips: h.totalTrips, LastFailure: h.lastFailure, Manual: h.manual}
	if h.state == Closed {
		b.advance(h, now)
	}
	st.Requests, st.Failures = h.totals()
	if st.Requests > 0 {
		st.FailureRate = float64(st.Failures) / float64(st.Requests)
	}
	if h.state == Open && !now.Before(h.until) {
		st.State = HalfOpen
	}
	if !h.openedAt.IsZero() {
		t := h.openedAt
		st.OpenedAt = &t
	}
	if h.state != Closed {
		t := h.until
		st.Until = &t
	}
	if !h.lastFailAt.IsZero() {
		t := h.lastFailAt
		st.LastFailAt = &t
	}
	return st
}

// Hosts lists every tracked host, open ones first, then by name.
func (b *Breaker) Hosts() []HostStatus {
	b.mu.Lock()
	out := make([]HostStatus, 0, len(b.hosts))
	for _, h := range b.hosts {
		out = append(out, b.status(h))
	}
	b.mu.Unlock()
	rank := func(s State) int {
		switch s {
		case Open:
			return 0
		case HalfOpen:
			return 1
		}
		return 2
	}
	sort.Slice(out, func(i, j int) bool {
		if rank(out[i].State) != rank(out[j].State) {
			return rank(out[i].State) < rank(out[j].State)
		}
		return out[i].Host < out[j].Host
	})
	return out
}

// OpenCount reports how many hosts are currently short-circuited.
func (b *Breaker) OpenCount() int {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, h := range b.hosts {
		if h.state == Open && now.Before(h.until) {
			n++
		}
	}
	return n
}

// Counters reports the lifetime number of trips and short-circuited
// navigations.
func (b *Breaker) Counters() (trips, shortCircuits int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.trips, b.shorts
}

// Reset closes a host's circuit and forgets its history; it reports whether
// the host was known.
func (b *Breaker) Reset(name string) bool {
	name = normalise(name)
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.hosts[name]
	delete(b.hosts, name)
	return ok
}

// ResetAll forgets every host.
func (b *Breaker) ResetAll() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.hosts)
	b.hosts = map[string]*host{}
	return n
}

// ErrExempt is returned by Trip for exempt hosts.
var ErrExempt = errors.New("host is exempt from the circuit breaker")

// Trip opens a host by hand for d (the configured cooldown when zero).
func (b *Breaker) Trip(name string, d time.Duration) (HostStatus, error) {
	if b.Exempt(name) {
		return HostStatus{}, ErrExempt
	}
	name = normalise(name)
	if d <= 0 {
		d = b.cfg.Cooldown
	}
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.hosts[name]
	if h == nil {
		if len(b.hosts) >= b.cfg.MaxHosts {
			b.evict()
		}
		h = &host{name: name}
		b.hosts[name] = h
	}
	h.state = Open
	h.openedAt = now
	h.until = now.Add(d)
	h.totalTrips++
	h.manual = true
	h.probes = 0
	h.lastSeen = now
	b.trips++
	return b.status(h), nil
}
