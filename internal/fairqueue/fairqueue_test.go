package fairqueue

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func acquireAsync(t *testing.T, q *Queue, client string, order *[]string, mu *sync.Mutex) chan func() {
	t.Helper()
	out := make(chan func(), 1)
	go func() {
		rel, err := q.Acquire(context.Background(), client, 5*time.Second)
		if err != nil {
			t.Errorf("%s: %v", client, err)
			out <- func() {}
			return
		}
		mu.Lock()
		*order = append(*order, client)
		mu.Unlock()
		out <- rel
	}()
	return out
}

func TestImmediateGrant(t *testing.T) {
	q := New(2, 0)
	rel, err := q.Acquire(context.Background(), "a", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if q.InUse() != 1 || q.Held("a") != 1 {
		t.Fatalf("in use %d held %d", q.InUse(), q.Held("a"))
	}
	rel()
	rel() // idempotent
	if q.InUse() != 0 || q.Held("a") != 0 {
		t.Fatalf("after release: in use %d held %d", q.InUse(), q.Held("a"))
	}
}

func TestRoundRobinBetweenClients(t *testing.T) {
	q := New(1, 0)
	holder, err := q.Acquire(context.Background(), "a", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var order []string
	// a queues two more requests, then b queues one.
	a2 := acquireAsync(t, q, "a", &order, &mu)
	waitFor(t, func() bool { return q.Waiting() == 1 })
	a3 := acquireAsync(t, q, "a", &order, &mu)
	waitFor(t, func() bool { return q.Waiting() == 2 })
	b1 := acquireAsync(t, q, "b", &order, &mu)
	waitFor(t, func() bool { return q.Waiting() == 3 })

	holder()
	relA2 := <-a2 // a is first in the ring
	relA2()
	relB1 := <-b1 // then b, although a's second waiter arrived earlier
	relB1()
	relA3 := <-a3
	relA3()
	mu.Lock()
	defer mu.Unlock()
	if got := order; len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "a" {
		t.Fatalf("expected a, b, a; got %v", got)
	}
}

func TestPerClientCap(t *testing.T) {
	q := New(2, 1)
	relA, err := q.Acquire(context.Background(), "a", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// a is capped: a second request waits even though a slot is free.
	if _, err := q.Acquire(context.Background(), "a", 50*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected timeout for the capped client, got %v", err)
	}
	// b is not affected.
	relB, err := q.Acquire(context.Background(), "b", time.Second)
	if err != nil {
		t.Fatalf("b should get the free slot: %v", err)
	}
	relB()
	// Once a releases, a's next request proceeds.
	var mu sync.Mutex
	var order []string
	next := acquireAsync(t, q, "a", &order, &mu)
	waitFor(t, func() bool { return q.Waiting() == 1 })
	relA()
	rel := <-next
	rel()
	if q.InUse() != 0 || q.Waiting() != 0 {
		t.Fatalf("queue not drained: in use %d waiting %d", q.InUse(), q.Waiting())
	}
}

func TestCancelAndTimeoutLeaveNoWaiters(t *testing.T) {
	q := New(1, 0)
	rel, _ := q.Acquire(context.Background(), "a", time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := q.Acquire(ctx, "b", time.Second)
		done <- err
	}()
	waitFor(t, func() bool { return q.Waiting() == 1 })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if q.Waiting() != 0 {
		t.Fatalf("waiter should be withdrawn, waiting=%d", q.Waiting())
	}
	if _, err := q.Acquire(context.Background(), "c", 20*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected timeout, got %v", err)
	}
	rel()
	rel2, err := q.Acquire(context.Background(), "d", time.Second)
	if err != nil {
		t.Fatalf("slot should be free again: %v", err)
	}
	rel2()
}

func TestNewcomerDoesNotJumpTheQueue(t *testing.T) {
	q := New(1, 0)
	holder, _ := q.Acquire(context.Background(), "a", time.Second)
	var mu sync.Mutex
	var order []string
	b := acquireAsync(t, q, "b", &order, &mu)
	waitFor(t, func() bool { return q.Waiting() == 1 })
	holder()
	relB := <-b
	// b holds the only slot; c arrives while nobody waits and must queue.
	c := acquireAsync(t, q, "c", &order, &mu)
	waitFor(t, func() bool { return q.Waiting() == 1 })
	relB()
	relC := <-c
	relC()
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "b" || order[1] != "c" {
		t.Fatalf("unexpected order %v", order)
	}
}

func TestConcurrentStress(t *testing.T) {
	q := New(3, 2)
	var wg sync.WaitGroup
	var maxInUse atomic.Int64
	var current atomic.Int64
	clients := []string{"a", "b", "c", "d"}
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rel, err := q.Acquire(context.Background(), clients[i%len(clients)], 5*time.Second)
			if err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			n := current.Add(1)
			for {
				m := maxInUse.Load()
				if n <= m || maxInUse.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(200 * time.Microsecond)
			current.Add(-1)
			rel()
		}(i)
	}
	wg.Wait()
	if maxInUse.Load() > 3 {
		t.Fatalf("capacity exceeded: %d", maxInUse.Load())
	}
	if q.InUse() != 0 || q.Waiting() != 0 {
		t.Fatalf("not drained: in use %d waiting %d", q.InUse(), q.Waiting())
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met in time")
}
