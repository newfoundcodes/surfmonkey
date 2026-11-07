// Package ratelimit implements per-client token bucket rate limiting with a
// bounded number of tracked clients.
package ratelimit

import (
	"container/list"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter tracks one token bucket per client key.
type Limiter struct {
	rps        float64
	burst      int
	maxClients int

	mu      sync.Mutex
	clients map[string]*entry
	order   *list.List
	now     func() time.Time
}

type entry struct {
	key     string
	limiter *rate.Limiter
	seen    time.Time
	elem    *list.Element
}

// New creates a limiter allowing rps sustained requests with the given burst.
func New(rps float64, burst, maxClients int) *Limiter {
	if burst <= 0 {
		burst = 1
	}
	if maxClients <= 0 {
		maxClients = 10000
	}
	return &Limiter{rps: rps, burst: burst, maxClients: maxClients, clients: map[string]*entry{}, order: list.New(), now: time.Now}
}

// Allow reports whether the client may proceed and, when it may not, how long
// it should wait.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.clients[key]
	if !ok {
		e = &entry{key: key, limiter: rate.NewLimiter(rate.Limit(l.rps), l.burst)}
		e.elem = l.order.PushFront(e)
		l.clients[key] = e
		for len(l.clients) > l.maxClients {
			oldest := l.order.Back()
			if oldest == nil {
				break
			}
			old := oldest.Value.(*entry)
			l.order.Remove(oldest)
			delete(l.clients, old.key)
		}
	} else {
		l.order.MoveToFront(e.elem)
	}
	e.seen = l.now()
	r := e.limiter.ReserveN(e.seen, 1)
	if !r.OK() {
		return false, time.Second
	}
	delay := r.DelayFrom(e.seen)
	if delay > 0 {
		r.CancelAt(e.seen)
		return false, delay
	}
	return true, 0
}

// Len returns the number of tracked clients.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.clients)
}

// Prune removes clients idle for longer than maxIdle.
func (l *Limiter) Prune(maxIdle time.Duration) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := l.now().Add(-maxIdle)
	removed := 0
	for el := l.order.Back(); el != nil; {
		e := el.Value.(*entry)
		if !e.seen.Before(cutoff) {
			break
		}
		prev := el.Prev()
		l.order.Remove(el)
		delete(l.clients, e.key)
		removed++
		el = prev
	}
	return removed
}
