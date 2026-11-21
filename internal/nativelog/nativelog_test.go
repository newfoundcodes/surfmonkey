package nativelog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder is a Sink that keeps what it is given.
type recorder struct {
	mu      sync.Mutex
	records []Record
	err     error
	closed  bool
}

func (r *recorder) Write(rec Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.records = append(r.records, rec)
	return nil
}
func (r *recorder) Close() error { r.closed = true; return nil }
func (r *recorder) Name() string { return "recorder" }
func (r *recorder) all() []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Record(nil), r.records...)
}
func (r *recorder) setErr(err error) { r.mu.Lock(); r.err = err; r.mu.Unlock() }

func fieldMap(rec Record) map[string]string {
	m := map[string]string{}
	for _, f := range rec.Fields {
		m[f.Key] = f.Value
	}
	return m
}

type secret string

func (secret) LogValue() slog.Value { return slog.StringValue("[redacted]") }

type point struct{ X, Y int }

func TestHandlerFlattensAttributes(t *testing.T) {
	rec := &recorder{}
	log := slog.New(NewHandler(rec, &slog.HandlerOptions{Level: slog.LevelDebug}, nil))
	started := time.Date(2026, 11, 22, 9, 30, 0, 0, time.UTC)

	log.With("service", "api").WithGroup("http").With("method", "GET").Info("request",
		"path", "/health",
		"status", 200,
		"took", 1500*time.Millisecond,
		"at", started,
		"ok", true,
		"ratio", 0.25,
		"err", errors.New("boom"),
		"who", secret("hunter2"),
		"point", point{1, 2},
		"nothing", nil,
		slog.Group("client", "ip", "10.0.0.1", slog.Group("tls", "version", "1.3")),
		slog.Group("empty"),
		slog.Attr{},
	)

	got := rec.all()
	if len(got) != 1 {
		t.Fatalf("%d records", len(got))
	}
	r := got[0]
	if r.Message != "request" || r.Level != slog.LevelInfo {
		t.Errorf("record %+v", r)
	}
	want := map[string]string{
		"service":                 "api",
		"http.method":             "GET",
		"http.path":               "/health",
		"http.status":             "200",
		"http.took":               "1.5s",
		"http.at":                 "2026-11-22T09:30:00Z",
		"http.ok":                 "true",
		"http.ratio":              "0.25",
		"http.err":                "boom",
		"http.who":                "[redacted]",
		"http.point":              "{1 2}",
		"http.nothing":            "<nil>",
		"http.client.ip":          "10.0.0.1",
		"http.client.tls.version": "1.3",
	}
	if got := fieldMap(r); len(got) != len(want) {
		t.Errorf("fields %v, want %v", got, want)
	}
	for k, v := range want {
		if fieldMap(r)[k] != v {
			t.Errorf("%s = %q, want %q", k, fieldMap(r)[k], v)
		}
	}
	// The order of the attributes is the order they were given in.
	keys := make([]string, 0, len(r.Fields))
	for _, f := range r.Fields {
		keys = append(keys, f.Key)
	}
	if strings.Join(keys[:3], " ") != "service http.method http.path" {
		t.Errorf("order %v", keys)
	}
}

func TestHandlerInlineGroupAndEmptyNames(t *testing.T) {
	rec := &recorder{}
	log := slog.New(NewHandler(rec, nil, nil))
	log.WithGroup("").Info("m", slog.Group("", "a", 1), "b", 2)
	f := fieldMap(rec.all()[0])
	if f["a"] != "1" || f["b"] != "2" || len(f) != 2 {
		t.Errorf("an empty group name adds no prefix: %v", f)
	}
	// With(...) with nothing to add returns the same handler.
	h := NewHandler(rec, nil, nil)
	if h.WithAttrs(nil) != slog.Handler(h) || h.WithGroup("") != slog.Handler(h) {
		t.Error("empty With calls should return the handler itself")
	}
}

