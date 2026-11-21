// Package soak drives a running server with mixed traffic for a long time
// and watches the process for leaks: goroutines, file descriptors, browser
// processes, heap and resident memory. `make soak` runs it for hours, the
// chaos suite reuses the traffic and the samplers while it injects faults.
package soak

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/tabwriter"
	"time"
)

// Sample is one observation of the process.
type Sample struct {
	At         time.Time `json:"at"`
	Goroutines int       `json:"goroutines"`
	FDs        int       `json:"fds"`       // open descriptors (-1 when not measurable)
	Browsers   int       `json:"browsers"`  // live browser processes under this process
	HeapBytes  uint64    `json:"heapBytes"` // heap in use after the last GC
	RSSBytes   int64     `json:"rssBytes"`  // resident memory of this process (-1 when unknown)
	Sessions   int       `json:"sessions"`  // live sessions (from /health)
	Requests   int64     `json:"requests"`  // traffic requests so far
	Errors     int64     `json:"errors"`    // traffic errors so far
}

// Snapshot measures the process now. browserExe names the browser binary
// so its processes can be told apart from other children.
func Snapshot(browserExe string) Sample {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return Sample{At: time.Now(), Goroutines: runtime.NumGoroutine(), FDs: openFDs(), Browsers: browserProcesses(browserExe), HeapBytes: ms.HeapInuse, RSSBytes: rssBytes()}
}

func openFDs() int {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return -1
	}
	return len(entries)
}

func rssBytes() int64 {
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return -1
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return -1
	}
	pages, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return -1
	}
	return pages * int64(os.Getpagesize())
}

