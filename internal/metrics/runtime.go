package metrics

import (
	"runtime"
	runtimemetrics "runtime/metrics"
	"time"
)

// RegisterRuntime adds the Go runtime and process collectors under the
// names the Prometheus client library uses, so existing dashboards and
// alert rules for Go services apply unchanged.
func RegisterRuntime(r *Registry, started time.Time) {
	rm := newRuntimeSampler()
	r.GaugeFunc("go_goroutines", "Number of goroutines that currently exist.", func() float64 { return float64(runtime.NumGoroutine()) })
	r.GaugeFunc("go_threads", "Number of OS threads created.", func() float64 { n, _ := runtime.ThreadCreateProfile(nil); return float64(n) })
	r.GaugeFunc("go_memstats_heap_alloc_bytes", "Number of heap bytes allocated and still in use.", func() float64 { return rm.read("/memory/classes/heap/objects:bytes") })
	r.GaugeFunc("go_memstats_heap_inuse_bytes", "Number of heap bytes that are in use.", func() float64 {
		return rm.read("/memory/classes/heap/objects:bytes") + rm.read("/memory/classes/heap/unused:bytes")
	})
	r.GaugeFunc("go_memstats_heap_idle_bytes", "Number of heap bytes waiting to be used.", func() float64 {
		return rm.read("/memory/classes/heap/free:bytes") + rm.read("/memory/classes/heap/released:bytes")
	})
	r.GaugeFunc("go_memstats_stack_inuse_bytes", "Number of bytes in use by the stack allocator.", func() float64 { return rm.read("/memory/classes/heap/stacks:bytes") })
	r.GaugeFunc("go_memstats_sys_bytes", "Number of bytes obtained from system.", func() float64 { return rm.read("/memory/classes/total:bytes") })
	r.GaugeFunc("go_memstats_next_gc_bytes", "Number of heap bytes when next garbage collection will take place.", func() float64 { return rm.read("/gc/heap/goal:bytes") })
	r.CounterFunc("go_gc_cycles_total", "Completed garbage collection cycles.", func() float64 { return rm.read("/gc/cycles/total:gc-cycles") })
	r.CounterFunc("go_gc_pause_seconds_total", "Total time the program was stopped for garbage collection.", func() float64 { return rm.read("/cpu/classes/gc/pause:cpu-seconds") })
	r.CounterFunc("go_gc_heap_allocs_bytes_total", "Cumulative bytes allocated for heap objects.", func() float64 { return rm.read("/gc/heap/allocs:bytes") })
	r.GaugeFunc("go_sched_gomaxprocs_threads", "The current runtime.GOMAXPROCS setting.", func() float64 { return float64(runtime.GOMAXPROCS(0)) })
	r.GaugeFunc("go_info", "Information about the Go environment (value is always 1).", func() float64 { return 1 })

	r.GaugeFunc("process_start_time_seconds", "Start time of the process since unix epoch in seconds.", func() float64 { return float64(started.Unix()) })
	r.CounterFunc("process_cpu_seconds_total", "Total user and system CPU time spent in seconds.", func() float64 { return processCPUSeconds() })
	r.GaugeFunc("process_resident_memory_bytes", "Resident memory size in bytes.", func() float64 { return float64(processRSS()) })
	r.GaugeFunc("process_virtual_memory_bytes", "Virtual memory size in bytes.", func() float64 { return float64(processVSZ()) })
	r.GaugeFunc("process_open_fds", "Number of open file descriptors.", func() float64 { return float64(processOpenFDs()) })
	r.GaugeFunc("process_max_fds", "Maximum number of open file descriptors.", func() float64 { return float64(processMaxFDs()) })
}

// runtimeSampler reads runtime/metrics at most once per scrape burst.
type runtimeSampler struct {
	samples []runtimemetrics.Sample
	index   map[string]int
	last    time.Time
}

func newRuntimeSampler() *runtimeSampler {
	names := []string{
		"/memory/classes/heap/objects:bytes", "/memory/classes/heap/unused:bytes", "/memory/classes/heap/free:bytes",
		"/memory/classes/heap/released:bytes", "/memory/classes/heap/stacks:bytes", "/memory/classes/total:bytes",
		"/gc/heap/goal:bytes", "/gc/cycles/total:gc-cycles", "/cpu/classes/gc/pause:cpu-seconds", "/gc/heap/allocs:bytes",
	}
	s := &runtimeSampler{samples: make([]runtimemetrics.Sample, len(names)), index: map[string]int{}}
	for i, n := range names {
		s.samples[i].Name = n
		s.index[n] = i
	}
	return s
}

func (s *runtimeSampler) read(name string) float64 {
	if time.Since(s.last) > 100*time.Millisecond {
		runtimemetrics.Read(s.samples)
		s.last = time.Now()
	}
	i, ok := s.index[name]
	if !ok {
		return 0
	}
	switch v := s.samples[i].Value; v.Kind() {
	case runtimemetrics.KindUint64:
		return float64(v.Uint64())
	case runtimemetrics.KindFloat64:
		return v.Float64()
	default:
		return 0
	}
}
