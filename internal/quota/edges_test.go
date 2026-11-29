package quota

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// The tests of what the counters do at the edges: nothing to count, nothing to limit, nothing left, a tie. Each of
// them states a rule that the walk through a month in TestMemoryCounter and TestRedisCounter does not reach, and
// `make mutation-test` is what showed which.

var edgeNow = time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)

// both runs a test on the counter in the process and on the one in Redis, which have to agree.
func both(t *testing.T, test func(t *testing.T, c Counter)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) { test(t, NewMemory(100)) })
	t.Run("redis", func(t *testing.T) {
		mr := miniredis.RunT(t)
		mr.SetTime(edgeNow) // the keys expire at the end of a window of the test's dates, not of today
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		test(t, NewRedis(client, RedisOptions{}))
	})
}

func TestNoLimitInAnyWindowIsUnlimited(t *testing.T) {
	for limits, want := range map[Limits]bool{
		{}:                         true,
		{Daily: -1, Monthly: -1}:   true,
		{Daily: 1}:                 false,
		{Monthly: 1}:               false,
		{Daily: 1, Monthly: 1}:     false,
		{Daily: -1, Monthly: 5}:    false,
		{Daily: 5, Monthly: -1}:    false,
		{Daily: 0, Monthly: 1_000}: false,
	} {
		if got := limits.Unlimited(); got != want {
			t.Errorf("%+v.Unlimited() = %v, want %v", limits, got, want)
		}
	}
}

func TestTheTightestWindowIsTheOneWithTheSmallestShareLeft(t *testing.T) {
	win := func(name string, limit, remaining int64) *Window {
		return &Window{Name: name, Limit: limit, Remaining: remaining}
	}
	for _, tc := range []struct {
		name    string
		windows []*Window
		want    string // "" for none
	}{
		{"no windows", nil, ""},
		{"a window without a limit is not a window", []*Window{win("none", 0, 0)}, ""},
		{"it is skipped, not counted as the tightest", []*Window{win("none", 0, 0), win("daily", 10, 5)}, "daily"},
		{"a share, not a count: 40 of 100 is less than 5 of 10", []*Window{win("daily", 10, 5), win("monthly", 100, 40)}, "monthly"},
		{"a share, not a count: 6 of 10 is more than 50 of 100", []*Window{win("daily", 10, 6), win("monthly", 100, 50)}, "monthly"},
		{"a tie is the first", []*Window{win("daily", 10, 5), win("monthly", 100, 50)}, "daily"},
		{"a tie is the first, whichever it is", []*Window{win("monthly", 100, 50), win("daily", 10, 5)}, "monthly"},
		{"nothing left is the tightest", []*Window{win("daily", 10, 5), win("monthly", 100, 0)}, "monthly"},
		{"nothing used is the loosest", []*Window{win("daily", 10, 10), win("monthly", 100, 99)}, "monthly"},
	} {
		got := (&Status{Windows: tc.windows}).Tightest()
		switch {
		case tc.want == "" && got != nil:
			t.Errorf("%s: got %q, want none", tc.name, got.Name)
		case tc.want != "" && (got == nil || got.Name != tc.want):
			t.Errorf("%s: got %v, want %q", tc.name, got, tc.want)
		}
	}
}

func TestACountOfNothingIsACountOfOne(t *testing.T) {
	both(t, func(t *testing.T, c Counter) {
		ctx := context.Background()
		limits := Limits{Daily: 10, Monthly: 100}
		for i, n := range []int64{0, -4, 1} {
			st, ok, err := c.Take(ctx, "a", limits, n, edgeNow)
			if err != nil || !ok {
				t.Fatalf("take of %d: ok = %v, err = %v", n, ok, err)
			}
			if got, want := st.Windows[0].Used, int64(i+1); got != want {
				t.Fatalf("after a take of %d the daily count is %d, want %d", n, got, want)
			}
		}
	})
}

