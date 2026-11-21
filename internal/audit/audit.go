// Package audit writes an append-only log of authenticated actions, one
// JSON object per line, separate from the request log: who (key or tenant
// name, scopes), from where, what (operation, method, path), on which
// targets (URLs navigated, sessions, jobs), with what outcome and size.
// Files rotate by size and are created with mode 0600.
package audit

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Actor is the authenticated identity behind an event.
type Actor struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Tenant string   `json:"tenant,omitempty"`
	Scopes []string `json:"scopes,omitempty"`
	Admin  bool     `json:"admin,omitempty"`
	Token  bool     `json:"token,omitempty"`
}

// Event is one line of the log.
type Event struct {
	Time       time.Time      `json:"time"`
	Node       string         `json:"node,omitempty"`
	RequestID  string         `json:"requestId,omitempty"`
	Actor      Actor          `json:"actor"`
	Client     string         `json:"client,omitempty"`
	Action     string         `json:"action"`
	Method     string         `json:"method,omitempty"`
	Path       string         `json:"path,omitempty"`
	Status     int            `json:"status,omitempty"`
	Error      string         `json:"error,omitempty"`
	Targets    []string       `json:"targets,omitempty"`
	Session    string         `json:"session,omitempty"`
	Page       string         `json:"page,omitempty"`
	Job        string         `json:"job,omitempty"`
	BytesIn    int64          `json:"bytesIn,omitempty"`
	BytesOut   int64          `json:"bytesOut,omitempty"`
	DurationMs int64          `json:"durationMs,omitempty"`
	Fields     map[string]any `json:"fields,omitempty"`
}

// Options configure a Logger.
type Options struct {
	Path     string    // file; empty with Stdout false disables the logger
	Stdout   bool      // also (or only) write to this writer
	Out      io.Writer // writer used for Stdout (os.Stdout when nil)
	MaxSize  int64     // bytes before rotation (default 64 MiB)
	MaxFiles int       // rotated files kept (default 5)
}

// Logger writes events.
type Logger struct {
	mu       sync.Mutex
	opts     Options
	file     *os.File
	w        *bufio.Writer
	size     int64
	dropped  int64
	closed   bool
	flushMax time.Duration
	timer    *time.Timer
}

// Open creates the logger; the file and its directory are created with
// private permissions.
func Open(opts Options) (*Logger, error) {
	if opts.MaxSize <= 0 {
		opts.MaxSize = 64 << 20
	}
	if opts.MaxFiles <= 0 {
		opts.MaxFiles = 5
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	l := &Logger{opts: opts, flushMax: time.Second}
	if opts.Path != "" {
		if err := l.open(); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (l *Logger) open() error {
	if err := os.MkdirAll(filepath.Dir(l.opts.Path), 0o700); err != nil {
		return fmt.Errorf("audit log: %w", err)
	}
	f, err := os.OpenFile(l.opts.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("audit log: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("audit log: %w", err)
	}
	l.file, l.w, l.size = f, bufio.NewWriterSize(f, 32<<10), st.Size()
	return nil
}

// Write appends an event. It never blocks the caller on disk errors beyond
// the write itself; failures are counted in Dropped.
func (l *Logger) Write(ev Event) {
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	ev.Time = ev.Time.UTC()
	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	line = append(line, '\n')
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	if l.opts.Stdout {
		_, _ = l.opts.Out.Write(line)
	}
	if l.file == nil {
		return
	}
	if l.size+int64(len(line)) > l.opts.MaxSize {
		l.rotate()
	}
	n, err := l.w.Write(line)
	l.size += int64(n)
	if err != nil {
		l.dropped++
		return
	}
	l.scheduleFlush()
}

func (l *Logger) scheduleFlush() {
	if l.timer != nil {
		return
	}
	l.timer = time.AfterFunc(l.flushMax, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.timer = nil
		if l.w != nil {
			_ = l.w.Flush()
		}
	})
}

// rotate shifts path -> path.1 -> path.2 … and reopens; callers hold the lock.
func (l *Logger) rotate() {
	_ = l.w.Flush()
	_ = l.file.Close()
	for i := l.opts.MaxFiles - 1; i >= 1; i-- {
		from := l.opts.Path + "." + strconv.Itoa(i)
		to := l.opts.Path + "." + strconv.Itoa(i+1)
		if _, err := os.Stat(from); err == nil {
			if i+1 > l.opts.MaxFiles-1 {
				_ = os.Remove(from)
				continue
			}
			_ = os.Rename(from, to)
		}
	}
	if l.opts.MaxFiles > 1 {
		_ = os.Rename(l.opts.Path, l.opts.Path+".1")
	} else {
		_ = os.Remove(l.opts.Path)
	}
	if err := l.open(); err != nil {
		l.file, l.w = nil, nil
		l.dropped++
	}
}

// Flush writes buffered events to disk.
func (l *Logger) Flush() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.w == nil {
		return nil
	}
	return l.w.Flush()
}

// Dropped reports events lost to write errors.
func (l *Logger) Dropped() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dropped
}

// Close flushes and closes the file.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	if l.timer != nil {
		l.timer.Stop()
	}
	var errs []error
	if l.w != nil {
		errs = append(errs, l.w.Flush())
	}
	if l.file != nil {
		errs = append(errs, l.file.Close())
	}
	return errors.Join(errs...)
}

// Path returns the log file.
func (l *Logger) Path() string { return l.opts.Path }
