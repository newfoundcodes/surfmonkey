// Package rendercache keeps the answers to one-shot requests in memory for a while, so that a request that is
// the same as one answered a moment ago does not open the page again.
//
// The package knows nothing of HTTP requests: it holds entries under keys that its caller derives, bounds what
// it holds by count, by bytes and by age, and makes the requests that ask for the same key at the same time
// wait for one answer instead of making several. What makes two requests the same, which answers may be kept
// and who may be given one is decided by the caller (internal/api/rendercache.go).
//
// Bounds. An entry lives for the TTL counted from when it was stored; being used does not extend it, so a
// page that is asked for all day is rendered again every TTL and is never older than that. The entries
// that were used longest ago are dropped when the count or the bytes are over their limits. Limits can be
// changed while the cache is in use; the cache drops entries down to the new ones at once.
package rendercache

import (
	"container/list"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// entryOverhead is what an entry costs besides its body and headers: the item, the map slot, the list element
// and the slices. It keeps a cache of many tiny answers from being counted as free.
const entryOverhead = 320

// Limits bound what the cache holds.
type Limits struct {
	// TTL is how long an entry is given out, counted from when it was stored.
	TTL time.Duration
	// MaxEntries is the most entries held.
	MaxEntries int
	// MaxBytes is the most memory the entries may take together (bodies, headers, keys and overhead).
	MaxBytes int64
	// MaxEntryBytes is the largest entry that is stored; it is never more than MaxBytes.
	MaxEntryBytes int64
}

// Entry is one stored answer. What Acquire returns is shared: it must not be changed.
type Entry struct {
	// Status is the status of the answer.
	Status int
	// Header holds the headers that describe the body (the type, the file name), and nothing that belongs to the
	// request that produced it.
	Header http.Header
	// Body is the body of the answer.
	Body []byte
	// Operation is the operation that produced the answer, for the figures per operation and for purging.
	Operation string
	// Host is the host of the page that was asked for; empty for HTML sent in the request.
	Host string
	// Stored is when the entry was stored; the cache sets it.
	Stored time.Time
}

// size is what the entry counts for against MaxBytes, key included.
func (e *Entry) size(key string) int64 {
	n := int64(entryOverhead + len(key) + len(e.Body) + len(e.Operation) + len(e.Host))
	for name, vals := range e.Header {
		n += int64(len(name))
		for _, v := range vals {
			n += int64(len(v))
		}
	}
	return n
}

// Stats is what the cache holds and what became of what it held.
type Stats struct {
	Entries int
	Bytes   int64
	// Stored counts entries put into the cache since it was created.
	Stored int64
	// Expired counts entries that reached their TTL.
	Expired int64
	// Evicted counts entries dropped to stay inside the limits.
	Evicted int64
	// Purged counts entries removed on purpose (Purge, Clear).
	Purged int64
}

// OperationStats is what the cache holds for one operation.
type OperationStats struct {
	Operation string
	Entries   int
	Bytes     int64
	// Oldest is the age of the entry stored the longest ago.
	Oldest time.Duration
}

type item struct {
	key  string
	e    *Entry
	size int64
	elem *list.Element
}

// flight is the making of one entry: the request that makes it holds the Lead and the others wait for done.
type flight struct{ done chan struct{} }

// Cache holds the entries. It is safe for concurrent use.
type Cache struct {
	mu      sync.Mutex
	limits  Limits
	items   map[string]*item
	lru     *list.List // front: used most recently
	bytes   int64
	flights map[string]*flight
	now     func() time.Time
	stats   Stats
}

// New returns an empty cache with the given limits.
func New(l Limits) *Cache {
	return &Cache{limits: l, items: map[string]*item{}, lru: list.New(), flights: map[string]*flight{}, now: time.Now}
}

// SetClock replaces the clock the cache reads, for tests.
func (c *Cache) SetClock(now func() time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// Limits returns the limits in force.
func (c *Cache) Limits() Limits {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.limits
}

// EntryLimit is the size above which an entry is not stored: MaxEntryBytes, and never more than the cache
// holds in all. A caller that records an answer as it goes can stop at it.
func (c *Cache) EntryLimit() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entryLimit()
}

func (c *Cache) entryLimit() int64 {
	limit := c.limits.MaxEntryBytes
	if c.limits.MaxBytes < limit {
		limit = c.limits.MaxBytes
	}
	return limit
}

// SetLimits changes the limits and drops what no longer fits at once. A shorter TTL takes effect on the
// entries already held, and so does a longer one.
func (c *Cache) SetLimits(l Limits) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limits = l
	c.sweep(c.now())
	for c.over() {
		c.evictOldestUse()
	}
}

// Acquired is what Acquire returns: exactly one of Entry, Lead and Wait is set.
type Acquired struct {
	// Entry is a stored answer that is not older than the age that was asked for: the caller gives it out.
	Entry *Entry
	// Age is how long ago the entry was stored.
	Age time.Duration
	// Lead is returned when nothing usable is stored and nobody is making it: the caller makes the answer
	// and ends the lead with Store or Abandon.
	Lead *Lead
	// Wait is returned when somebody else is making the answer: it closes when they are done, and the caller
	// asks again.
	Wait <-chan struct{}
}

