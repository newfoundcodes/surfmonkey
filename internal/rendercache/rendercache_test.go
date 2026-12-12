package rendercache

import (
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// clock is a time the tests move by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newCache(t *testing.T, l Limits) (*Cache, *clock) {
	t.Helper()
	if l.TTL == 0 {
		l.TTL = time.Minute
	}
	if l.MaxEntries == 0 {
		l.MaxEntries = 100
	}
	if l.MaxBytes == 0 {
		l.MaxBytes = 1 << 20
	}
	if l.MaxEntryBytes == 0 {
		l.MaxEntryBytes = 1 << 20
	}
	c := New(l)
	clk := &clock{t: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	c.SetClock(clk.now)
	return c, clk
}

func entry(op string, body string) *Entry {
	return &Entry{Status: 200, Header: http.Header{"Content-Type": {"text/plain"}}, Body: []byte(body), Operation: op, Host: "example.com"}
}

// lead returns the lead of a key that must be free, and stores e through it.
func fill(t *testing.T, c *Cache, key string, e *Entry) {
	t.Helper()
	a := c.Acquire(key, 0)
	if a.Lead == nil {
		t.Fatalf("%s: no lead: %+v", key, a)
	}
	if !a.Lead.Store(e) {
		t.Fatalf("%s: not stored", key)
	}
}

func hit(c *Cache, key string) bool {
	a := c.Acquire(key, 0)
	if a.Lead != nil {
		a.Lead.Abandon()
	}
	return a.Entry != nil
}

// invariants checks what the cache keeps by hand against what it holds.
func invariants(t *testing.T, c *Cache) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var sum int64
	for key, it := range c.items {
		if it.key != key || it.elem.Value.(*item) != it {
			t.Fatalf("item %q is not linked to its place in the list", key)
		}
		sum += it.e.size(key)
		if it.size != it.e.size(key) {
			t.Fatalf("item %q counts %d, is %d", key, it.size, it.e.size(key))
		}
	}
	if sum != c.bytes {
		t.Fatalf("bytes: held %d, counted %d", sum, c.bytes)
	}
	if c.lru.Len() != len(c.items) {
		t.Fatalf("list has %d, map has %d", c.lru.Len(), len(c.items))
	}
}

func waitClosed(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("a request that waits was never released")
	}
}

func TestStoredAnswerIsGivenOutWithItsAge(t *testing.T) {
	c, clk := newCache(t, Limits{})
	a := c.Acquire("k", 0)
	if a.Lead == nil || a.Entry != nil || a.Wait != nil {
		t.Fatalf("an empty cache must hand out the lead: %+v", a)
	}
	if !a.Lead.Store(entry("screenshot", "png")) {
		t.Fatal("not stored")
	}
	clk.advance(7 * time.Second)
	got := c.Acquire("k", 0)
	if got.Entry == nil || string(got.Entry.Body) != "png" || got.Age != 7*time.Second || got.Entry.Stored.IsZero() {
		t.Fatalf("%+v", got)
	}
	if got.Entry.Operation != "screenshot" || got.Entry.Status != 200 {
		t.Fatalf("%+v", got.Entry)
	}
}

// An entry is given out for the TTL after it was stored, whatever is done with it in between: a page that is
// asked for all day is rendered again every TTL.
func TestTTLCountsFromStoringAndUseDoesNotExtendIt(t *testing.T) {
	c, clk := newCache(t, Limits{TTL: 10 * time.Second})
	fill(t, c, "k", entry("pdf", "x"))
	clk.advance(6 * time.Second)
	if !hit(c, "k") {
		t.Fatal("not given out at 6s")
	}
	clk.advance(3*time.Second + 900*time.Millisecond)
	if !hit(c, "k") {
		t.Fatal("not given out at 9.9s, though it was used at 6s")
	}
	clk.advance(100 * time.Millisecond)
	if hit(c, "k") {
		t.Fatal("given out at 10s: use must not extend the life of an entry")
	}
	if s := c.Stats(); s.Expired != 1 || s.Entries != 0 || s.Bytes != 0 {
		t.Fatalf("%+v", s)
	}
	invariants(t, c)
}

func TestARequestCanAskForAFresherAnswer(t *testing.T) {
	c, clk := newCache(t, Limits{})
	fill(t, c, "k", entry("pdf", "old"))
	clk.advance(30 * time.Second)

	a := c.Acquire("k", 10*time.Second)
	if a.Entry != nil || a.Lead == nil {
		t.Fatalf("an answer 30s old was given to a request that takes 10s: %+v", a)
	}
	// Other requests still see the old one until the new one is stored.
	if got := c.Acquire("k", 0); got.Entry == nil || string(got.Entry.Body) != "old" {
		t.Fatalf("the old answer went away before its replacement: %+v", got)
	}
	a.Lead.Store(entry("pdf", "new"))
	got := c.Acquire("k", 10*time.Second)
	if got.Entry == nil || string(got.Entry.Body) != "new" || got.Age != 0 {
		t.Fatalf("%+v", got)
	}
	invariants(t, c)
}

