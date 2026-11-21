package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Server-Timing: a per-request breakdown of where the time went, next to
// the total in X-Surfmonkey-Duration. Phases are recorded by the code that
// performs them (slot wait, navigation, steps, capture) and rendered when
// the response starts.

type timing struct {
	name string
	dur  time.Duration
}

type timings struct {
	mu      sync.Mutex
	entries []timing
}

// add records a phase; a phase recorded twice (two navigations) is summed.
func (t *timings) add(name string, d time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.entries {
		if t.entries[i].name == name {
			t.entries[i].dur += d
			return
		}
	}
	t.entries = append(t.entries, timing{name: name, dur: d})
}

// header renders the W3C Server-Timing value. On render flows (a setup or
// nav phase was recorded) the time not covered by a named phase is the
// capture itself and is reported as such.
func (t *timings) header(total time.Duration) string {
	var b strings.Builder
	if t != nil {
		t.mu.Lock()
		var covered time.Duration
		render := false
		for _, e := range t.entries {
			covered += e.dur
			if e.name == "nav" || e.name == "setup" {
				render = true
			}
			b.WriteString(e.name)
			b.WriteString(";dur=")
			b.WriteString(strconv.FormatFloat(float64(e.dur)/float64(time.Millisecond), 'f', 1, 64))
			b.WriteString(", ")
		}
		t.mu.Unlock()
		if render && total > covered {
			b.WriteString("capture;dur=")
			b.WriteString(strconv.FormatFloat(float64(total-covered)/float64(time.Millisecond), 'f', 1, 64))
			b.WriteString(", ")
		}
	}
	b.WriteString("total;dur=")
	b.WriteString(strconv.FormatFloat(float64(total)/float64(time.Millisecond), 'f', 1, 64))
	return b.String()
}

type timingsKey struct{}

func withTimings(ctx context.Context, t *timings) context.Context {
	return context.WithValue(ctx, timingsKey{}, t)
}

// timingsFrom returns the request's timings, or nil outside a request.
func timingsFrom(ctx context.Context) *timings {
	t, _ := ctx.Value(timingsKey{}).(*timings)
	return t
}

// phase records the duration of a phase that started at start.
func phase(ctx context.Context, name string, start time.Time) {
	if t := timingsFrom(ctx); t != nil {
		t.add(name, time.Since(start))
	}
}

// durationHeaders sets X-Surfmonkey-Duration and Server-Timing.
func (c *Ctx) durationHeaders(h http.Header) {
	total := time.Since(c.Start)
	h.Set("X-Surfmonkey-Duration", strconv.FormatInt(total.Milliseconds(), 10))
	h.Set("Server-Timing", c.timings.header(total))
}
