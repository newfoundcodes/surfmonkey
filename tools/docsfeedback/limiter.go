package main

import (
	"crypto/rand"
	"crypto/sha256"
	"sync"
	"time"
)

// limiter is a token bucket for each client. The client is not kept: its address is mixed with a salt that is made when the
// process starts and never written down, and what is kept is the first eight bytes of the result, in memory. A restart forgets
// all of it, which is the point: nothing in a file, nothing that could be linked to an address afterwards.
type limiter struct {
	mu      sync.Mutex
	salt    [16]byte
	buckets map[[8]byte]*bucket
	rate    float64 // tokens a second
	burst   float64
	maxKeys int
	now     func() time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

func newLimiter(perMinute int, now func() time.Time) *limiter {
	l := &limiter{
		buckets: map[[8]byte]*bucket{},
		rate:    float64(perMinute) / 60,
		burst:   max(1, float64(perMinute)/3),
		maxKeys: 10000,
		now:     now,
	}
	_, _ = rand.Read(l.salt[:]) // crypto/rand does not fail on a machine that can run this
	return l
}

func (l *limiter) key(client string) [8]byte {
	sum := sha256.Sum256(append(l.salt[:], client...))
	var k [8]byte
	copy(k[:], sum[:8])
	return k
}

// allow says whether the client may send now and, when it may not, how long until it can.
func (l *limiter) allow(client string) (bool, time.Duration) {
	now := l.now()
	k := l.key(client)
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[k]
	if !ok {
		if len(l.buckets) >= l.maxKeys {
			// A flood of distinct clients does not make the table grow without end: it is forgotten, and starts again.
			clear(l.buckets)
		}
		b = &bucket{tokens: l.burst, at: now}
		l.buckets[k] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.at).Seconds()*l.rate)
	b.at = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
}