func TestTheEntryUsedLongestAgoGoesFirst(t *testing.T) {
	c, _ := newCache(t, Limits{MaxEntries: 3})
	for _, k := range []string{"a", "b", "c"} {
		fill(t, c, k, entry("pdf", k))
	}
	if !hit(c, "a") { // a is now the most recently used; b the least
		t.Fatal("a missing")
	}
	fill(t, c, "d", entry("pdf", "d"))
	for k, want := range map[string]bool{"a": true, "b": false, "c": true, "d": true} {
		if got := hit(c, k); got != want {
			t.Errorf("%s: held %v, want %v", k, got, want)
		}
	}
	if s := c.Stats(); s.Entries != 3 || s.Evicted != 1 {
		t.Fatalf("%+v", s)
	}
	invariants(t, c)
}

func TestBytesAreBounded(t *testing.T) {
	body := strings.Repeat("x", 1000)
	size := entry("pdf", body).size("k0")
	c, _ := newCache(t, Limits{MaxBytes: 3*size + size/2, MaxEntryBytes: 3 * size})
	for i := 0; i < 10; i++ {
		fill(t, c, fmt.Sprintf("k%d", i), entry("pdf", body))
		if s := c.Stats(); s.Bytes > 3*size+size/2 {
			t.Fatalf("after %d entries the cache holds %d bytes of %d", i+1, s.Bytes, 3*size+size/2)
		}
	}
	if s := c.Stats(); s.Entries != 3 || s.Evicted != 7 {
		t.Fatalf("%+v", s)
	}
	for i := 0; i < 7; i++ {
		if hit(c, fmt.Sprintf("k%d", i)) {
			t.Errorf("k%d should have gone", i)
		}
	}
	for i := 7; i < 10; i++ {
		if !hit(c, fmt.Sprintf("k%d", i)) {
			t.Errorf("k%d should be held", i)
		}
	}
	invariants(t, c)
	c.Purge(nil)
	if s := c.Stats(); s.Bytes != 0 || s.Entries != 0 {
		t.Fatalf("an empty cache holds %+v", s)
	}
}

func TestAnAnswerThatIsTooLargeIsNotStoredAndNobodyWaitsForIt(t *testing.T) {
	c, _ := newCache(t, Limits{MaxEntryBytes: 2000, MaxBytes: 1 << 20})
	lead := c.Acquire("big", 0).Lead
	waiter := c.Acquire("big", 0)
	if waiter.Wait == nil {
		t.Fatalf("%+v", waiter)
	}
	if lead.Store(entry("pdf", strings.Repeat("x", 5000))) {
		t.Fatal("an entry over maxEntryBytes was kept")
	}
	waitClosed(t, waiter.Wait)
	if a := c.Acquire("big", 0); a.Lead == nil {
		t.Fatalf("the key must be free again: %+v", a)
	}
	if c.Stats().Entries != 0 {
		t.Fatal("something was stored")
	}

	// The cache itself is the other bound: an entry is never larger than all of it.
	small, _ := newCache(t, Limits{MaxEntryBytes: 1 << 30, MaxBytes: 1000})
	if got := small.EntryLimit(); got != 1000 {
		t.Fatalf("EntryLimit = %d, want maxBytes when maxEntryBytes is larger", got)
	}
	if small.Put("k", entry("pdf", strings.Repeat("x", 2000))) {
		t.Fatal("an entry larger than the whole cache was kept")
	}
}

func TestChangingTheLimitsDropsWhatNoLongerFits(t *testing.T) {
	c, clk := newCache(t, Limits{TTL: time.Hour, MaxEntries: 10})
	for i := 0; i < 6; i++ {
		fill(t, c, fmt.Sprintf("k%d", i), entry("pdf", "x"))
		clk.advance(time.Minute)
	}
	c.SetLimits(Limits{TTL: time.Hour, MaxEntries: 2, MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20})
	if s := c.Stats(); s.Entries != 2 {
		t.Fatalf("%+v", s)
	}
	// The ones kept are the ones used last.
	if !hit(c, "k5") || !hit(c, "k4") || hit(c, "k0") {
		t.Fatal("the wrong entries were kept")
	}
	// A shorter TTL applies to what is held already: k4 is 2 minutes old and k5 is 1.
	c.SetLimits(Limits{TTL: 90 * time.Second, MaxEntries: 10, MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20})
	if hit(c, "k4") || !hit(c, "k5") {
		t.Fatal("the shorter TTL was not applied to the entries held")
	}
	// A longer one applies to what is held as well: k5 is 11 minutes old, which is over 90s and under an hour.
	clk.advance(10 * time.Minute)
	c.SetLimits(Limits{TTL: time.Hour, MaxEntries: 10, MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20})
	if !hit(c, "k5") {
		t.Fatal("a longer TTL was not applied to the entries held")
	}
	c.Purge(nil)
	small := Limits{TTL: time.Hour, MaxEntries: 10, MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20}
	fill(t, c, "x", entry("pdf", strings.Repeat("x", 4000)))
	small.MaxBytes = 100
	c.SetLimits(small)
	if s := c.Stats(); s.Entries != 0 || s.Bytes != 0 {
		t.Fatalf("a byte limit below the size of an entry must drop it: %+v", s)
	}
	invariants(t, c)
}