// browserProcesses counts processes descending from this one whose
// executable is the browser (or any descendant when browserExe is empty).
func browserProcesses(browserExe string) int {
	procs, err := os.ReadDir("/proc")
	if err != nil {
		return -1
	}
	parents := map[int]int{}
	names := map[int]string{}
	for _, p := range procs {
		pid, err := strconv.Atoi(p.Name())
		if err != nil {
			continue
		}
		status, err := os.ReadFile(filepath.Join("/proc", p.Name(), "status"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(status), "\n") {
			if rest, ok := strings.CutPrefix(line, "PPid:"); ok {
				parents[pid], _ = strconv.Atoi(strings.TrimSpace(rest))
			}
		}
		if exe, err := os.Readlink(filepath.Join("/proc", p.Name(), "exe")); err == nil {
			names[pid] = exe
		} else if cmd, err := os.ReadFile(filepath.Join("/proc", p.Name(), "cmdline")); err == nil {
			names[pid] = string(bytes.SplitN(cmd, []byte{0}, 2)[0])
		}
	}
	self := os.Getpid()
	descends := func(pid int) bool {
		for depth := 0; depth < 32 && pid > 1; depth++ {
			parent := parents[pid]
			if parent == self {
				return true
			}
			pid = parent
		}
		return false
	}
	base := filepath.Base(browserExe)
	n := 0
	for pid, name := range names {
		if pid == self || !descends(pid) {
			continue
		}
		if base == "" || base == "." || strings.Contains(filepath.Base(name), base) || strings.Contains(name, browserExe) {
			n++
		}
	}
	return n
}

// Thresholds decide what counts as a leak when the last sample is compared
// with the baseline taken after warm-up, both measured at rest.
type Thresholds struct {
	Goroutines int     // absolute growth allowed (default 20)
	FDs        int     // absolute growth allowed (default 20)
	Browsers   int     // absolute growth allowed (default 0)
	HeapRatio  float64 // heap may grow to baseline × ratio (default 1.5)
	RSSRatio   float64 // RSS may grow to baseline × ratio (default 1.5)
}

func (t Thresholds) withDefaults() Thresholds {
	if t.Goroutines <= 0 {
		t.Goroutines = 20
	}
	if t.FDs <= 0 {
		t.FDs = 20
	}
	if t.HeapRatio <= 0 {
		t.HeapRatio = 1.5
	}
	if t.RSSRatio <= 0 {
		t.RSSRatio = 1.5
	}
	return t
}

// Report is the outcome of a run.
type Report struct {
	Started   time.Time `json:"started"`
	Duration  string    `json:"duration"`
	Requests  int64     `json:"requests"`
	Errors    int64     `json:"errors"`
	ByKind    map[string]*KindStats
	Samples   []Sample `json:"samples"`
	Baseline  Sample   `json:"baseline"`
	Final     Sample   `json:"final"`
	Leaks     []string `json:"leaks,omitempty"`
	Threshold Thresholds
}

// KindStats aggregates one request kind.
type KindStats struct {
	Count    int64         `json:"count"`
	Errors   int64         `json:"errors"`
	Total    time.Duration `json:"-"`
	Max      time.Duration `json:"-"`
	Statuses map[int]int64 `json:"statuses"`
}

// Compare fills Leaks from Baseline and Final.
func (r *Report) Compare() {
	t := r.Threshold.withDefaults()
	r.Threshold = t
	b, f := r.Baseline, r.Final
	if f.Goroutines-b.Goroutines > t.Goroutines {
		r.Leaks = append(r.Leaks, fmt.Sprintf("goroutines grew from %d to %d (allowed +%d)", b.Goroutines, f.Goroutines, t.Goroutines))
	}
	if b.FDs >= 0 && f.FDs >= 0 && f.FDs-b.FDs > t.FDs {
		r.Leaks = append(r.Leaks, fmt.Sprintf("open file descriptors grew from %d to %d (allowed +%d)", b.FDs, f.FDs, t.FDs))
	}
	if b.Browsers >= 0 && f.Browsers >= 0 && f.Browsers-b.Browsers > t.Browsers {
		r.Leaks = append(r.Leaks, fmt.Sprintf("browser processes grew from %d to %d (allowed +%d)", b.Browsers, f.Browsers, t.Browsers))
	}
	if b.HeapBytes > 0 && float64(f.HeapBytes) > float64(b.HeapBytes)*t.HeapRatio && f.HeapBytes-b.HeapBytes > 32<<20 {
		r.Leaks = append(r.Leaks, fmt.Sprintf("heap in use grew from %s to %s (allowed ×%.1f)", mbU(b.HeapBytes), mbU(f.HeapBytes), t.HeapRatio))
	}
	if b.RSSBytes > 0 && f.RSSBytes > 0 && float64(f.RSSBytes) > float64(b.RSSBytes)*t.RSSRatio && f.RSSBytes-b.RSSBytes > 64<<20 {
		r.Leaks = append(r.Leaks, fmt.Sprintf("resident memory grew from %s to %s (allowed ×%.1f)", mb(b.RSSBytes), mb(f.RSSBytes), t.RSSRatio))
	}
}

func mb(n int64) string   { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }
func mbU(n uint64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }

// Write prints the report as text.
func (r *Report) Write(w io.Writer) {
	fmt.Fprintf(w, "soak: %s, %d requests, %d errors\n", r.Duration, r.Requests, r.Errors)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "kind\tcount\terrors\tavg\tmax\tstatuses")
	kinds := make([]string, 0, len(r.ByKind))
	for k := range r.ByKind {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		st := r.ByKind[k]
		avg := time.Duration(0)
		if st.Count > 0 {
			avg = st.Total / time.Duration(st.Count)
		}
		codes := make([]string, 0, len(st.Statuses))
		for code, n := range st.Statuses {
			codes = append(codes, fmt.Sprintf("%d×%d", code, n))
		}
		sort.Strings(codes)
		fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%s\t%s\n", k, st.Count, st.Errors, avg.Round(time.Millisecond), st.Max.Round(time.Millisecond), strings.Join(codes, " "))
	}
	_ = tw.Flush()
	fmt.Fprintln(w, "samples:")
	tw = tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "time\tgoroutines\tfds\tbrowsers\theap\trss\tsessions\trequests\terrors")
	for _, s := range r.Samples {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\t%s\t%d\t%d\t%d\n", s.At.Format("15:04:05"), s.Goroutines, s.FDs, s.Browsers, mbU(s.HeapBytes), mb(s.RSSBytes), s.Sessions, s.Requests, s.Errors)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "baseline: goroutines=%d fds=%d browsers=%d heap=%s rss=%s\n", r.Baseline.Goroutines, r.Baseline.FDs, r.Baseline.Browsers, mbU(r.Baseline.HeapBytes), mb(r.Baseline.RSSBytes))
	fmt.Fprintf(w, "final:    goroutines=%d fds=%d browsers=%d heap=%s rss=%s\n", r.Final.Goroutines, r.Final.FDs, r.Final.Browsers, mbU(r.Final.HeapBytes), mb(r.Final.RSSBytes))
	if len(r.Leaks) == 0 {
		fmt.Fprintln(w, "no leaks detected")
	}
	for _, l := range r.Leaks {
		fmt.Fprintln(w, "LEAK:", l)
	}
}

