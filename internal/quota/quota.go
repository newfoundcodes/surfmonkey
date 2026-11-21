// Package quota counts operations per subject (tenant, API key or client
// address) in fixed calendar windows — the UTC day and the calendar month —
// and refuses operations above the configured limits. Counters live in the
// process or in Redis, where they are shared by every replica.
package quota

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Limits are the allowances of one subject; 0 means unlimited.
type Limits struct {
	Daily   int64
	Monthly int64
}

// Unlimited reports whether no window has a limit.
func (l Limits) Unlimited() bool { return l.Daily <= 0 && l.Monthly <= 0 }

// Window is the usage of one calendar window.
type Window struct {
	Name      string    `json:"name" doc:"daily or monthly."`
	Limit     int64     `json:"limit" doc:"Operations allowed in the window."`
	Used      int64     `json:"used" doc:"Operations counted so far."`
	Remaining int64     `json:"remaining" doc:"Operations left."`
	ResetAt   time.Time `json:"resetAt" doc:"When the window ends and the counter starts over (UTC)."`
	Seconds   int64     `json:"windowSeconds" doc:"Length of the window in seconds."`
}

// Status is the usage of a subject in every limited window.
type Status struct {
	Subject string    `json:"subject" doc:"Tenant name, key:… or ip:…."`
	Windows []*Window `json:"windows" doc:"Usage per window; only windows with a limit are listed."`
	// Exceeded names the window that refused the last operation.
	Exceeded *Window `json:"exceeded,omitempty" doc:"The window whose limit is reached, when the operation was refused."`
}

// Tightest returns the window with the smallest share of its allowance left.
func (s *Status) Tightest() *Window {
	var best *Window
	var bestRatio float64
	for _, w := range s.Windows {
		if w.Limit <= 0 {
			continue
		}
		ratio := float64(w.Remaining) / float64(w.Limit)
		if best == nil || ratio < bestRatio {
			best, bestRatio = w, ratio
		}
	}
	return best
}

// Counter stores usage. Implementations are safe for concurrent use.
type Counter interface {
	// Take counts n operations for subject when every limited window still
	// has room and reports the resulting usage; allowed is false when a
	// window would overflow, in which case nothing is counted.
	Take(ctx context.Context, subject string, limits Limits, n int64, now time.Time) (Status, bool, error)
	// Peek reports usage without counting.
	Peek(ctx context.Context, subject string, limits Limits, now time.Time) (Status, error)
	// Reset clears the counters of a subject in the windows of now.
	Reset(ctx context.Context, subject string, now time.Time) error
	// Subjects lists the subjects with usage in the current windows (memory
	// backend; Redis backends may return ErrNotSupported).
	Subjects(ctx context.Context, now time.Time) ([]string, error)
	// Name reports the backend (memory, redis).
	Name() string
	Close() error
}

// ErrNotSupported is returned for operations a backend cannot do.
var ErrNotSupported = errors.New("not supported by this quota backend")

// dayKey and monthKey name the calendar windows in UTC.
func dayKey(now time.Time) string   { return now.UTC().Format("20060102") }
func monthKey(now time.Time) string { return now.UTC().Format("200601") }

func dayEnd(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

func monthEnd(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

func monthStart(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// windows builds the status windows from raw counts.
func windows(limits Limits, day, month int64, now time.Time) []*Window {
	var out []*Window
	if limits.Daily > 0 {
		out = append(out, &Window{Name: "daily", Limit: limits.Daily, Used: day, Remaining: max(limits.Daily-day, 0), ResetAt: dayEnd(now), Seconds: 86400})
	}
	if limits.Monthly > 0 {
		out = append(out, &Window{Name: "monthly", Limit: limits.Monthly, Used: month, Remaining: max(limits.Monthly-month, 0), ResetAt: monthEnd(now), Seconds: int64(monthEnd(now).Sub(monthStart(now)).Seconds())})
	}
	return out
}

// memory is the in-process counter.
type memory struct {
	mu       sync.Mutex
	subjects map[string]*memEntry
	max      int
}

type memEntry struct {
	dayKey, monthKey string
	day, month       int64
	touched          time.Time
}

// NewMemory returns a counter that lives in the process. maxSubjects bounds
// memory; the least recently used subjects are evicted beyond it.
func NewMemory(maxSubjects int) Counter {
	if maxSubjects <= 0 {
		maxSubjects = 10000
	}
	return &memory{subjects: map[string]*memEntry{}, max: maxSubjects}
}

func (m *memory) Name() string { return "memory" }

func (m *memory) entry(subject string, now time.Time) *memEntry {
	e := m.subjects[subject]
	if e == nil {
		if len(m.subjects) >= m.max {
			m.evict()
		}
		e = &memEntry{}
		m.subjects[subject] = e
	}
	if dk := dayKey(now); e.dayKey != dk {
		e.dayKey, e.day = dk, 0
	}
	if mk := monthKey(now); e.monthKey != mk {
		e.monthKey, e.month = mk, 0
	}
	e.touched = now
	return e
}

func (m *memory) evict() {
	var oldest string
	var when time.Time
	for k, e := range m.subjects {
		if oldest == "" || e.touched.Before(when) {
			oldest, when = k, e.touched
		}
	}
	if oldest != "" {
		delete(m.subjects, oldest)
	}
}

func (m *memory) Take(_ context.Context, subject string, limits Limits, n int64, now time.Time) (Status, bool, error) {
	if n <= 0 {
		n = 1
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entry(subject, now)
	st := Status{Subject: subject}
	if limits.Daily > 0 && e.day+n > limits.Daily {
		st.Windows = windows(limits, e.day, e.month, now)
		st.Exceeded = st.Windows[0]
		return st, false, nil
	}
	if limits.Monthly > 0 && e.month+n > limits.Monthly {
		st.Windows = windows(limits, e.day, e.month, now)
		st.Exceeded = st.Windows[len(st.Windows)-1]
		return st, false, nil
	}
	e.day += n
	e.month += n
	st.Windows = windows(limits, e.day, e.month, now)
	return st, true, nil
}

func (m *memory) Peek(_ context.Context, subject string, limits Limits, now time.Time) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.subjects[subject]
	var day, month int64
	if e != nil {
		if e.dayKey == dayKey(now) {
			day = e.day
		}
		if e.monthKey == monthKey(now) {
			month = e.month
		}
	}
	return Status{Subject: subject, Windows: windows(limits, day, month, now)}, nil
}

func (m *memory) Reset(_ context.Context, subject string, _ time.Time) error {
	m.mu.Lock()
	delete(m.subjects, subject)
	m.mu.Unlock()
	return nil
}

func (m *memory) Subjects(_ context.Context, now time.Time) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.subjects))
	for k, e := range m.subjects {
		if e.monthKey == monthKey(now) && (e.month > 0 || e.day > 0) {
			out = append(out, k)
		}
	}
	return out, nil
}

func (m *memory) Close() error { return nil }