func TestPurgeRemovesWhatMatches(t *testing.T) {
	c, _ := newCache(t, Limits{})
	a := entry("screenshot", "1")
	a.Host = "a.example"
	b := entry("pdf", "2")
	b.Host = "a.example"
	d := entry("screenshot", "3")
	d.Host = "b.example"
	html := entry("screenshot", "4")
	html.Host = ""
	for k, e := range map[string]*Entry{"1": a, "2": b, "3": d, "4": html} {
		fill(t, c, k, e)
	}
	if n := c.Purge(func(e *Entry) bool { return e.Operation == "screenshot" }); n != 3 {
		t.Fatalf("purged %d, want the 3 screenshots", n)
	}
	if !hit(c, "2") || hit(c, "1") || hit(c, "3") || hit(c, "4") {
		t.Fatal("the wrong entries were removed")
	}
	if n := c.Purge(func(e *Entry) bool { return e.Host == "a.example" }); n != 1 {
		t.Fatalf("purged %d", n)
	}
	fill(t, c, "5", entry("pdf", "5"))
	if n := c.Purge(nil); n != 1 {
		t.Fatalf("a nil filter removes everything: %d", n)
	}
	if s := c.Stats(); s.Purged != 5 || s.Entries != 0 || s.Bytes != 0 {
		t.Fatalf("%+v", s)
	}
	invariants(t, c)
}

func TestSweepDropsTheExpiredAndOnlyThose(t *testing.T) {
	c, clk := newCache(t, Limits{TTL: time.Minute})
	fill(t, c, "old1", entry("pdf", "x"))
	fill(t, c, "old2", entry("pdf", "x"))
	clk.advance(40 * time.Second)
	fill(t, c, "new", entry("pdf", "x"))
	clk.advance(30 * time.Second)
	if n := c.Sweep(); n != 2 {
		t.Fatalf("swept %d, want the 2 that are 70s old", n)
	}
	if s := c.Stats(); s.Entries != 1 || s.Expired != 2 {
		t.Fatalf("%+v", s)
	}
	if !hit(c, "new") {
		t.Fatal("the entry that had not expired went with them")
	}
	invariants(t, c)
}

func TestPutReplacesTheEntryAndCountsItOnce(t *testing.T) {
	c, _ := newCache(t, Limits{})
	c.Put("k", entry("pdf", strings.Repeat("a", 500)))
	first := c.Stats().Bytes
	c.Put("k", entry("pdf", strings.Repeat("b", 100)))
	s := c.Stats()
	if s.Entries != 1 || s.Bytes >= first {
		t.Fatalf("%+v after the first took %d", s, first)
	}
	if a := c.Acquire("k", 0); a.Entry == nil || a.Entry.Body[0] != 'b' {
		t.Fatalf("%+v", a)
	}
	invariants(t, c)
}

// Requests for a key that is being made wait for it, and one answer serves them all.
func TestRequestsForTheSameKeyShareOneRender(t *testing.T) {
	c, _ := newCache(t, Limits{})
	const waiters = 24
	var renders atomic.Int32
	leader := c.Acquire("k", 0)
	if leader.Lead == nil {
		t.Fatal("no lead")
	}
	renders.Add(1)

	var started, finished sync.WaitGroup
	got := make([]string, waiters)
	for i := 0; i < waiters; i++ {
		started.Add(1)
		finished.Add(1)
		go func(i int) {
			defer finished.Done()
			first := true
			for {
				a := c.Acquire("k", 0)
				if first {
					started.Done()
					first = false
				}
				switch {
				case a.Entry != nil:
					got[i] = string(a.Entry.Body)
					return
				case a.Lead != nil:
					renders.Add(1)
					a.Lead.Store(entry("pdf", "second"))
					got[i] = "second"
					return
				default:
					select {
					case <-a.Wait:
					case <-time.After(5 * time.Second):
						got[i] = "timeout"
						return
					}
				}
			}
		}(i)
	}
	started.Wait()
	leader.Lead.Store(entry("pdf", "first"))
	finished.Wait()
	if n := renders.Load(); n != 1 {
		t.Fatalf("%d renders for one key", n)
	}
	for i, g := range got {
		if g != "first" {
			t.Errorf("waiter %d got %q", i, g)
		}
	}
}

