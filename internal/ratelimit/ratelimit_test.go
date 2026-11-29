package ratelimit

import (
	"testing"
	"time"
)

func TestAllowBurstAndRefill(t *testing.T) {
	l := New(10, 3, 100)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d within burst should pass", i)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait <= 0 {
		t.Fatalf("fourth request should be limited, got ok=%v wait=%v", ok, wait)
	}
	// Another client has its own bucket.
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("other client should pass")
	}
	// After enough time one token is back.
	now = now.Add(200 * time.Millisecond)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("token should have refilled")
	}
}

func TestEviction(t *testing.T) {
	l := New(1, 1, 2)
	l.Allow("a")
	l.Allow("b")
	l.Allow("c")
	if l.Len() != 2 {
		t.Fatalf("expected 2 tracked clients, got %d", l.Len())
	}
	// "a" was evicted so it gets a fresh bucket.
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("evicted client should start fresh")
	}
}

func TestPrune(t *testing.T) {
	l := New(1, 1, 100)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	l.Allow("old")
	now = now.Add(time.Hour)
	l.Allow("new")
	if n := l.Prune(30 * time.Minute); n != 1 {
		t.Fatalf("expected 1 pruned, got %d", n)
	}
	if l.Len() != 1 {
		t.Fatalf("expected 1 remaining, got %d", l.Len())
	}
}

// A burst or a number of clients that is not positive is not a limiter that lets nothing through, or that forgets
// every client the moment it has seen it: it is the smallest burst and the default number of clients.
func TestNothingToSetIsTheDefault(t *testing.T) {
	l := New(10, 0, 0)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("a burst of 0 is a burst of 1: the first request passes")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("a burst of 0 is a burst of 1: the second does not")
	}
	l.Allow("b")
	l.Allow("c")
	if l.Len() != 3 {
		t.Fatalf("a limit of 0 clients is the default, which is more than 3: Len = %d", l.Len())
	}
	if l.burst != 1 || l.maxClients != 10000 {
		t.Fatalf("burst = %d, maxClients = %d", l.burst, l.maxClients)
	}
	neg := New(10, -5, -5)
	if neg.burst != 1 || neg.maxClients != 10000 {
		t.Fatalf("negative values: burst = %d, maxClients = %d", neg.burst, neg.maxClients)
	}
	// One client is the least that can be tracked, and is the limit when it is what is asked for.
	one := New(10, 1, 1)
	one.Allow("a")
	one.Allow("b")
	if one.Len() != 1 {
		t.Fatalf("a limit of 1 client holds %d", one.Len())
	}
}

// How long to wait is the time until the bucket has a token, and the request that is refused does not use one up.
func TestTheWaitIsTheTimeUntilTheNextToken(t *testing.T) {
	l := New(4, 1, 10)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("the first request passes")
	}
	for i := 0; i < 3; i++ {
		ok, wait := l.Allow("a")
		if ok || wait != 250*time.Millisecond {
			t.Fatalf("refusal %d: ok = %v, wait = %v, want 250ms", i, ok, wait)
		}
	}
	now = now.Add(100 * time.Millisecond)
	if ok, wait := l.Allow("a"); ok || wait != 150*time.Millisecond {
		t.Fatalf("100ms later: ok = %v, wait = %v, want 150ms", ok, wait)
	}
	now = now.Add(150 * time.Millisecond)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("250ms after the first request, the next token is there: refusals did not take it")
	}
}

// Idle for exactly as long as the limit is not idle for longer: only the clients past it are forgotten.
func TestPruneKeepsTheClientsSeenWithinTheLimit(t *testing.T) {
	l := New(1, 1, 100)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	l.Allow("old")
	now = now.Add(10 * time.Minute)
	l.Allow("edge")
	now = now.Add(10 * time.Minute)
	l.Allow("new")
	// "old" has been idle for 20 minutes, "edge" for 10 and "new" for 0.
	if n := l.Prune(10 * time.Minute); n != 1 {
		t.Fatalf("pruned %d, want only the client idle for longer than 10 minutes", n)
	}
	if l.Len() != 2 {
		t.Fatalf("Len = %d, want 2", l.Len())
	}
	if n := l.Prune(10 * time.Minute); n != 0 {
		t.Fatalf("a second prune removed %d", n)
	}
	now = now.Add(time.Nanosecond)
	if n := l.Prune(10 * time.Minute); n != 1 {
		t.Fatalf("a nanosecond later, the client that was at the limit is past it: pruned %d", n)
	}
	// A client that is used again is not idle, wherever it is in the order of the others.
	now = now.Add(time.Hour)
	l.Allow("new")
	l.Allow("fresh")
	if n := l.Prune(30 * time.Minute); n != 0 {
		t.Fatalf("pruned %d clients that had just been seen", n)
	}
	if l.Len() != 2 {
		t.Fatalf("Len = %d, want 2", l.Len())
	}
}