func TestHandlerLevels(t *testing.T) {
	rec := &recorder{}
	level := new(slog.LevelVar)
	level.Set(slog.LevelWarn)
	log := slog.New(NewHandler(rec, &slog.HandlerOptions{Level: level}, nil))
	log.Debug("d")
	log.Info("i")
	log.Warn("w")
	log.Error("e")
	if got := len(rec.all()); got != 2 {
		t.Errorf("at warn: %d records, want 2", got)
	}
	level.Set(slog.LevelDebug)
	log.Debug("d2")
	if got := len(rec.all()); got != 3 {
		t.Errorf("a level changed at run time applies: %d records, want 3", got)
	}
	// Default level is info.
	rec2 := &recorder{}
	l2 := slog.New(NewHandler(rec2, nil, nil))
	l2.Debug("hidden")
	l2.Info("shown")
	if got := rec2.all(); len(got) != 1 || got[0].Message != "shown" {
		t.Errorf("default level: %+v", got)
	}
}

func TestHandlerSource(t *testing.T) {
	rec := &recorder{}
	slog.New(NewHandler(rec, &slog.HandlerOptions{AddSource: true}, nil)).Info("here")
	slog.New(NewHandler(rec, nil, nil)).Info("there")
	got := rec.all()
	if got[0].Source == nil || filepath.Base(got[0].Source.File) != "nativelog_test.go" || got[0].Source.Line == 0 || !strings.Contains(got[0].Source.Function, "TestHandlerSource") {
		t.Errorf("source: %+v", got[0].Source)
	}
	if got[1].Source != nil {
		t.Errorf("no source unless asked: %+v", got[1].Source)
	}
}

func TestHandlerFallsBackWhenTheSinkFails(t *testing.T) {
	rec := &recorder{}
	type fb struct {
		rec Record
		err error
	}
	var mu sync.Mutex
	var fell []fb
	h := NewHandler(rec, nil, func(r Record, err error) {
		mu.Lock()
		fell = append(fell, fb{r, err})
		mu.Unlock()
	})
	log := slog.New(h)

	log.Info("one")
	rec.setErr(errors.New("socket gone"))
	log.Info("two")
	log.Info("three")
	rec.setErr(nil)
	log.Info("four")
	rec.setErr(errors.New("gone again"))
	log.Info("five")

	if got := len(rec.all()); got != 2 {
		t.Errorf("sink took %d records, want 2", got)
	}
	mu.Lock()
	defer mu.Unlock()
	msgs := make([]string, 0, len(fell))
	for _, f := range fell {
		msgs = append(msgs, f.rec.Message)
	}
	// Each failure episode starts with one notice that carries the error, then
	// every record that could not be written.
	notice := "the native log is not taking records, writing them here instead"
	wantMsgs := []string{notice, "two", "three", notice, "five"}
	if strings.Join(msgs, "|") != strings.Join(wantMsgs, "|") {
		t.Errorf("fallback got %q, want %q", msgs, wantMsgs)
	}
	if fieldMap(fell[0].rec)["error"] != "socket gone" || fell[0].rec.Level != slog.LevelWarn {
		t.Errorf("notice: %+v", fell[0].rec)
	}
	if fell[1].err == nil || fell[0].err != nil {
		t.Errorf("a record comes with the error, the notice without: %v %v", fell[1].err, fell[0].err)
	}
}

func TestHandlerIsSafeForConcurrentUse(t *testing.T) {
	rec := &recorder{}
	log := slog.New(NewHandler(rec, nil, nil)).With("shared", "yes")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			l := log.WithGroup(fmt.Sprintf("g%d", g))
			for i := 0; i < 100; i++ {
				l.Info("tick", "i", i)
			}
		}(g)
	}
	wg.Wait()
	if got := len(rec.all()); got != 800 {
		t.Errorf("%d records, want 800", got)
	}
	for _, r := range rec.all() {
		if len(r.Fields) != 2 || r.Fields[0].Key != "shared" || !strings.HasSuffix(r.Fields[1].Key, ".i") {
			t.Fatalf("fields of a derived logger leaked into another: %+v", r.Fields)
		}
	}
}

