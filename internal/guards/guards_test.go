package guards

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGuardSamplesAndTrips(t *testing.T) {
	dir := t.TempDir()
	var rss int64
	g := New(Options{
		Interval:     time.Hour,
		Paths:        []Path{{Name: "data", Path: dir}, {Name: "missing", Path: filepath.Join(dir, "not", "yet")}},
		MinFreeBytes: 1,
		BrowserRSS:   func() int64 { return rss },
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	st := g.Status()
	if !st.OK || len(st.Disks) != 2 || st.Disks[0].FreeBytes <= 0 || st.Disks[1].Error != "" {
		t.Fatalf("baseline: %+v", st)
	}
	// An impossible threshold trips the disk guard; a missing directory is
	// judged by its nearest existing parent.
	g.opts.MinFreeBytes = 1 << 62
	st = g.Sample()
	if st.OK || len(st.Reasons) != 2 || !st.Disks[0].Tripped || !strings.Contains(st.Reasons[0], "data:") {
		t.Fatalf("disk guard: %+v", st)
	}
	g.opts.MinFreeBytes = 1
	g.opts.MinFreePercent = 100
	if st = g.Sample(); st.OK || !strings.Contains(st.Reasons[0], "% free") {
		t.Fatalf("percent guard: %+v", st)
	}
	g.opts.MinFreePercent = 0
	g.opts.MaxBrowserRSS = 100
	rss = 200
	if st = g.Sample(); st.OK || !st.BrowserRSSTripped || st.BrowserRSSBytes != 200 || !strings.Contains(st.Reasons[0], "browser memory") {
		t.Fatalf("memory guard: %+v", st)
	}
	rss = 50
	if st = g.Sample(); !st.OK || st.BrowserRSSTripped {
		t.Fatalf("memory guard did not clear: %+v", st)
	}
	g.Start()
	g.Stop()
}

// TestDirectoryUsage measures only the paths marked as owned.
func TestDirectoryUsage(t *testing.T) {
	owned, shared := t.TempDir(), t.TempDir()
	for _, d := range []string{owned, shared} {
		if err := os.WriteFile(filepath.Join(d, "a.bin"), make([]byte, 1500), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g := New(Options{
		Interval: time.Hour,
		Paths:    []Path{{Name: "downloads", Path: owned, Usage: true}, {Name: "data", Path: shared}},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	st := g.Status()
	if st.Disks[0].UsedBytes != 1500 || st.Disks[0].Files != 1 {
		t.Fatalf("owned directory: %+v", st.Disks[0])
	}
	if st.Disks[1].UsedBytes != 0 || st.Disks[1].Files != 0 {
		t.Fatalf("a directory that is not marked is walked: %+v", st.Disks[1])
	}
}

func TestDefaultPathsAndHumanBytes(t *testing.T) {
	ps := DefaultPaths("/tmp/dl", "", "/tmp/browser")
	if len(ps) < 2 || ps[0].Name != "downloads" || ps[1].Name != "browser" {
		t.Fatalf("paths: %+v", ps)
	}
	for in, want := range map[int64]string{512: "512 B", 1536: "1.5 KiB", 3 << 30: "3.0 GiB"} {
		if got := humanBytes(in); got != want {
			t.Fatalf("humanBytes(%d)=%s want %s", in, got, want)
		}
	}
}

// TestReconfigure applies new thresholds to a running guard.
func TestReconfigure(t *testing.T) {
	dir := t.TempDir()
	g := New(Options{Interval: time.Hour, Paths: []Path{{Name: "data", Path: dir}}, MinFreeBytes: 1, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if st := g.Sample(); !st.OK {
		t.Fatalf("baseline: %+v", st)
	}
	g.Reconfigure(Options{Paths: []Path{{Name: "data", Path: dir}}, MinFreeBytes: 1 << 62})
	if st := g.Sample(); st.OK || !st.Disks[0].Tripped {
		t.Fatalf("new threshold not applied: %+v", st)
	}
	g.Reconfigure(Options{Paths: []Path{{Name: "data", Path: dir}}, MinFreeBytes: 1, MaxBrowserRSS: 10})
	if st := g.Sample(); !st.OK || st.BrowserRSSLimit != 10 {
		t.Fatalf("threshold not relaxed: %+v", st)
	}
	// Reconfiguring while the sampler runs is race free (run with -race).
	g.Start()
	for i := 0; i < 100; i++ {
		g.Reconfigure(Options{Paths: []Path{{Name: "data", Path: dir}}, MinFreeBytes: int64(i)})
		g.Sample()
	}
	g.Stop()
}
