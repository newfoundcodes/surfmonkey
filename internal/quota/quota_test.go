package quota

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func exercise(t *testing.T, c Counter) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	limits := Limits{Daily: 3, Monthly: 5}
	for i := 1; i <= 3; i++ {
		st, ok, err := c.Take(ctx, "acme", limits, 1, now)
		if err != nil || !ok || st.Windows[0].Used != int64(i) || st.Windows[0].Remaining != int64(3-i) {
			t.Fatalf("take %d: %v %v %+v", i, ok, err, st.Windows[0])
		}
	}
	st, ok, err := c.Take(ctx, "acme", limits, 1, now)
	if err != nil || ok || st.Exceeded == nil || st.Exceeded.Name != "daily" || st.Windows[0].Used != 3 {
		t.Fatalf("fourth take: ok=%v err=%v %+v", ok, err, st)
	}
	if !st.Exceeded.ResetAt.Equal(time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("daily reset: %v", st.Exceeded.ResetAt)
	}
	// Next day the daily window is fresh but the month keeps counting.
	tomorrow := now.Add(24 * time.Hour)
	for i := 1; i <= 2; i++ {
		if _, ok, err := c.Take(ctx, "acme", limits, 1, tomorrow); err != nil || !ok {
			t.Fatalf("next day take %d: %v %v", i, ok, err)
		}
	}
	st, ok, _ = c.Take(ctx, "acme", limits, 1, tomorrow)
	if ok || st.Exceeded == nil || st.Exceeded.Name != "monthly" || st.Windows[1].Used != 5 {
		t.Fatalf("monthly limit: ok=%v %+v", ok, st)
	}
	if st.Tightest().Name != "monthly" {
		t.Fatalf("tightest: %+v", st.Tightest())
	}
	// Other subjects are independent; batches count n at once.
	if st, ok, _ := c.Take(ctx, "globex", limits, 2, tomorrow); !ok || st.Windows[0].Used != 2 {
		t.Fatalf("batch take: %v %+v", ok, st)
	}
	if _, ok, _ := c.Take(ctx, "globex", limits, 2, tomorrow); ok {
		t.Fatal("batch over the daily limit must be refused whole")
	}
	peek, err := c.Peek(ctx, "globex", limits, tomorrow)
	if err != nil || peek.Windows[0].Used != 2 || peek.Windows[1].Used != 2 {
		t.Fatalf("peek: %v %+v", err, peek)
	}
	subjects, err := c.Subjects(ctx, tomorrow)
	if err != nil || len(subjects) != 2 {
		t.Fatalf("subjects: %v %v", err, subjects)
	}
	if err := c.Reset(ctx, "globex", tomorrow); err != nil {
		t.Fatal(err)
	}
	if peek, _ := c.Peek(ctx, "globex", limits, tomorrow); peek.Windows[0].Used != 0 {
		t.Fatalf("reset: %+v", peek)
	}
	// Unlimited subjects are never refused and report no windows.
	if st, ok, _ := c.Take(ctx, "free", Limits{}, 1, now); !ok || len(st.Windows) != 0 {
		t.Fatalf("unlimited: %v %+v", ok, st)
	}
	// Next month everything starts over.
	dec := time.Date(2026, 12, 1, 0, 0, 1, 0, time.UTC)
	if st, ok, _ := c.Take(ctx, "acme", limits, 1, dec); !ok || st.Windows[1].Used != 1 {
		t.Fatalf("new month: %v %+v", ok, st)
	}
}

func TestMemoryCounter(t *testing.T) {
	exercise(t, NewMemory(100))
	// Eviction keeps the map bounded.
	m := NewMemory(2)
	now := time.Now()
	for _, s := range []string{"a", "b", "c"} {
		_, _, _ = m.Take(context.Background(), s, Limits{Daily: 10}, 1, now)
	}
	if subs, _ := m.Subjects(context.Background(), now); len(subs) != 2 {
		t.Fatalf("eviction: %v", subs)
	}
}

func TestRedisCounter(t *testing.T) {
	mr := miniredis.RunT(t)
	// The counters expire their keys with EXPIREAT at the end of the window,
	// and the test passes dates of its own to Take: miniredis has to tell the
	// same time, or every key is gone the moment the real clock is past them.
	now := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	mr.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	exercise(t, NewRedis(client, RedisOptions{}))
	// Keys expire after their window.
	r := NewRedis(client, RedisOptions{KeyPrefix: "q:"})
	_, _, _ = r.Take(context.Background(), "ttl", Limits{Daily: 10}, 1, now)
	if ttl := mr.TTL("q:ttl:d:20261121"); ttl <= 0 {
		t.Fatalf("daily key without expiry: %v", ttl)
	}
	// Fail-open with a fallback keeps counting locally when Redis is gone.
	fb := NewMemory(10)
	open := NewRedis(client, RedisOptions{FailOpen: true, Fallback: fb})
	mr.Close()
	if _, ok, err := open.Take(context.Background(), "x", Limits{Daily: 1}, 1, now); !ok || err != nil {
		t.Fatalf("fail-open: %v %v", ok, err)
	}
	if _, ok, _ := open.Take(context.Background(), "x", Limits{Daily: 1}, 1, now); ok {
		t.Fatal("fallback counter should refuse the second take")
	}
	if open.Errors() == 0 {
		t.Fatal("errors not counted")
	}
	closed := NewRedis(client, RedisOptions{})
	if _, _, err := closed.Take(context.Background(), "x", Limits{Daily: 1}, 1, now); err == nil {
		t.Fatal("fail-closed must report the error")
	}
}
