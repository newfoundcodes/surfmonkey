package api

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/soak"
)

// TestSoakSmoke runs the soak harness for a few seconds so the tooling
// itself stays healthy; the real runs are `make soak` and `make chaos`.
func TestSoakSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	h := startAPIWith(t, func(c *config.Config) { c.Security.MaxConcurrentRequests = 4; c.Jobs.Workers = 1 })
	rep, err := soak.Run(context.Background(), soak.Options{
		Client:      &soak.Client{Base: h.base, HTTP: h.client, Site: h.site},
		Concurrency: 2,
		Duration:    6 * time.Second,
		Sample:      2 * time.Second,
		WarmUp:      time.Second,
		Cooldown:    2 * time.Second,
		BrowserExe:  h.srv.engine.ExecPath(),
		Sessions:    h.srv.engine.Sessions.Count,
		Log:         t.Logf,
		Thresholds:  soak.Thresholds{Goroutines: 60, FDs: 60, Browsers: 2},
	})
	if rep == nil {
		t.Fatal(err)
	}
	if testing.Verbose() {
		rep.Write(os.Stdout)
	}
	if err != nil {
		t.Fatal(err)
	}
	if rep.Requests < 5 || len(rep.ByKind) < 3 || len(rep.Samples) < 3 {
		t.Fatalf("thin run: %d requests, %d kinds, %d samples", rep.Requests, len(rep.ByKind), len(rep.Samples))
	}
}