// A batch counts as many as it holds, in both windows, and what does not fit is not counted at all.
func TestABatchIsCountedWholeOrNotAtAll(t *testing.T) {
	both(t, func(t *testing.T, c Counter) {
		ctx := context.Background()
		limits := Limits{Daily: 5, Monthly: 8}
		if st, ok, _ := c.Take(ctx, "a", limits, 5, edgeNow); !ok || st.Windows[0].Used != 5 || st.Windows[1].Used != 5 || st.Windows[0].Remaining != 0 {
			t.Fatalf("a batch of exactly the daily limit: ok = %v, %+v %+v", ok, st.Windows[0], st.Windows[1])
		}
		if st, ok, _ := c.Take(ctx, "a", limits, 1, edgeNow); ok || st.Exceeded == nil || st.Exceeded.Name != "daily" {
			t.Fatalf("one more on the day: ok = %v, exceeded = %+v", ok, st.Exceeded)
		}
		tomorrow := edgeNow.Add(24 * time.Hour)
		if st, ok, _ := c.Take(ctx, "a", limits, 3, tomorrow); !ok || st.Windows[0].Used != 3 || st.Windows[1].Used != 8 || st.Windows[1].Remaining != 0 {
			t.Fatalf("a batch of exactly what is left of the month: ok = %v, %+v %+v", ok, st.Windows[0], st.Windows[1])
		}
		st, ok, _ := c.Take(ctx, "a", limits, 1, tomorrow)
		if ok || st.Exceeded == nil || st.Exceeded.Name != "monthly" {
			t.Fatalf("one more in the month: ok = %v, exceeded = %+v", ok, st.Exceeded)
		}
		if st.Windows[0].Used != 3 || st.Windows[1].Used != 8 {
			t.Fatalf("a refusal counted: %+v %+v", st.Windows[0], st.Windows[1])
		}
	})
}

// What is read back is what was counted, digit by digit: a count with a 0 or a 9 in it, and several digits.
func TestWhatIsReadBackIsWhatWasCounted(t *testing.T) {
	both(t, func(t *testing.T, c Counter) {
		ctx := context.Background()
		for _, n := range []int64{909, 17, 90, 9, 10, 1234567890} {
			subject := fmt.Sprintf("s%d", n)
			limits := Limits{Daily: n + 10, Monthly: n + 10}
			if _, ok, err := c.Take(ctx, subject, limits, n, edgeNow); err != nil || !ok {
				t.Fatalf("take of %d: ok = %v, err = %v", n, ok, err)
			}
			st, err := c.Peek(ctx, subject, limits, edgeNow)
			if err != nil {
				t.Fatal(err)
			}
			if st.Windows[0].Used != n || st.Windows[1].Used != n {
				t.Errorf("counted %d, read back %d and %d", n, st.Windows[0].Used, st.Windows[1].Used)
			}
			if st.Windows[0].Remaining != 10 || st.Windows[1].Remaining != 10 {
				t.Errorf("after %d the remaining are %d and %d, want 10", n, st.Windows[0].Remaining, st.Windows[1].Remaining)
			}
		}
		// A subject that was never counted has used nothing.
		st, err := c.Peek(ctx, "never", Limits{Daily: 5000, Monthly: 50000}, edgeNow)
		if err != nil || st.Windows[0].Used != 0 || st.Windows[0].Remaining != 5000 {
			t.Fatalf("an unknown subject: %v, %+v", err, st.Windows[0])
		}
	})
}

func TestTheCounterInTheProcessHoldsTheSubjectsItIsToldTo(t *testing.T) {
	ctx := context.Background()
	for _, max := range []int{0, -1} {
		m := NewMemory(max)
		for _, s := range []string{"a", "b", "c", "d"} {
			_, _, _ = m.Take(ctx, s, Limits{Daily: 10}, 1, edgeNow)
		}
		if subs, _ := m.Subjects(ctx, edgeNow); len(subs) != 4 {
			t.Errorf("a limit of %d subjects holds %d, want it to be the default and hold 4", max, len(subs))
		}
	}
	// The one that is dropped is the one that has gone longest without being counted.
	m := NewMemory(2)
	_, _, _ = m.Take(ctx, "a", Limits{Daily: 10}, 1, edgeNow)
	_, _, _ = m.Take(ctx, "b", Limits{Daily: 10}, 1, edgeNow.Add(time.Minute))
	_, _, _ = m.Take(ctx, "a", Limits{Daily: 10}, 1, edgeNow.Add(2*time.Minute))
	_, _, _ = m.Take(ctx, "c", Limits{Daily: 10}, 1, edgeNow.Add(3*time.Minute))
	subs, _ := m.Subjects(ctx, edgeNow.Add(3*time.Minute))
	got := map[string]bool{}
	for _, s := range subs {
		got[s] = true
	}
	if len(got) != 2 || !got["a"] || !got["c"] {
		t.Fatalf("after b went longest without a count, the subjects are %v", subs)
	}
	// A subject that is there is not dropped to make room for itself.
	_, _, _ = m.Take(ctx, "a", Limits{Daily: 10}, 1, edgeNow.Add(4*time.Minute))
	_, _, _ = m.Take(ctx, "c", Limits{Daily: 10}, 1, edgeNow.Add(5*time.Minute))
	if subs, _ := m.Subjects(ctx, edgeNow.Add(5*time.Minute)); len(subs) != 2 {
		t.Fatalf("counting the subjects that are held dropped one: %v", subs)
	}
}

