package ratelimit

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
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
	if ok || wait != 100*time.Millisecond {
		t.Fatalf("expected rejection with a 100ms wait, got ok=%v wait=%v", ok, wait)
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

func TestRedisLimiterDefaults(t *testing.T) {
	srv := miniredis.RunT(t)
	// A burst that is not positive is a burst of one, not a bucket that never has a token.
	for _, burst := range []int{0, -3} {
		lim, err := NewRedis(context.Background(), 10, burst, RedisOptions{Address: srv.Addr()})
		if err != nil {
			t.Fatal(err)
		}
		if lim.burst != 1 {
			t.Errorf("burst %d became %d", burst, lim.burst)
		}
		if lim.prefix != "surfmonkey:ratelimit:" || lim.timeout != 200*time.Millisecond {
			t.Errorf("prefix = %q, timeout = %v", lim.prefix, lim.timeout)
		}
		lim.now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
		if ok, _ := lim.Allow("k"); !ok {
			t.Errorf("burst %d: the first request is refused", burst)
		}
		if ok, _ := lim.Allow("k"); ok {
			t.Errorf("burst %d: the second request passes", burst)
		}
		_ = lim.Close()
		srv.FlushAll()
	}
	// The rate has to be something to refill at: there is no default for it.
	for _, rps := range []float64{0, -1} {
		if _, err := NewRedis(context.Background(), rps, 1, RedisOptions{Address: srv.Addr()}); err == nil {
			t.Errorf("a rate of %v was accepted", rps)
		}
	}
	custom, err := NewRedis(context.Background(), 1, 1, RedisOptions{Address: srv.Addr(), KeyPrefix: "x:", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = custom.Close() }()
	if custom.prefix != "x:" || custom.timeout != time.Second {
		t.Errorf("prefix = %q, timeout = %v", custom.prefix, custom.timeout)
	}
	// An address that nothing answers on is an error at start, not at the first request.
	if _, err := NewRedis(context.Background(), 1, 1, RedisOptions{Address: "127.0.0.1:1"}); err == nil {
		t.Error("an unreachable server was accepted")
	}
}

// What the script answers is trusted for whether the request passes and for how long to wait, and a refusal that
// carries no wait still tells the client to come back, a second later.
func TestRedisLimiterReadsTheAnswerOfTheScript(t *testing.T) {
	srv := miniredis.RunT(t)
	base, err := NewRedis(context.Background(), 5, 1, RedisOptions{Address: srv.Addr()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = base.Close() }()
	with := func(body string) *RedisLimiter {
		return &RedisLimiter{client: base.client, rps: 5, burst: 1, prefix: "p:", timeout: time.Second, script: redis.NewScript(body), now: time.Now}
	}
	for _, tc := range []struct {
		name   string
		script string
		ok     bool
		wait   time.Duration
		errors int64
	}{
		{"allowed", "return {1, 0}", true, 0, 0},
		{"allowed with a stale wait", "return {1, 500}", true, 0, 0},
		{"refused for 1500 microseconds", "return {0, 1500}", false, 1500 * time.Microsecond, 0},
		{"refused for 2 seconds", "return {0, 2000000}", false, 2 * time.Second, 0},
		{"refused with no wait", "return {0, 0}", false, time.Second, 0},
		{"refused with a negative wait", "return {0, -5}", false, time.Second, 0},
		{"anything but 1 is a refusal", "return {2, 0}", false, time.Second, 0},
		{"an answer of one number", "return {1}", false, time.Second, 1},
		{"an answer of three", "return {1, 0, 0}", false, time.Second, 1},
		{"a script that fails", "return redis.error_reply('nope')", false, time.Second, 1},
	} {
		l := with(tc.script)
		ok, wait := l.Allow("k")
		if ok != tc.ok || wait != tc.wait {
			t.Errorf("%s: got ok = %v, wait = %v; want ok = %v, wait = %v", tc.name, ok, wait, tc.ok, tc.wait)
		}
		if l.Errors() != tc.errors {
			t.Errorf("%s: %d errors counted, want %d", tc.name, l.Errors(), tc.errors)
		}
	}
}
