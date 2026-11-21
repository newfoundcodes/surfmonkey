package metrics

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestExposition(t *testing.T) {
	r := NewRegistry()
	c := r.Counter("requests_total", "Requests.", "method", "status")
	c.Inc("GET", "200")
	c.Add(2, "GET", "200")
	c.Inc("POST", "500")
	g := r.Gauge("inflight", "In flight.")
	g.Set(3)
	g.Dec()
	h := r.Histogram("latency_seconds", "Latency.", []float64{0.1, 1}, "op")
	h.Observe(0.05, "a")
	h.Observe(0.5, "a")
	h.Observe(5, "a")
	r.GaugeFunc("dynamic", "Dynamic.", func() float64 { return 42 })
	var buf bytes.Buffer
	if _, err := r.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"# TYPE requests_total counter",
		`requests_total{method="GET",status="200"} 3`,
		`requests_total{method="POST",status="500"} 1`,
		"inflight 2",
		`latency_seconds_bucket{op="a",le="0.1"} 1`,
		`latency_seconds_bucket{op="a",le="1"} 2`,
		`latency_seconds_bucket{op="a",le="+Inf"} 3`,
		`latency_seconds_sum{op="a"} 5.55`,
		`latency_seconds_count{op="a"} 3`,
		"dynamic 42",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("exposition missing %q\n%s", want, out)
		}
	}
	if c.Value("GET", "200") != 3 || g.Value() != 2 || h.Count("a") != 3 {
		t.Fatal("accessors disagree with exposition")
	}
	h.Timer(time.Now().Add(-time.Second), "b")
	if h.Count("b") != 1 {
		t.Fatal("timer did not observe")
	}
}

func TestLabelEscaping(t *testing.T) {
	r := NewRegistry()
	c := r.Counter("c", "C.", "path")
	c.Inc("a\"b\\c\nd")
	var buf bytes.Buffer
	r.WriteTo(&buf)
	if !strings.Contains(buf.String(), `c{path="a\"b\\c\nd"} 1`) {
		t.Fatalf("labels not escaped: %s", buf.String())
	}
}

func TestIdempotentRegistration(t *testing.T) {
	r := NewRegistry()
	a := r.Counter("x", "X.")
	b := r.Counter("x", "X.")
	if a != b {
		t.Fatal("same name should return the same counter")
	}
}

// TestCounterTypes exposes totals that are kept elsewhere as counters.
func TestCounterTypes(t *testing.T) {
	r := NewRegistry()
	n := 7.0
	r.CounterFunc("restarts_total", "Restarts.", func() float64 { return n })
	cpu := r.ObservedCounter("cpu_seconds_total", "CPU.", "browser")
	cpu.Set(1.5, "0")
	r.GaugeFunc("pages_open", "Pages.", func() float64 { return 2 })
	var buf bytes.Buffer
	if _, err := r.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"# TYPE restarts_total counter", "restarts_total 7", "# TYPE cpu_seconds_total counter", `cpu_seconds_total{browser="0"} 1.5`, "# TYPE pages_open gauge"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	types := map[string]string{}
	for _, d := range r.Describe() {
		types[d.Name] = d.Type
	}
	if types["restarts_total"] != "counter" || types["cpu_seconds_total"] != "counter" || types["pages_open"] != "gauge" {
		t.Fatalf("described types: %v", types)
	}
}
