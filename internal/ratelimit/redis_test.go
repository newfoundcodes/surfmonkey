package ratelimit

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestRedisLimiter(t *testing.T) {
	srv := miniredis.RunT(t)
	lim, err := NewRedis(context.Background(), 10, 3, RedisOptions{Address: srv.Addr(), KeyPrefix: "t:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lim.Close() }()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := base
	lim.now = func() time.Time { return now }

	// Burst of three, then rejected with a wait hint.
	for i := 0; i < 3; i++ {
		if ok, _ := lim.Allow("client"); !ok {
			t.Fatalf("request %d should pass the burst", i)
		}
	}
	ok, wait := lim.Allow("client")
	if ok || wait <= 0 || wait > 200*time.Millisecond {
		t.Fatalf("expected rejection with ~100ms wait, got ok=%v wait=%v", ok, wait)
	}
	// Another client has its own bucket.
	if ok, _ := lim.Allow("other"); !ok {
		t.Fatal("other client should not be affected")
	}
	// Tokens refill at 10/s: 150ms later one request passes, the next waits.
	now = now.Add(150 * time.Millisecond)
	if ok, _ := lim.Allow("client"); !ok {
		t.Fatal("one token should have refilled")
	}
	if ok, _ := lim.Allow("client"); ok {
		t.Fatal("bucket should be empty again")
	}
	if srv.TTL("t:client") <= 0 {
		t.Fatal("bucket key should expire")
	}
}

func TestRedisLimiterFailureModes(t *testing.T) {
	srv := miniredis.RunT(t)
	closed, err := NewRedis(context.Background(), 5, 1, RedisOptions{Address: srv.Addr()})
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if ok, wait := closed.Allow("k"); ok || wait != time.Second {
		t.Fatalf("fail-closed limiter should reject with a 1s hint, got %v %v", ok, wait)
	}
	if closed.Errors() != 1 {
		t.Fatalf("expected one error, got %d", closed.Errors())
	}
	open := &RedisLimiter{client: closed.client, rps: 5, burst: 1, prefix: "p:", timeout: 50 * time.Millisecond, failOpen: true, script: closed.script, now: time.Now}
	if ok, _ := open.Allow("k"); !ok {
		t.Fatal("fail-open limiter should allow")
	}
	fb := New(1, 1, 10)
	withFallback := &RedisLimiter{client: closed.client, rps: 5, burst: 1, prefix: "p:", timeout: 50 * time.Millisecond, fallback: fb, script: closed.script, now: time.Now}
	if ok, _ := withFallback.Allow("k"); !ok {
		t.Fatal("fallback should allow the first request")
	}
	if ok, _ := withFallback.Allow("k"); ok {
		t.Fatal("fallback should limit the second request")
	}
	_ = closed.Close()
}

func TestRedisOptionsParsing(t *testing.T) {
	if _, err := redisOptions(RedisOptions{}); err == nil {
		t.Fatal("empty address should fail")
	}
	o, err := redisOptions(RedisOptions{Address: "rediss://user:pw@example.com:6380/2"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Addr != "example.com:6380" || o.Username != "user" || o.Password != "pw" || o.DB != 2 || o.TLSConfig == nil {
		t.Fatalf("unexpected options %+v", o)
	}
	o, err = redisOptions(RedisOptions{Address: "localhost:6379", TLS: true, DB: 1, Password: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if o.TLSConfig == nil || o.DB != 1 || o.Password != "x" {
		t.Fatalf("unexpected options %+v", o)
	}
}