// Acquire looks key up. A stored answer older than maxAge (zero means any age within the TTL) is not given
// out; it stays until the answer that replaces it is stored, or it expires.
func (c *Cache) Acquire(key string, maxAge time.Duration) Acquired {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if it, ok := c.items[key]; ok {
		age := now.Sub(it.e.Stored)
		switch {
		case age >= c.limits.TTL:
			c.remove(it)
			c.stats.Expired++
		case maxAge > 0 && age > maxAge:
			// Too old for this request; the one it asks for will replace it.
		default:
			c.lru.MoveToFront(it.elem)
			return Acquired{Entry: it.e, Age: age}
		}
	}
	if f, ok := c.flights[key]; ok {
		return Acquired{Wait: f.done}
	}
	f := &flight{done: make(chan struct{})}
	c.flights[key] = f
	return Acquired{Lead: &Lead{c: c, key: key, f: f}}
}

// Lead is the right to make the entry of a key that nothing holds. Whoever holds it ends it with Store or
// Abandon, and ends it at all costs: the requests that wait for the key wait for that.
type Lead struct {
	c    *Cache
	key  string
	f    *flight
	done bool
}

// Store puts the answer in the cache, if it fits, and releases the requests that wait. It reports whether the
// answer was kept. Calling it or Abandon again does nothing.
func (l *Lead) Store(e *Entry) bool {
	l.c.mu.Lock()
	defer l.c.mu.Unlock()
	if l.done {
		return false
	}
	kept := l.c.put(l.key, e)
	l.release()
	return kept
}

// Abandon releases the requests that wait without storing anything: the answer was an error, or too large, or
// the request went away. A request that waited takes the lead and makes its own.
func (l *Lead) Abandon() {
	l.c.mu.Lock()
	defer l.c.mu.Unlock()
	if !l.done {
		l.release()
	}
}

// release ends the lead. The caller holds the lock.
func (l *Lead) release() {
	l.done = true
	if l.c.flights[l.key] == l.f {
		delete(l.c.flights, l.key)
	}
	close(l.f.done)
}

// Put stores an answer without having held the lead: a request that asked for a fresh one and made it. An
// entry under the key is replaced.
func (c *Cache) Put(key string, e *Entry) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.put(key, e)
}

// put stores e under key. The caller holds the lock.
func (c *Cache) put(key string, e *Entry) bool {
	size := e.size(key)
	if size > c.entryLimit() || c.limits.MaxEntries < 1 {
		return false
	}
	e.Stored = c.now()
	if old, ok := c.items[key]; ok {
		c.remove(old)
	}
	it := &item{key: key, e: e, size: size}
	it.elem = c.lru.PushFront(it)
	c.items[key] = it
	c.bytes += size
	c.stats.Stored++
	for c.over() {
		c.evictOldestUse()
	}
	return true
}

// over reports whether the cache holds more than its limits allow. The caller holds the lock.
func (c *Cache) over() bool {
	return len(c.items) > c.limits.MaxEntries || c.bytes > c.limits.MaxBytes
}

// evictOldestUse drops the entry used longest ago. The caller holds the lock.
func (c *Cache) evictOldestUse() {
	back := c.lru.Back()
	if back == nil {
		return
	}
	c.remove(back.Value.(*item))
	c.stats.Evicted++
}

// remove takes an item out. The caller holds the lock.
func (c *Cache) remove(it *item) {
	c.lru.Remove(it.elem)
	delete(c.items, it.key)
	c.bytes -= it.size
}

// Sweep drops the entries that reached their TTL and returns how many there were. Entries that are asked for
// after their TTL are dropped by the request, so a sweep is only what keeps memory from holding answers that
// nothing asks for.
func (c *Cache) Sweep() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sweep(c.now())
}

func (c *Cache) sweep(now time.Time) int {
	n := 0
	for el := c.lru.Back(); el != nil; {
		prev := el.Prev()
		it := el.Value.(*item)
		if now.Sub(it.e.Stored) >= c.limits.TTL {
			c.remove(it)
			c.stats.Expired++
			n++
		}
		el = prev
	}
	return n
}

// Purge removes the entries for which match returns true (every entry when match is nil) and returns how many
// there were. Requests that are making an entry are not affected: what they make is stored when they finish.
func (c *Cache) Purge(match func(*Entry) bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for el := c.lru.Back(); el != nil; {
		prev := el.Prev()
		it := el.Value.(*item)
		if match == nil || match(it.e) {
			c.remove(it)
			c.stats.Purged++
			n++
		}
		el = prev
	}
	return n
}

// Stats returns what the cache holds and what became of what it held.
func (c *Cache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stats
	s.Entries, s.Bytes = len(c.items), c.bytes
	return s
}

// ByOperation returns what the cache holds for each operation, in the order of the operations' names.
func (c *Cache) ByOperation() []OperationStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	byName := map[string]*OperationStats{}
	for _, it := range c.items {
		s, ok := byName[it.e.Operation]
		if !ok {
			s = &OperationStats{Operation: it.e.Operation}
			byName[it.e.Operation] = s
		}
		s.Entries++
		s.Bytes += it.size
		if age := now.Sub(it.e.Stored); age > s.Oldest {
			s.Oldest = age
		}
	}
	out := make([]OperationStats, 0, len(byName))
	for _, s := range byName {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b OperationStats) int { return strings.Compare(a.Operation, b.Operation) })
	return out
}
