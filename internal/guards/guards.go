// Package guards watches the resources a browser farm runs out of first —
// free disk under the download, state and browser directories, shared
// memory, and the resident memory of the browser processes — and turns
// shortages into a readiness failure and a refusal of new work before the
// kernel's OOM killer or a full disk does it less gracefully.
package guards

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Path is a directory to watch.
type Path struct {
	Name string // short label (downloads, data, browser, shm)
	Path string
	// Usage reports the bytes and files the directory holds. Set it only
	// for directories Surfmonkey owns: the walk would otherwise count
	// whatever else lives on the same path (a shared temporary directory).
	Usage bool
	// MinFreeBytes and MinFreePercent override the global thresholds for
	// this path when non-zero; a negative value disables that threshold.
	MinFreeBytes   int64
	MinFreePercent float64
}

// Options configure a Guard.
type Options struct {
	Interval       time.Duration
	Paths          []Path
	MinFreeBytes   int64
	MinFreePercent float64
	// MaxBrowserRSS trips the memory guard when the browser process trees
	// together hold more resident memory than this (0 disables).
	MaxBrowserRSS int64
	// BrowserRSS returns the current resident memory of the browser pool.
	BrowserRSS func() int64
	// OnSample is called with every sample (metrics hook).
	OnSample func(Status)
	Logger   *slog.Logger
}

// DiskStatus is the last sample of one watched path.
type DiskStatus struct {
	Name        string  `json:"name" doc:"Label of the watched directory (downloads, data, browser, shm or a configured path)."`
	Path        string  `json:"path" doc:"Directory."`
	FreeBytes   int64   `json:"freeBytes" doc:"Bytes available to the service."`
	TotalBytes  int64   `json:"totalBytes" doc:"Size of the filesystem."`
	FreePercent float64 `json:"freePercent" doc:"Free space as a percentage of the filesystem."`
	MinBytes    int64   `json:"minBytes,omitempty" doc:"Threshold in bytes."`
	MinPercent  float64 `json:"minPercent,omitempty" doc:"Threshold in percent."`
	Tripped     bool    `json:"tripped" doc:"Free space is below a threshold."`
	Error       string  `json:"error,omitempty" doc:"The path could not be inspected."`
	// UsedBytes and Files are what the directory itself holds (downloads
	// and the data directory), as opposed to the filesystem around it.
	UsedBytes int64 `json:"usedBytes,omitempty" doc:"Bytes held by the directory's own files (downloads and data only)."`
	Files     int64 `json:"files,omitempty" doc:"Files in the directory (downloads and data only)."`
}

// Status is the last sample.
type Status struct {
	OK                bool         `json:"ok" doc:"No guard is tripped."`
	Reasons           []string     `json:"reasons,omitempty" doc:"Human readable reasons for refusing new work."`
	Disks             []DiskStatus `json:"disks" doc:"Watched directories."`
	BrowserRSSBytes   int64        `json:"browserRssBytes" doc:"Resident memory of all browser process trees."`
	BrowserRSSLimit   int64        `json:"browserRssLimitBytes,omitempty" doc:"Configured limit."`
	BrowserRSSTripped bool         `json:"browserRssTripped" doc:"The browser memory guard is tripped."`
	SampledAt         time.Time    `json:"sampledAt" doc:"When the sample was taken."`
}

// Guard samples the resources periodically.
type Guard struct {
	opts    Options
	optMu   sync.RWMutex // guards the thresholds and paths of opts (Reconfigure)
	log     *slog.Logger
	mu      sync.RWMutex
	status  Status
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	started sync.Once
	running bool
}

// New creates a guard and takes a first sample synchronously, so Status is
// meaningful before Start.
func New(opts Options) *Guard {
	if opts.Interval <= 0 {
		opts.Interval = 5 * time.Second
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	g := &Guard{opts: opts, log: opts.Logger.With("component", "guards"), stop: make(chan struct{}), done: make(chan struct{})}
	g.Sample()
	return g
}

// Start begins periodic sampling; calling it twice is harmless.
func (g *Guard) Start() {
	g.started.Do(func() {
		g.mu.Lock()
		g.running = true
		g.mu.Unlock()
		go func() {
			defer close(g.done)
			t := time.NewTicker(g.opts.Interval)
			defer t.Stop()
			for {
				select {
				case <-g.stop:
					return
				case <-t.C:
					g.Sample()
				}
			}
		}()
	})
}

// Stop ends sampling and waits for the sampler; a guard that was never
// started returns at once.
func (g *Guard) Stop() {
	g.once.Do(func() { close(g.stop) })
	g.mu.RLock()
	running := g.running
	g.mu.RUnlock()
	if running {
		<-g.done
	}
}

// Status returns the last sample.
func (g *Guard) Status() Status {
	g.mu.RLock()
	defer g.mu.RUnlock()
	st := g.status
	st.Disks = append([]DiskStatus(nil), g.status.Disks...)
	st.Reasons = append([]string(nil), g.status.Reasons...)
	return st
}

// OK reports whether new work may start.
func (g *Guard) OK() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.status.OK
}

// Reasons returns why new work is refused (empty when OK).
func (g *Guard) Reasons() []string {
	return g.Status().Reasons
}

