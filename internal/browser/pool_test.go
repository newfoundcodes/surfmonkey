package browser

import (
	"context"
	"io"
	"log/slog"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func poolEngine(t *testing.T, mutate func(*config.Config)) *Engine {
	t.Helper()
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if !bundled.Available() {
		if _, err := FindExecutable(""); err != nil {
			t.Skipf("no browser available: %v", err)
		}
	}
	cfg := config.Default()
	cfg.Browser.NoSandbox = true
	cfg.Browser.StartupTimeout = config.Duration(60 * time.Second)
	mutate(cfg)
	eng, err := New(Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("start engine: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = eng.Stop(ctx)
	})
	return eng
}

func TestIntegrationElasticPool(t *testing.T) {
	eng := poolEngine(t, func(c *config.Config) {
		c.Browser.PoolSize = 1
		c.Browser.MaxPoolSize = 2
		c.Browser.MaxPagesPerBrowser = 1
		c.Browser.IdleRetireAfter = config.Duration(time.Second)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	s1, err := eng.Sessions.Create(ctx, SessionOptions{Name: "a"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s1.NewPage(ctx, PageOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(eng.Instances()) != 1 {
		t.Fatalf("instances %d", len(eng.Instances()))
	}
	// The single process is full: the second session grows the pool.
	s2, err := eng.Sessions.Create(ctx, SessionOptions{Name: "b"}, false)
	if err != nil {
		t.Fatalf("second session: %v", err)
	}
	if _, err := s2.NewPage(ctx, PageOptions{}); err != nil {
		t.Fatalf("page on grown pool: %v", err)
	}
	if n := len(eng.Instances()); n != 2 {
		t.Fatalf("pool did not grow: %d", n)
	}
	if eng.Stats.PoolGrowths.Load() != 1 {
		t.Fatalf("growth counter %d", eng.Stats.PoolGrowths.Load())
	}
	// Beyond the maximum the limit error is returned.
	s3, err := eng.Sessions.Create(ctx, SessionOptions{Name: "c"}, false)
	if err == nil {
		_ = eng.Sessions.Close(s3.ID, "x")
		t.Fatal("expected the pool to be exhausted")
	}
	if AsError(err).Code != CodeLimitExceeded {
		t.Fatalf("unexpected error %v", err)
	}
	// Closing the second session leaves the extra process idle; it retires.
	_ = eng.Sessions.Close(s2.ID, "done")
	deadline := time.Now().Add(30 * time.Second)
	for len(eng.Instances()) > 1 && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if n := len(eng.Instances()); n != 1 {
		t.Fatalf("idle process not retired: %d", n)
	}
	if eng.Stats.PoolShrinks.Load() != 1 {
		t.Fatalf("shrink counter %d", eng.Stats.PoolShrinks.Load())
	}
	// The remaining instance still works.
	if _, err := s1.NewPage(ctx, PageOptions{}); err == nil {
		t.Fatal("expected the page limit of the remaining process to hold")
	}
	_ = eng.Sessions.Close(s1.ID, "done")
	s4, err := eng.Sessions.Create(ctx, SessionOptions{Name: "d"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s4.NewPage(ctx, PageOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationDrainAndHostRules(t *testing.T) {
	srv := testServer(t)
	eng := poolEngine(t, func(c *config.Config) {
		c.Browser.RecycleAfter = config.Duration(2 * time.Second)
		c.Browser.HostRules = []string{"MAP surfmonkey.test " + hostPort(srv.URL)}
		if runtime.GOOS == "linux" {
			c.Browser.MaxRSSMB = 1 // everything exceeds 1 MiB: forces draining
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	sess, err := eng.Sessions.Create(ctx, SessionOptions{Name: "rules"}, false)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := sess.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Host rules resolve a made-up name to the test server.
	nav, err := pg.Navigate(ctx, NavigateOptions{URL: "http://surfmonkey.test/other"})
	if err != nil {
		t.Fatalf("host rule navigation: %v", err)
	}
	if nav.Status != 200 {
		t.Fatalf("status %d", nav.Status)
	}
	first := eng.Instances()[0]
	// The instance drains (memory or age) and is replaced once idle.
	deadline := time.Now().Add(30 * time.Second)
	for !first.Draining() && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if !first.Draining() {
		t.Fatal("instance did not start draining")
	}
	if runtime.GOOS == "linux" && first.RSSBytes() == 0 {
		t.Fatal("rss not measured")
	}
	// While draining, new sessions are refused until the replacement runs.
	_ = eng.Sessions.Close(sess.ID, "done")
	deadline = time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		insts := eng.Instances()
		if len(insts) == 1 && insts[0] != first && insts[0].Healthy() {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	insts := eng.Instances()
	if len(insts) != 1 || insts[0] == first {
		t.Fatalf("instance not replaced: %+v", insts)
	}
	if eng.Stats.Restarts.Load() == 0 {
		t.Fatal("restart counter not incremented")
	}
	// The replacement serves requests again.
	s2, err := eng.Sessions.Create(ctx, SessionOptions{Name: "after"}, false)
	if err != nil {
		t.Fatalf("session after replacement: %v", err)
	}
	if _, err := s2.NewPage(ctx, PageOptions{}); err != nil {
		t.Fatal(err)
	}
}

func hostPort(rawURL string) string {
	i := len("http://")
	return rawURL[i:]
}