func TestOnlyASubjectThatWasCountedThisMonthIsListed(t *testing.T) {
	ctx := context.Background()
	m := NewMemory(100)
	_, _, _ = m.Take(ctx, "counted", Limits{Daily: 10}, 1, edgeNow)
	// A batch that does not fit is refused whole: the subject is known, and has used nothing.
	if _, ok, _ := m.Take(ctx, "refused", Limits{Daily: 1}, 5, edgeNow); ok {
		t.Fatal("a batch over the limit was counted")
	}
	subs, _ := m.Subjects(ctx, edgeNow)
	if len(subs) != 1 || subs[0] != "counted" {
		t.Fatalf("the subjects of the month are %v, want only counted", subs)
	}
	if subs, _ := m.Subjects(ctx, edgeNow.AddDate(0, 0, 3)); len(subs) != 1 {
		t.Fatalf("three days later, in the same month: %v", subs)
	}
	if subs, _ := m.Subjects(ctx, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)); len(subs) != 0 {
		t.Fatalf("in the next month: %v", subs)
	}
	if subs, _ := m.Subjects(ctx, time.Date(2026, 10, 31, 23, 59, 59, 0, time.UTC)); len(subs) != 0 {
		t.Fatalf("in the month before: %v", subs)
	}
}

// With Redis gone, what a counter does is a choice of the deployment: say so, or go on in the process.
func TestPeekAndResetWhenRedisIsGone(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	mr.SetTime(edgeNow)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = client.Close() }()
	limits := Limits{Daily: 10, Monthly: 100}

	fallback := NewMemory(10)
	_, _, _ = fallback.Take(ctx, "a", limits, 4, edgeNow)
	withFallback := NewRedis(client, RedisOptions{FailOpen: true, Fallback: fallback})
	failOpen := NewRedis(client, RedisOptions{FailOpen: true})
	failClosed := NewRedis(client, RedisOptions{Fallback: fallback})

	// With Redis there, a reset clears Redis and the fallback both.
	_, _, _ = withFallback.Take(ctx, "b", limits, 3, edgeNow)
	_, _, _ = fallback.Take(ctx, "b", limits, 2, edgeNow)
	if err := withFallback.Reset(ctx, "b", edgeNow); err != nil {
		t.Fatal(err)
	}
	if st, _ := fallback.Peek(ctx, "b", limits, edgeNow); st.Windows[0].Used != 0 {
		t.Errorf("a reset left %d in the fallback", st.Windows[0].Used)
	}
	if st, _ := withFallback.Peek(ctx, "b", limits, edgeNow); st.Windows[0].Used != 0 {
		t.Errorf("a reset left %d in Redis", st.Windows[0].Used)
	}

	mr.Close()

	st, err := withFallback.Peek(ctx, "a", limits, edgeNow)
	if err != nil || st.Windows[0].Used != 4 {
		t.Errorf("fail-open with a fallback reads the fallback: %v, %+v", err, st.Windows)
	}
	if _, err := failOpen.Peek(ctx, "a", limits, edgeNow); err == nil {
		t.Error("fail-open with no fallback has nothing to read and says so")
	}
	if _, err := failClosed.Peek(ctx, "a", limits, edgeNow); err == nil {
		t.Error("fail-closed says so, even with a fallback")
	}
	for name, c := range map[string]*Redis{"fail-open": withFallback, "fail-closed": failClosed} {
		if err := c.Reset(ctx, "a", edgeNow); err == nil {
			t.Errorf("%s: a reset that did not reach Redis said nothing", name)
		}
	}
	if withFallback.Errors() != 2 || failOpen.Errors() != 1 || failClosed.Errors() != 2 {
		t.Errorf("errors counted: %d, %d, %d; want 2, 1, 2", withFallback.Errors(), failOpen.Errors(), failClosed.Errors())
	}
	if st, _ := fallback.Peek(ctx, "a", limits, edgeNow); st.Windows[0].Used != 4 {
		t.Errorf("a reset that failed cleared the fallback: %d", st.Windows[0].Used)
	}
}