func TestHandlerCloseAndSink(t *testing.T) {
	rec := &recorder{}
	h := NewHandler(rec, nil, nil)
	if h.Sink() != Sink(rec) {
		t.Error("Sink")
	}
	if err := h.Close(); err != nil || !rec.closed {
		t.Errorf("Close: %v closed=%v", err, rec.closed)
	}
	_ = context.Background()
}

func TestLine(t *testing.T) {
	for _, tc := range []struct {
		name string
		rec  Record
		want string
	}{
		{"message only", Record{Message: "listening"}, "listening"},
		{"plain fields", Record{Message: "request", Fields: []Field{{"method", "GET"}, {"status", "200"}}}, "request method=GET status=200"},
		{"quoted when needed", Record{Message: "m", Fields: []Field{{"ua", "curl/8 (x)"}, {"q", `say "hi"`}, {"eq", "a=b"}, {"back", `c:\x`}}}, `m ua="curl/8 (x)" q="say \"hi\"" eq="a=b" back="c:\\x"`},
		{"empty value", Record{Message: "m", Fields: []Field{{"k", ""}}}, `m k=""`},
		{"line breaks never survive", Record{Message: "first\nsecond\r\nthird", Fields: []Field{{"stack", "a\nb"}, {"k\ney", "v"}}}, `first second  third stack="a\nb" k ey=v`},
		{"unicode is kept", Record{Message: "größe", Fields: []Field{{"name", "日本語"}, {"sp", "日本 語"}}}, `größe name=日本語 sp="日本 語"`},
		{"control characters are escaped", Record{Message: "m", Fields: []Field{{"k", "a\x00b"}}}, `m k="a\x00b"`},
		{"source", Record{Message: "m", Source: &Source{File: "/src/a.go", Line: 12}}, `m source=/src/a.go:12`},
	} {
		if got := Line(tc.rec); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
		if strings.ContainsAny(Line(tc.rec), "\n\r") {
			t.Errorf("%s: the line holds a line break", tc.name)
		}
	}
}

func TestTruncate(t *testing.T) {
	for _, tc := range []struct {
		in   string
		max  int
		want string
	}{
		{"short", 10, "short"},
		{"exactly10!", 10, "exactly10!"},
		{"abcdefghijklmnop", 10, "abcdefg…"},
		{"日本語日本語日本語", 10, "日本…"}, // never cut inside a character: 3+3+3 bytes
		{"abcdef", 3, "…"},
		{"abcdef", 2, ""}, // no room for the mark: nothing, never half a character
	} {
		if got := truncate(tc.in, tc.max); got != tc.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
		}
	}
}

func TestEventID(t *testing.T) {
	for level, want := range map[slog.Level]uint32{
		slog.LevelDebug - 4: 100, slog.LevelDebug: 100, slog.LevelInfo - 1: 100,
		slog.LevelInfo: 200, slog.LevelWarn - 1: 200,
		slog.LevelWarn: 300, slog.LevelError - 1: 300,
		slog.LevelError: 400, slog.LevelError + 4: 400,
	} {
		got := eventID(level)
		if got != want {
			t.Errorf("eventID(%v) = %d, want %d", level, got, want)
		}
		if got < 1 || got > 1000 {
			t.Errorf("eventID(%v) = %d is outside the 1 to 1000 range of the eventcreate message file", level, got)
		}
	}
}

func TestOptionsIdentifier(t *testing.T) {
	if (Options{}).identifier() != "surfmonkey" || (Options{Identifier: "doctor"}).identifier() != "doctor" {
		t.Error("identifier")
	}
}
