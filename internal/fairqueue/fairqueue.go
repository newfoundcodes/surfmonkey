// Package fairqueue hands out a fixed number of slots to competing clients
// in round-robin order, so one busy caller cannot starve the others while
// they wait for a browser.
//
// A request that arrives while nobody is waiting takes a free slot at once.
// When slots run out, waiters queue per client and freed slots are offered
// to clients in turn (each client's own waiters stay FIFO). An optional per
// client cap bounds how many slots a single client may hold at the same
// time; waiters of a capped client are skipped until it releases one.
package fairqueue

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"time"
)

// ErrTimeout is returned when no slot became available in time.
var ErrTimeout = errors.New("timed out waiting for a slot")

// Queue is a fair slot queue. The zero value is not usable; call New.
type Queue struct {
	mu           sync.Mutex
	capacity     int
	maxPerClient int
	caps         map[string]int // per-client overrides of maxPerClient
	inUse        int
	held         map[string]int
	waiters      map[string]*list.List
	ring         []string // clients with waiters, in round-robin order
	next         int
	waiting      int
}

type waiter struct {
	client  string
	ready   chan struct{}
	granted bool
}

// New creates a queue with capacity slots. maxPerClient caps the slots one
// client may hold simultaneously (0 means no cap).
func New(capacity, maxPerClient int) *Queue {
	if capacity <= 0 {
		capacity = 1
	}
	if maxPerClient < 0 {
		maxPerClient = 0
	}
	return &Queue{capacity: capacity, maxPerClient: maxPerClient, caps: map[string]int{}, held: map[string]int{}, waiters: map[string]*list.List{}}
}

// SetCap overrides the per-client cap for one client (0 removes the
// override, so the queue-wide maxPerClient applies again).
func (q *Queue) SetCap(client string, max int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if max <= 0 {
		delete(q.caps, client)
	} else {
		q.caps[client] = max
	}
	q.dispatch()
}

// CapFor returns the cap that applies to client (0 = none).
func (q *Queue) CapFor(client string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.capFor(client)
}

func (q *Queue) capFor(client string) int {
	if c, ok := q.caps[client]; ok {
		return c
	}
	return q.maxPerClient
}

// Capacity returns the number of slots.
func (q *Queue) Capacity() int { return q.capacity }

// InUse returns the slots currently held.
func (q *Queue) InUse() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.inUse
}

// Waiting returns the number of requests waiting for a slot.
func (q *Queue) Waiting() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.waiting
}

// Held returns how many slots client holds.
func (q *Queue) Held(client string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.held[client]
}

// Acquire obtains a slot for client, waiting at most timeout (or until ctx is
// done). The returned function releases the slot and must be called exactly
// once.
func (q *Queue) Acquire(ctx context.Context, client string, timeout time.Duration) (func(), error) {
	q.mu.Lock()
	if q.waiting == 0 && q.canGrant(client) {
		q.grant(client)
		q.mu.Unlock()
		return q.releaser(client), nil
	}
	w := &waiter{client: client, ready: make(chan struct{})}
	q.enqueue(w)
	q.mu.Unlock()

	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-w.ready:
		return q.releaser(client), nil
	case <-timer:
		if q.withdraw(w) {
			return nil, ErrTimeout
		}
		return q.releaser(client), nil
	case <-ctx.Done():
		if q.withdraw(w) {
			return nil, ctx.Err()
		}
		return q.releaser(client), nil
	}
}

// withdraw removes a waiter that gave up. It returns false when the waiter
// was granted a slot concurrently, in which case the caller owns that slot.
func (q *Queue) withdraw(w *waiter) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if w.granted {
		return false
	}
	l := q.waiters[w.client]
	if l != nil {
		for el := l.Front(); el != nil; el = el.Next() {
			if el.Value == w {
				l.Remove(el)
				q.waiting--
				break
			}
		}
		if l.Len() == 0 {
			q.dropClient(w.client)
		}
	}
	return true
}

func (q *Queue) releaser(client string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			q.inUse--
			if q.held[client] <= 1 {
				delete(q.held, client)
			} else {
				q.held[client]--
			}
			q.dispatch()
		})
	}
}

// canGrant reports whether client may take a slot now. Callers hold q.mu.
func (q *Queue) canGrant(client string) bool {
	if q.inUse >= q.capacity {
		return false
	}
	cap := q.capFor(client)
	return cap == 0 || q.held[client] < cap
}

func (q *Queue) grant(client string) {
	q.inUse++
	q.held[client]++
}

func (q *Queue) enqueue(w *waiter) {
	l := q.waiters[w.client]
	if l == nil {
		l = list.New()
		q.waiters[w.client] = l
		q.ring = append(q.ring, w.client)
	}
	l.PushBack(w)
	q.waiting++
}

func (q *Queue) dropClient(client string) {
	delete(q.waiters, client)
	for i, c := range q.ring {
		if c == client {
			q.ring = append(q.ring[:i], q.ring[i+1:]...)
			if q.next > i {
				q.next--
			}
			break
		}
	}
	if len(q.ring) == 0 {
		q.next = 0
	} else if q.next >= len(q.ring) {
		q.next = 0
	}
}

// dispatch hands free slots to waiting clients in round-robin order. Callers
// hold q.mu.
func (q *Queue) dispatch() {
	for q.inUse < q.capacity && len(q.ring) > 0 {
		granted := false
		// One full turn over the ring; stop when nobody eligible is left.
		for i := 0; i < len(q.ring) && !granted; i++ {
			idx := (q.next + i) % len(q.ring)
			client := q.ring[idx]
			if !q.canGrant(client) {
				continue
			}
			l := q.waiters[client]
			el := l.Front()
			if el == nil {
				continue
			}
			w := l.Remove(el).(*waiter)
			q.waiting--
			w.granted = true
			q.grant(client)
			close(w.ready)
			granted = true
			if l.Len() == 0 {
				q.dropClient(client)
				q.next = idx % max(len(q.ring), 1)
			} else {
				q.next = (idx + 1) % len(q.ring)
			}
		}
		if !granted {
			return
		}
	}
}
