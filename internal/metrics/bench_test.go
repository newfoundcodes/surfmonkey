package metrics

import (
	"io"
	"testing"
)

func BenchmarkCounterInc(b *testing.B) {
	r := NewRegistry()
	c := r.Counter("requests_total", "Requests.", "op", "status")
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			c.Inc("GET /x", "2xx")
		}
	})
}

func BenchmarkHistogramObserve(b *testing.B) {
	r := NewRegistry()
	h := r.Histogram("latency", "Latency.", nil, "op")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		h.Observe(float64(i%100)/100, "op")
	}
}

func BenchmarkExposition(b *testing.B) {
	r := NewRegistry()
	c := r.Counter("c", "C.", "a")
	h := r.Histogram("h", "H.", nil, "a")
	for i := 0; i < 50; i++ {
		c.Inc(string(rune('a' + i%26)))
		h.Observe(float64(i), string(rune('a'+i%26)))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r.WriteTo(io.Discard)
	}
}
