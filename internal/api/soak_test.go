//go:build soak

package api

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/soak"
)

// TestSoak drives a server with mixed traffic for SURFMONKEY_SOAK_DURATION
// (default 10m) and fails on leaks or an error rate above 2%:
//
//	make soak                        # 10 minutes
//	SURFMONKEY_SOAK_DURATION=4h make soak
func TestSoak(t *testing.T) {
	duration := 10 * time.Minute
	if v := os.Getenv("SURFMONKEY_SOAK_DURATION"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			t.Fatalf("SURFMONKEY_SOAK_DURATION: %v", err)
		}
		duration = d
	}
	concurrency := 6
	if v, err := strconv.Atoi(os.Getenv("SURFMONKEY_SOAK_CONCURRENCY")); err == nil && v > 0 {
		concurrency = v
	}
	h := startAPIWith(t, func(c *config.Config) {
		c.Browser.PoolSize = 2
		c.Security.MaxConcurrentRequests = concurrency + 2
		c.Sessions.Max = concurrency * 2
		c.Jobs.Workers = 2
		c.Limits.Breaker.Enabled = false
	})
	t.Logf("soak: %s with %d clients against %s", duration, concurrency, h.base)
	rep, err := soak.Run(context.Background(), soak.Options{
		Client:      &soak.Client{Base: h.base, HTTP: h.client, Site: h.site},
		Concurrency: concurrency,
		Duration:    duration,
		Sample:      30 * time.Second,
		Cooldown:    15 * time.Second,
		BrowserExe:  h.srv.engine.ExecPath(),
		Sessions:    h.srv.engine.Sessions.Count,
		Log:         t.Logf,
	})
	if rep != nil {
		rep.Write(os.Stdout)
	}
	if err != nil {
		t.Fatal(err)
	}
}
