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