// Client talks to the server under test.
type Client struct {
	Base   string
	APIKey string
	HTTP   *http.Client
	Site   string // URL of a page the browser may load
}

// Do performs a request and returns the status, body and duration.
func (c *Client) Do(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		js, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(js)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.APIKey != "" {
		req.Header.Set("X-API-Key", c.APIKey)
	}
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return resp.StatusCode, data, err
}

// Scenario is one kind of traffic.
type Scenario struct {
	Name   string
	Weight int
	// Run performs one iteration and reports the HTTP status of its main
	// request (0 on transport errors) and whether it counts as an error.
	Run func(ctx context.Context, c *Client, rng *rand.Rand) (status int, err error)
}

// DefaultScenarios is the mixed traffic: one-shots, sessions with page
// work, jobs and batches.
func DefaultScenarios() []Scenario {
	return []Scenario{
		{Name: "screenshot", Weight: 3, Run: func(ctx context.Context, c *Client, rng *rand.Rand) (int, error) {
			st, body, err := c.Do(ctx, "POST", "/api/v1/screenshot", map[string]any{"url": c.Site, "format": "png", "viewport": map[string]any{"width": 800 + rng.Intn(400), "height": 600}})
			return expect(st, body, err, 200)
		}},
		{Name: "pdf", Weight: 1, Run: func(ctx context.Context, c *Client, rng *rand.Rand) (int, error) {
			st, body, err := c.Do(ctx, "POST", "/api/v1/pdf", map[string]any{"url": c.Site})
			return expect(st, body, err, 200)
		}},
		{Name: "content", Weight: 3, Run: func(ctx context.Context, c *Client, rng *rand.Rand) (int, error) {
			st, body, err := c.Do(ctx, "POST", "/api/v1/content", map[string]any{"url": c.Site + "?n=" + strconv.Itoa(rng.Intn(1000))})
			return expect(st, body, err, 200)
		}},
		{Name: "html-render", Weight: 2, Run: func(ctx context.Context, c *Client, rng *rand.Rand) (int, error) {
			st, body, err := c.Do(ctx, "POST", "/api/v1/text", map[string]any{"html": "<h1>soak " + strconv.Itoa(rng.Int()) + "</h1><p>" + strings.Repeat("lorem ipsum ", rng.Intn(200)) + "</p>"})
			return expect(st, body, err, 200)
		}},
		{Name: "session", Weight: 2, Run: func(ctx context.Context, c *Client, rng *rand.Rand) (int, error) {
			st, body, err := c.Do(ctx, "POST", "/api/v1/sessions", map[string]any{"name": "soak", "ttl": 60000, "openPage": true, "url": c.Site})
			if st, err := expect(st, body, err, 201); err != nil {
				return st, err
			}
			var created struct {
				Session struct {
					ID string `json:"id"`
				} `json:"session"`
				Page struct {
					ID string `json:"id"`
				} `json:"page"`
			}
			if err := json.Unmarshal(body, &created); err != nil {
				return 201, err
			}
			base := "/api/v1/sessions/" + created.Session.ID
			defer func() {
				dctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_, _, _ = c.Do(dctx, "DELETE", base, nil)
			}()
			page := base + "/pages/" + created.Page.ID
			steps := []func() (int, []byte, error){
				func() (int, []byte, error) {
					return c.Do(ctx, "POST", page+"/evaluate", map[string]any{"expression": "document.title"})
				},
				func() (int, []byte, error) {
					return c.Do(ctx, "POST", page+"/navigate", map[string]any{"url": c.Site + "/other"})
				},
				func() (int, []byte, error) {
					return c.Do(ctx, "POST", page+"/screenshot", map[string]any{"format": "jpeg"})
				},
				func() (int, []byte, error) { return c.Do(ctx, "GET", base+"/cookies", nil) },
				func() (int, []byte, error) { return c.Do(ctx, "GET", base+"/storage-state", nil) },
			}
			for _, step := range steps {
				if st, err := expect(step()); err != nil {
					return st, err
				}
			}
			return 200, nil
		}},
		{Name: "job", Weight: 1, Run: func(ctx context.Context, c *Client, rng *rand.Rand) (int, error) {
			st, body, err := c.Do(ctx, "POST", "/api/v1/jobs", map[string]any{"type": "content", "request": map[string]any{"url": c.Site}})
			if st, err := expect(st, body, err, 202); err != nil {
				return st, err
			}
			var job struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(body, &job); err != nil {
				return 202, err
			}
			for i := 0; i < 200; i++ {
				st, body, err := c.Do(ctx, "GET", "/api/v1/jobs/"+job.ID, nil)
				if st, err := expect(st, body, err, 200); err != nil {
					return st, err
				}
				var doc struct {
					Status string `json:"status"`
				}
				_ = json.Unmarshal(body, &doc)
				switch doc.Status {
				case "succeeded":
					_, _, _ = c.Do(ctx, "DELETE", "/api/v1/jobs/"+job.ID, nil)
					return 200, nil
				case "failed", "canceled":
					return 200, fmt.Errorf("job %s", doc.Status)
				}
				select {
				case <-ctx.Done():
					return 0, ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}
			}
			return 200, fmt.Errorf("job did not finish")
		}},
		{Name: "batch", Weight: 1, Run: func(ctx context.Context, c *Client, rng *rand.Rand) (int, error) {
			op := map[string]any{"type": "content", "request": map[string]any{"url": c.Site}}
			st, body, err := c.Do(ctx, "POST", "/api/v1/batch", map[string]any{"operations": []any{op, op, op}, "concurrency": 2})
			if st, err := expect(st, body, err, 200); err != nil {
				return st, err
			}
			var out struct {
				Failed int `json:"failed"`
			}
			_ = json.Unmarshal(body, &out)
			if out.Failed > 0 {
				return 200, fmt.Errorf("%d batch operations failed", out.Failed)
			}
			return 200, nil
		}},
		{Name: "health", Weight: 1, Run: func(ctx context.Context, c *Client, rng *rand.Rand) (int, error) {
			st, body, err := c.Do(ctx, "GET", "/health", nil)
			return expect(st, body, err, 200)
		}},
	}
}

