// Package metrics is a small dependency free Prometheus exposition registry.
package metrics

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Registry holds metrics.
type Registry struct {
	hooks      []func()
	mu         sync.RWMutex
	counters   map[string]*Counter
	gauges     map[string]*Gauge
	histograms map[string]*Histogram
	order      []string
	gaugeFuncs map[string]func() float64
	start      time.Time
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{counters: map[string]*Counter{}, gauges: map[string]*Gauge{}, histograms: map[string]*Histogram{}, gaugeFuncs: map[string]func() float64{}, start: time.Now()}
}

// Counter is a monotonically increasing value with optional labels.
type Counter struct {
	name, help string
	labels     []string
	mu         sync.Mutex
	series     map[string]*atomic.Int64
}

// Gauge is a value that can go up and down. A gauge registered through
// CounterFunc or ObservedCounter is exposed with the counter type: its
// total is kept elsewhere and copied in when the registry is scraped.
type Gauge struct {
	name, help string
	kind       string
	labels     []string
	mu         sync.Mutex
	series     map[string]*atomicFloat
}

type atomicFloat struct{ bits atomic.Uint64 }

func (f *atomicFloat) Store(v float64) { f.bits.Store(math.Float64bits(v)) }
func (f *atomicFloat) Load() float64   { return math.Float64frombits(f.bits.Load()) }
func (f *atomicFloat) Add(d float64) {
	for {
		old := f.bits.Load()
		nv := math.Float64bits(math.Float64frombits(old) + d)
		if f.bits.CompareAndSwap(old, nv) {
			return
		}
	}
}

// Histogram tracks observations in buckets.
type Histogram struct {
	name, help string
	labels     []string
	buckets    []float64
	mu         sync.Mutex
	series     map[string]*histSeries
}

type histSeries struct {
	counts []atomic.Int64
	sum    atomicFloat
	count  atomic.Int64
}

// DefaultDurationBuckets are suitable for request latencies in seconds.
var DefaultDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// Counter registers or returns a counter.
func (r *Registry) Counter(name, help string, labels ...string) *Counter {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.counters[name]; ok {
		return c
	}
	c := &Counter{name: name, help: help, labels: labels, series: map[string]*atomic.Int64{}}
	r.counters[name] = c
	r.order = append(r.order, name)
	return c
}

// Gauge registers or returns a gauge.
func (r *Registry) Gauge(name, help string, labels ...string) *Gauge {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g, ok := r.gauges[name]; ok {
		return g
	}
	g := &Gauge{name: name, help: help, labels: labels, series: map[string]*atomicFloat{}}
	r.gauges[name] = g
	r.order = append(r.order, name)
	return g
}

// GaugeFunc registers a gauge computed at scrape time.
func (r *Registry) GaugeFunc(name, help string, fn func() float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g := &Gauge{name: name, help: help, series: map[string]*atomicFloat{}}
	r.gauges[name] = g
	r.gaugeFuncs[name] = fn
	r.order = append(r.order, name)
}

// CounterFunc registers a counter whose total is read at scrape time, for
// totals that are kept elsewhere (an engine statistic, a runtime counter).
func (r *Registry) CounterFunc(name, help string, fn func() float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g := &Gauge{name: name, help: help, kind: "counter", series: map[string]*atomicFloat{}}
	r.gauges[name] = g
	r.gaugeFuncs[name] = fn
	r.order = append(r.order, name)
}

// ObservedCounter registers a labelled counter whose totals are copied in
// with Set from a BeforeCollect hook instead of being incremented.
func (r *Registry) ObservedCounter(name, help string, labels ...string) *Gauge {
	g := r.Gauge(name, help, labels...)
	g.kind = "counter"
	return g
}

// typ is the exposition type.
func (g *Gauge) typ() string {
	if g.kind == "" {
		return "gauge"
	}
	return g.kind
}

// Histogram registers or returns a histogram.
func (r *Registry) Histogram(name, help string, buckets []float64, labels ...string) *Histogram {
	r.mu.Lock()
	defer r.mu.Unlock()
	if h, ok := r.histograms[name]; ok {
		return h
	}
	if len(buckets) == 0 {
		buckets = DefaultDurationBuckets
	}
	sorted := append([]float64{}, buckets...)
	sort.Float64s(sorted)
	h := &Histogram{name: name, help: help, labels: labels, buckets: sorted, series: map[string]*histSeries{}}
	r.histograms[name] = h
	r.order = append(r.order, name)
	return h
}

func seriesKey(labels, values []string) string {
	if len(labels) == 0 {
		return ""
	}
	parts := make([]string, 0, len(labels))
	for i, l := range labels {
		v := ""
		if i < len(values) {
			v = values[i]
		}
		parts = append(parts, fmt.Sprintf("%s=\"%s\"", l, escapeLabel(v)))
	}
	return strings.Join(parts, ",")
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return v
}

// Inc increments the counter by one.
func (c *Counter) Inc(values ...string) { c.Add(1, values...) }

// Add increments the counter.
func (c *Counter) Add(n int64, values ...string) {
	key := seriesKey(c.labels, values)
	c.mu.Lock()
	s, ok := c.series[key]
	if !ok {
		s = &atomic.Int64{}
		c.series[key] = s
	}
	c.mu.Unlock()
	s.Add(n)
}

// Value returns the current value of a series.
func (c *Counter) Value(values ...string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.series[seriesKey(c.labels, values)]; ok {
		return s.Load()
	}
	return 0
}