// Reconfigure replaces the watched paths and the thresholds; the sampling
// interval, the memory reader and the sample hook stay as they were. The
// next sample uses the new values, so call Sample to see their effect now.
func (g *Guard) Reconfigure(o Options) {
	g.optMu.Lock()
	g.opts.Paths = o.Paths
	g.opts.MinFreeBytes = o.MinFreeBytes
	g.opts.MinFreePercent = o.MinFreePercent
	g.opts.MaxBrowserRSS = o.MaxBrowserRSS
	g.optMu.Unlock()
}

// options returns a snapshot of the options for one sample.
func (g *Guard) options() Options {
	g.optMu.RLock()
	defer g.optMu.RUnlock()
	return g.opts
}

// Sample inspects every resource now and returns the result.
func (g *Guard) Sample() Status {
	o := g.options()
	st := Status{OK: true, SampledAt: time.Now()}
	seen := map[string]bool{}
	for _, p := range o.Paths {
		if p.Path == "" {
			continue
		}
		clean := filepath.Clean(p.Path)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		// Per-path thresholds override the global ones; a negative value
		// switches that threshold off for the path.
		ds := DiskStatus{Name: p.Name, Path: clean, MinBytes: o.MinFreeBytes, MinPercent: o.MinFreePercent}
		if p.MinFreeBytes != 0 {
			ds.MinBytes = max(p.MinFreeBytes, 0)
		}
		if p.MinFreePercent != 0 {
			ds.MinPercent = max(p.MinFreePercent, 0)
		}
		probe := clean
		if _, err := os.Stat(probe); err != nil {
			// The directory may be created lazily; judge its parent.
			probe = nearestExisting(probe)
		}
		free, total, err := diskFree(probe)
		if err != nil {
			ds.Error = err.Error()
			st.Disks = append(st.Disks, ds)
			continue
		}
		ds.FreeBytes, ds.TotalBytes = int64(free), int64(total) //nolint:gosec // sizes fit in int64 on every supported platform
		if total > 0 {
			ds.FreePercent = float64(free) / float64(total) * 100
		}
		switch {
		case ds.MinBytes > 0 && ds.FreeBytes < ds.MinBytes:
			ds.Tripped = true
			st.Reasons = append(st.Reasons, fmt.Sprintf("%s: %s free on %s, minimum %s", p.Name, humanBytes(ds.FreeBytes), clean, humanBytes(ds.MinBytes)))
		case ds.MinPercent > 0 && total > 0 && ds.FreePercent < ds.MinPercent:
			ds.Tripped = true
			st.Reasons = append(st.Reasons, fmt.Sprintf("%s: %.1f%% free on %s, minimum %.1f%%", p.Name, ds.FreePercent, clean, ds.MinPercent))
		}
		if p.Usage {
			ds.UsedBytes, ds.Files = dirUsage(clean)
		}
		st.Disks = append(st.Disks, ds)
	}
	if o.BrowserRSS != nil {
		st.BrowserRSSBytes = o.BrowserRSS()
	}
	st.BrowserRSSLimit = o.MaxBrowserRSS
	if o.MaxBrowserRSS > 0 && st.BrowserRSSBytes > o.MaxBrowserRSS {
		st.BrowserRSSTripped = true
		st.Reasons = append(st.Reasons, fmt.Sprintf("browser memory: %s resident, limit %s", humanBytes(st.BrowserRSSBytes), humanBytes(o.MaxBrowserRSS)))
	}
	st.OK = len(st.Reasons) == 0
	g.mu.Lock()
	wasOK := g.status.OK || g.status.SampledAt.IsZero()
	g.status = st
	g.mu.Unlock()
	if wasOK && !st.OK {
		g.log.Warn("resource guard tripped; new browser work is refused until it clears", "reasons", strings.Join(st.Reasons, "; "))
	} else if !wasOK && st.OK {
		g.log.Info("resource guard cleared; accepting new work again")
	}
	if o.OnSample != nil {
		o.OnSample(st)
	}
	return st
}

// dirUsage sums the files under dir; the walk stops after maxUsageFiles
// entries so a huge directory cannot stall the sampler.
const maxUsageFiles = 200000

func dirUsage(dir string) (bytes, files int64) {
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // a file that vanished while walking is not counted
		}
		files++
		bytes += info.Size()
		if files >= maxUsageFiles {
			return filepath.SkipAll
		}
		return nil
	})
	return bytes, files
}

// nearestExisting walks up until a directory exists.
func nearestExisting(path string) string {
	for {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

// DefaultPaths returns the directories every deployment should watch:
// downloads, state, the unpacked browser and, on Linux, /dev/shm.
func DefaultPaths(downloads, data, browserDir string) []Path {
	var out []Path
	add := func(name, p string) {
		if strings.TrimSpace(p) == "" {
			return
		}
		out = append(out, Path{Name: name, Path: p})
	}
	add("downloads", downloads)
	add("data", data)
	add("browser", browserDir)
	if runtime.GOOS == "linux" {
		if st, err := os.Stat("/dev/shm"); err == nil && st.IsDir() {
			out = append(out, Path{Name: "shm", Path: "/dev/shm"})
		}
	}
	return out
}

// SortedReasons returns the reasons in a stable order for comparisons.
func (s Status) SortedReasons() []string {
	out := append([]string(nil), s.Reasons...)
	sort.Strings(out)
	return out
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