func expect(status int, body []byte, err error, want ...int) (int, error) {
	if err != nil {
		return status, err
	}
	if len(want) == 0 {
		want = []int{200}
	}
	for _, w := range want {
		if status == w {
			return status, nil
		}
	}
	msg := string(body)
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return status, fmt.Errorf("HTTP %d: %s", status, msg)
}

// Options configure Run.
type Options struct {
	Client      *Client
	Scenarios   []Scenario
	Concurrency int           // parallel clients (default 4)
	Duration    time.Duration // traffic duration (default 1m)
	Sample      time.Duration // sampling interval (default 10s)
	WarmUp      time.Duration // traffic before the baseline is taken (default 15s or Duration/10)
	Cooldown    time.Duration // rest before the final sample (default 10s)
	BrowserExe  string        // browser binary, for counting its processes
	Thresholds  Thresholds
	Log         func(format string, args ...any)
	// Sessions reads the live session count for samples (optional).
	Sessions func() int
	// Pause is checked before every request: traffic waits while it is set
	// (chaos uses it around a fault).
	Pause *atomic.Bool
	// MaxErrorRate fails the run when exceeded (default 0.02).
	MaxErrorRate float64
}

// Run drives the traffic and returns the report. It returns an error when
// leaks or too many request errors were seen.
func Run(ctx context.Context, opts Options) (*Report, error) {
	if opts.Client == nil {
		return nil, fmt.Errorf("soak: client is required")
	}
	if len(opts.Scenarios) == 0 {
		opts.Scenarios = DefaultScenarios()
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 4
	}
	if opts.Duration <= 0 {
		opts.Duration = time.Minute
	}
	if opts.Sample <= 0 {
		opts.Sample = 10 * time.Second
	}
	if opts.WarmUp <= 0 {
		opts.WarmUp = min(15*time.Second, opts.Duration/10)
	}
	if opts.Cooldown <= 0 {
		opts.Cooldown = 10 * time.Second
	}
	if opts.MaxErrorRate <= 0 {
		opts.MaxErrorRate = 0.02
	}
	logf := opts.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	rep := &Report{Started: time.Now(), ByKind: map[string]*KindStats{}, Threshold: opts.Thresholds}
	var mu sync.Mutex
	var requests, errs atomic.Int64
	record := func(kind string, status int, took time.Duration, err error) {
		requests.Add(1)
		if err != nil {
			errs.Add(1)
		}
		mu.Lock()
		st := rep.ByKind[kind]
		if st == nil {
			st = &KindStats{Statuses: map[int]int64{}}
			rep.ByKind[kind] = st
		}
		st.Count++
		st.Total += took
		if took > st.Max {
			st.Max = took
		}
		st.Statuses[status]++
		if err != nil {
			st.Errors++
			if st.Errors <= 5 {
				logf("%s: %v", kind, err)
			}
		}
		mu.Unlock()
	}
	total := 0
	for _, s := range opts.Scenarios {
		total += max(s.Weight, 1)
	}
	pick := func(rng *rand.Rand) Scenario {
		n := rng.Intn(total)
		for _, s := range opts.Scenarios {
			n -= max(s.Weight, 1)
			if n < 0 {
				return s
			}
		}
		return opts.Scenarios[0]
	}
	trafficCtx, stopTraffic := context.WithTimeout(ctx, opts.Duration)
	defer stopTraffic()
	var wg sync.WaitGroup
	for i := 0; i < opts.Concurrency; i++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed))
			for trafficCtx.Err() == nil {
				if opts.Pause != nil && opts.Pause.Load() {
					time.Sleep(100 * time.Millisecond)
					continue
				}
				s := pick(rng)
				reqCtx, cancel := context.WithTimeout(trafficCtx, 2*time.Minute)
				start := time.Now()
				status, err := s.Run(reqCtx, opts.Client, rng)
				cancel()
				if trafficCtx.Err() != nil && err != nil {
					return // the run ended mid-request; not an error
				}
				record(s.Name, status, time.Since(start), err)
			}
		}(time.Now().UnixNano() + int64(i))
	}
	sample := func() Sample {
		s := Snapshot(opts.BrowserExe)
		if opts.Sessions != nil {
			s.Sessions = opts.Sessions()
		}
		s.Requests, s.Errors = requests.Load(), errs.Load()
		return s
	}
	// Baseline after warm-up, at rest: pause traffic briefly so in-flight
	// work drains before measuring.
	rest := func() Sample {
		if opts.Pause != nil {
			opts.Pause.Store(true)
			defer opts.Pause.Store(false)
		}
		time.Sleep(min(opts.Cooldown, 10*time.Second))
		runtime.GC()
		return sample()
	}
	select {
	case <-time.After(opts.WarmUp):
	case <-trafficCtx.Done():
	}
	rep.Baseline = rest()
	rep.Samples = append(rep.Samples, rep.Baseline)
	logf("baseline: goroutines=%d fds=%d browsers=%d heap=%s rss=%s", rep.Baseline.Goroutines, rep.Baseline.FDs, rep.Baseline.Browsers, mbU(rep.Baseline.HeapBytes), mb(rep.Baseline.RSSBytes))
	ticker := time.NewTicker(opts.Sample)
	defer ticker.Stop()