// A request that fails does not leave the others with nothing: one of them takes over, and only one.
func TestAnAbandonedLeadPassesToOneWaiter(t *testing.T) {
	c, _ := newCache(t, Limits{})
	first := c.Acquire("k", 0).Lead
	var leads atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				a := c.Acquire("k", 0)
				switch {
				case a.Entry != nil:
					return
				case a.Lead != nil:
					leads.Add(1)
					time.Sleep(10 * time.Millisecond)
					a.Lead.Store(entry("pdf", "x"))
					return
				default:
					<-a.Wait
				}
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	first.Abandon()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	waitClosed(t, done)
	if n := leads.Load(); n != 1 {
		t.Fatalf("%d waiters took the lead", n)
	}
}

func TestALeadEndsOnce(t *testing.T) {
	c, _ := newCache(t, Limits{})
	lead := c.Acquire("k", 0).Lead
	if !lead.Store(entry("pdf", "x")) {
		t.Fatal("not stored")
	}
	lead.Abandon() // what a deferred cleanup does after Store
	if lead.Store(entry("pdf", "y")) {
		t.Fatal("a lead that ended stored again")
	}
	if a := c.Acquire("k", 0); a.Entry == nil || string(a.Entry.Body) != "x" {
		t.Fatalf("%+v", a)
	}
	other := c.Acquire("other", 0).Lead
	other.Abandon()
	other.Abandon()
	if other.Store(entry("pdf", "z")) || c.Stats().Entries != 1 {
		t.Fatal("an abandoned lead stored")
	}
	if a := c.Acquire("other", 0); a.Lead == nil {
		t.Fatalf("an abandoned key must be free: %+v", a)
	}
}

func TestByOperationGroupsAndSorts(t *testing.T) {
	c, clk := newCache(t, Limits{})
	fill(t, c, "1", entry("screenshot", "aa"))
	clk.advance(10 * time.Second)
	fill(t, c, "2", entry("pdf", "b"))
	fill(t, c, "3", entry("screenshot", "cc"))
	got := c.ByOperation()
	if len(got) != 2 || got[0].Operation != "pdf" || got[1].Operation != "screenshot" {
		t.Fatalf("%+v", got)
	}
	if got[1].Entries != 2 || got[1].Oldest != 10*time.Second || got[0].Entries != 1 || got[0].Oldest != 0 {
		t.Fatalf("%+v", got)
	}
	if got[0].Bytes+got[1].Bytes != c.Stats().Bytes {
		t.Fatalf("figures per operation add up to %d, the cache holds %d", got[0].Bytes+got[1].Bytes, c.Stats().Bytes)
	}
}

// Everything at once, under the race detector: whatever happens, the cache's own figures match what it holds.
func TestConcurrentUseKeepsTheFiguresRight(t *testing.T) {
	c := New(Limits{TTL: 20 * time.Millisecond, MaxEntries: 20, MaxBytes: 30000, MaxEntryBytes: 4000})
	deadline := time.Now().Add(700 * time.Millisecond)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			r := rand.New(rand.NewSource(seed))
			for time.Now().Before(deadline) {
				key := fmt.Sprintf("k%d", r.Intn(40))
				switch r.Intn(10) {
				case 0:
					c.Purge(func(e *Entry) bool { return e.Operation == "pdf" })
				case 1:
					c.Sweep()
				case 2:
					c.SetLimits(Limits{TTL: time.Duration(5+r.Intn(30)) * time.Millisecond, MaxEntries: 5 + r.Intn(30), MaxBytes: int64(5000 + r.Intn(40000)), MaxEntryBytes: 4000})
				case 3:
					c.Put(key, entry("pdf", strings.Repeat("p", r.Intn(5000))))
				default:
					a := c.Acquire(key, 0)
					switch {
					case a.Lead != nil:
						if r.Intn(4) == 0 {
							a.Lead.Abandon()
						} else {
							a.Lead.Store(entry("screenshot", strings.Repeat("s", r.Intn(3500))))
						}
					case a.Wait != nil:
						select {
						case <-a.Wait:
						case <-time.After(2 * time.Second):
							t.Error("a request that waits was never released")
							return
						}
					}
				}
			}
		}(int64(g))
	}
	wg.Wait()
	invariants(t, c)
	l := c.Limits()
	if s := c.Stats(); s.Entries > l.MaxEntries || s.Bytes > l.MaxBytes {
		t.Fatalf("%+v over %+v", s, l)
	}
}
