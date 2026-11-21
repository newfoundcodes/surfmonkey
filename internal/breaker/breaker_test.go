package breaker

import (
	"errors"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestBreakerTripsBacksOffAndRecovers(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)}
	b := New(Config{Window: time.Minute, MinRequests: 4, FailureRatio: 0.5, Cooldown: 10 * time.Second, MaxCooldown: 40 * time.Second, Exempt: []string{"*.trusted.test"}}, c.now)

	// Below the minimum sample size nothing trips, however bad the ratio.
	for i := 0; i < 3; i++ {
		b.Record("slow.test:443", true, "timeout")
		if err := b.Allow("slow.test"); err != nil {
			t.Fatalf("tripped early: %v", err)
		}
	}
	b.Record("slow.test", false, "")
	if st := b.Status("slow.test"); st.Requests != 4 || st.Failures != 3 || st.State != Open {
		t.Fatalf("after 4 samples: %+v", st)
	}
	err := b.Allow("slow.test")
	var oe *OpenError
	if !errors.As(err, &oe) || oe.RetryAfter != 10*time.Second || oe.Host != "slow.test" || oe.LastReason != "timeout" {
		t.Fatalf("short-circuit: %v", err)
	}
	if trips, shorts := b.Counters(); trips != 1 || shorts != 1 || b.OpenCount() != 1 {
		t.Fatalf("counters: %d %d %d", trips, shorts, b.OpenCount())
	}

	// After the cooldown one probe passes, a second is refused until the
	// probe reports back; a failing probe reopens with a doubled cooldown.
	c.t = c.t.Add(10 * time.Second)
	if err := b.Allow("slow.test"); err != nil {
		t.Fatalf("probe refused: %v", err)
	}
	if err := b.Allow("slow.test"); err == nil {
		t.Fatal("second probe must wait")
	}
	b.Record("slow.test", true, "net::ERR_CONNECTION_RESET")
	if err := b.Allow("slow.test"); !errors.As(err, &oe) || oe.RetryAfter != 20*time.Second || oe.Trips != 2 {
		t.Fatalf("reopen: %v", err)
	}
	c.t = c.t.Add(20 * time.Second)
	_ = b.Allow("slow.test")
	b.Record("slow.test", true, "timeout")
	if err := b.Allow("slow.test"); !errors.As(err, &oe) || oe.RetryAfter != 40*time.Second {
		t.Fatalf("third cooldown should be capped at 40s: %v", err)
	}
	// A successful probe closes the circuit and the history starts over.
	c.t = c.t.Add(40 * time.Second)
	_ = b.Allow("slow.test")
	b.Record("slow.test", false, "")
	if st := b.Status("slow.test"); st.State != Closed || st.Requests != 1 || st.Failures != 0 || st.Trips != 3 {
		t.Fatalf("after recovery: %+v", st)
	}
	if err := b.Allow("slow.test"); err != nil {
		t.Fatal(err)
	}
	// Sliding window: old failures age out.
	for i := 0; i < 3; i++ {
		b.Record("flaky.test", true, "timeout")
	}
	c.t = c.t.Add(2 * time.Minute)
	b.Record("flaky.test", false, "")
	if st := b.Status("flaky.test"); st.Requests != 1 || st.Failures != 0 {
		t.Fatalf("window did not slide: %+v", st)
	}
	// Exempt hosts never trip and never appear.
	for i := 0; i < 10; i++ {
		b.Record("api.trusted.test", true, "timeout")
	}
	if err := b.Allow("api.trusted.test"); err != nil || !b.Status("api.trusted.test").Exempt {
		t.Fatalf("exempt host tripped: %v", err)
	}
	if _, err := b.Trip("api.trusted.test", time.Minute); !errors.Is(err, ErrExempt) {
		t.Fatalf("trip exempt: %v", err)
	}
	// Manual trips and resets.
	st, err := b.Trip("bad.test", time.Minute)
	if err != nil || st.State != Open || !st.Manual {
		t.Fatalf("manual trip: %v %+v", err, st)
	}
	if err := b.Allow("bad.test"); !errors.As(err, &oe) || !oe.Manual {
		t.Fatalf("manual open: %v", err)
	}
	hosts := b.Hosts()
	if len(hosts) != 3 || hosts[0].Host != "bad.test" || hosts[0].State != Open {
		t.Fatalf("hosts: %+v", hosts)
	}
	if !b.Reset("bad.test") || b.Allow("bad.test") != nil || b.Reset("bad.test") {
		t.Fatal("reset")
	}
	if n := b.ResetAll(); n != 2 || len(b.Hosts()) != 0 {
		t.Fatalf("reset all: %d", n)
	}
}

func TestBreakerBoundsHosts(t *testing.T) {
	b := New(Config{MaxHosts: 2, MinRequests: 1, FailureRatio: 0.5}, nil)
	b.Record("a.test", true, "x")
	b.Record("b.test", false, "")
	b.Record("c.test", false, "") // healthy hosts are not worth evicting for
	if len(b.Hosts()) != 2 {
		t.Fatalf("hosts: %+v", b.Hosts())
	}
	b.Record("d.test", true, "x") // evicts the closed one, keeps the open one
	hosts := b.Hosts()
	if len(hosts) != 2 || hosts[0].Host != "a.test" || hosts[1].Host != "d.test" {
		t.Fatalf("eviction: %+v", hosts)
	}
	for in, want := range map[string]string{"Example.COM:443": "example.com", "example.com:8443": "example.com:8443", "[::1]:80": "::1", "[::1]": "::1", "localhost": "localhost"} {
		if got := normalise(in); got != want {
			t.Fatalf("normalise(%q) = %q, want %q", in, got, want)
		}
	}
}