// Set sets the gauge.
func (g *Gauge) Set(v float64, values ...string) {
	g.get(values).Store(v)
}

// Add adds to the gauge.
func (g *Gauge) Add(d float64, values ...string) {
	g.get(values).Add(d)
}

// Inc increments the gauge.
func (g *Gauge) Inc(values ...string) { g.Add(1, values...) }

// Dec decrements the gauge.
func (g *Gauge) Dec(values ...string) { g.Add(-1, values...) }

// Value returns the gauge value.
func (g *Gauge) Value(values ...string) float64 { return g.get(values).Load() }

func (g *Gauge) get(values []string) *atomicFloat {
	key := seriesKey(g.labels, values)
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.series[key]
	if !ok {
		s = &atomicFloat{}
		g.series[key] = s
	}
	return s
}

// Observe records a value.
func (h *Histogram) Observe(v float64, values ...string) {
	key := seriesKey(h.labels, values)
	h.mu.Lock()
	s, ok := h.series[key]
	if !ok {
		s = &histSeries{counts: make([]atomic.Int64, len(h.buckets))}
		h.series[key] = s
	}
	h.mu.Unlock()
	for i, b := range h.buckets {
		if v <= b {
			s.counts[i].Add(1)
		}
	}
	s.sum.Add(v)
	s.count.Add(1)
}

// Count returns the number of observations of a series.
func (h *Histogram) Count(values ...string) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.series[seriesKey(h.labels, values)]; ok {
		return s.count.Load()
	}
	return 0
}

// Timer observes the elapsed time since start in seconds.
func (h *Histogram) Timer(start time.Time, values ...string) {
	h.Observe(time.Since(start).Seconds(), values...)
}

// WriteTo renders the registry in Prometheus text exposition format.
// BeforeCollect registers a function run at the start of every scrape,
// before the registry is read: the place to copy snapshots (per-instance
// browser memory, policy denials) into labelled series.
func (r *Registry) BeforeCollect(fn func()) {
	r.mu.Lock()
	r.hooks = append(r.hooks, fn)
	r.mu.Unlock()
}

func (r *Registry) WriteTo(w io.Writer) (int64, error) {
	r.mu.RLock()
	hooks := append([]func(){}, r.hooks...)
	r.mu.RUnlock()
	for _, fn := range hooks {
		fn()
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var b strings.Builder
	for _, name := range r.order {
		if c, ok := r.counters[name]; ok {
			fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s counter\n", name, c.help, name)
			c.mu.Lock()
			for _, key := range sortedKeys(c.series) {
				fmt.Fprintf(&b, "%s%s %d\n", name, wrapLabels(key), c.series[key].Load())
			}
			c.mu.Unlock()
			continue
		}
		if g, ok := r.gauges[name]; ok {
			fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, g.help, name, g.typ())
			if fn, ok := r.gaugeFuncs[name]; ok {
				fmt.Fprintf(&b, "%s %s\n", name, formatFloat(fn()))
				continue
			}
			g.mu.Lock()
			for _, key := range sortedKeys(g.series) {
				fmt.Fprintf(&b, "%s%s %s\n", name, wrapLabels(key), formatFloat(g.series[key].Load()))
			}
			g.mu.Unlock()
			continue
		}
		if h, ok := r.histograms[name]; ok {
			fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s histogram\n", name, h.help, name)
			h.mu.Lock()
			for _, key := range sortedKeys(h.series) {
				s := h.series[key]
				for i, bucket := range h.buckets {
					fmt.Fprintf(&b, "%s_bucket%s %d\n", name, wrapLabels(joinLabels(key, fmt.Sprintf("le=\"%s\"", formatFloat(bucket)))), s.counts[i].Load())
				}
				fmt.Fprintf(&b, "%s_bucket%s %d\n", name, wrapLabels(joinLabels(key, `le="+Inf"`)), s.count.Load())
				fmt.Fprintf(&b, "%s_sum%s %s\n", name, wrapLabels(key), formatFloat(s.sum.Load()))
				fmt.Fprintf(&b, "%s_count%s %d\n", name, wrapLabels(key), s.count.Load())
			}
			h.mu.Unlock()
		}
	}
	n, err := io.WriteString(w, b.String())
	return int64(n), err
}

func sortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func wrapLabels(key string) string {
	if key == "" {
		return ""
	}
	return "{" + key + "}"
}

func joinLabels(a, b string) string {
	if a == "" {
		return b
	}
	return a + "," + b
}

func formatFloat(f float64) string {
	if math.IsInf(f, 1) {
		return "+Inf"
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%g", f)
}

// Description documents a registered metric.
type Description struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Help   string   `json:"help"`
	Labels []string `json:"labels,omitempty"`
}

// Describe lists every registered metric in registration order.
func (r *Registry) Describe() []Description {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Description, 0, len(r.order))
	for _, name := range r.order {
		switch {
		case r.counters[name] != nil:
			c := r.counters[name]
			out = append(out, Description{Name: name, Type: "counter", Help: c.help, Labels: append([]string{}, c.labels...)})
		case r.gauges[name] != nil:
			g := r.gauges[name]
			out = append(out, Description{Name: name, Type: g.typ(), Help: g.help, Labels: append([]string{}, g.labels...)})
		case r.histograms[name] != nil:
			h := r.histograms[name]
			out = append(out, Description{Name: name, Type: "histogram", Help: h.help, Labels: append([]string{}, h.labels...)})
		}
	}
	return out
}