loop:
	for {
		select {
		case <-trafficCtx.Done():
			break loop
		case <-ticker.C:
			s := sample()
			rep.Samples = append(rep.Samples, s)
			logf("sample: goroutines=%d fds=%d browsers=%d heap=%s rss=%s sessions=%d requests=%d errors=%d", s.Goroutines, s.FDs, s.Browsers, mbU(s.HeapBytes), mb(s.RSSBytes), s.Sessions, s.Requests, s.Errors)
		}
	}
	wg.Wait()
	time.Sleep(opts.Cooldown)
	runtime.GC()
	rep.Final = sample()
	rep.Samples = append(rep.Samples, rep.Final)
	rep.Duration = time.Since(rep.Started).Round(time.Second).String()
	rep.Requests, rep.Errors = requests.Load(), errs.Load()
	rep.Compare()
	if rep.Requests > 0 && float64(rep.Errors)/float64(rep.Requests) > opts.MaxErrorRate {
		return rep, fmt.Errorf("soak: %d of %d requests failed (%.1f%%)", rep.Errors, rep.Requests, 100*float64(rep.Errors)/float64(rep.Requests))
	}
	if len(rep.Leaks) > 0 {
		return rep, fmt.Errorf("soak: %s", strings.Join(rep.Leaks, "; "))
	}
	return rep, nil
}
