// Package nativelog sends log records to the logging facility of the
// platform instead of to a stream: journald on Linux, the Application event
// log on Windows and the unified log on macOS. It backs
// logging.format: native.
//
// A record reaches the facility with its severity and, where the facility has
// them, its attributes as separate fields (journald), so the platform's own
// tools can filter on them: journalctl REQUEST_ID=..., Event Viewer's levels,
// log show --predicate.
package nativelog

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Identifier is the name records are filed under: the journald syslog
// identifier, the event source and the unified log tag.
const Identifier = "surfmonkey"

// Field is one attribute of a record. Attributes in groups are flattened with
// a dot: the "method" of the group "http" is "http.method".
type Field struct {
	Key   string
	Value string
}

// Source is where a record was logged from (logging.addSource).
type Source struct {
	Function string
	File     string
	Line     int
}

// Record is what a Sink receives.
type Record struct {
	Time    time.Time
	Level   slog.Level
	Message string
	Fields  []Field
	Source  *Source
}

// Sink is a destination for records.
type Sink interface {
	// Write delivers one record. It is safe for concurrent use.
	Write(Record) error
	// Close releases what the sink holds.
	Close() error
	// Name says where the records go, for a startup line or a report.
	Name() string
}

// Options say how to open the sink of the platform.
type Options struct {
	// Identifier overrides the name records are filed under (default
	// Identifier).
	Identifier string
	// Register lets the sink register itself with the system when that needs
	// a one-time change (the Windows event source) and the process may make
	// it. Commands that only inspect leave it off.
	Register bool
}

func (o Options) identifier() string {
	if o.Identifier != "" {
		return o.Identifier
	}
	return Identifier
}

// Handler is an slog.Handler that hands every record to a Sink.
type Handler struct {
	shared    *shared
	level     slog.Leveler
	addSource bool
	groups    []string
	attrs     []Field
}

// shared is the state every derived handler (WithAttrs, WithGroup) shares.
type shared struct {
	sink     Sink
	fallback func(Record, error)
	mu       sync.Mutex
	failing  bool
}

// NewHandler returns a handler that writes to sink. opts.Level and
// opts.AddSource are honoured (opts may be nil). When the sink cannot take a
// record, fallback (if not nil) gets it together with the error, so a log
// facility that went away does not swallow the records.
func NewHandler(sink Sink, opts *slog.HandlerOptions, fallback func(Record, error)) *Handler {
	h := &Handler{shared: &shared{sink: sink, fallback: fallback}, level: slog.LevelInfo}
	if opts != nil {
		if opts.Level != nil {
			h.level = opts.Level
		}
		h.addSource = opts.AddSource
	}
	return h
}

// Enabled implements slog.Handler.
func (h *Handler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level.Level() }

// Handle implements slog.Handler.
func (h *Handler) Handle(_ context.Context, r slog.Record) error {
	rec := Record{Time: r.Time, Level: r.Level, Message: r.Message}
	rec.Fields = make([]Field, 0, len(h.attrs)+r.NumAttrs())
	rec.Fields = append(rec.Fields, h.attrs...)
	prefix := groupPrefix(h.groups)
	r.Attrs(func(a slog.Attr) bool {
		rec.Fields = appendAttr(rec.Fields, prefix, a)
		return true
	})
	if h.addSource && r.PC != 0 {
		frame, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
		rec.Source = &Source{Function: frame.Function, File: frame.File, Line: frame.Line}
	}
	err := h.shared.sink.Write(rec)
	h.shared.mu.Lock()
	wasFailing := h.shared.failing
	h.shared.failing = err != nil
	h.shared.mu.Unlock()
	if err != nil && h.shared.fallback != nil {
		if !wasFailing {
			h.shared.fallback(Record{Time: time.Now(), Level: slog.LevelWarn, Message: "the native log is not taking records, writing them here instead", Fields: []Field{{Key: "error", Value: err.Error()}}}, nil)
		}
		h.shared.fallback(rec, err)
	}
	return nil
}

// WithAttrs implements slog.Handler.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	c := *h
	c.attrs = append([]Field(nil), h.attrs...)
	prefix := groupPrefix(h.groups)
	for _, a := range attrs {
		c.attrs = appendAttr(c.attrs, prefix, a)
	}
	return &c
}

// WithGroup implements slog.Handler.
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.groups = append(append([]string(nil), h.groups...), name)
	return &c
}

// Close closes the sink.
func (h *Handler) Close() error { return h.shared.sink.Close() }

// Sink is the sink the handler writes to.
func (h *Handler) Sink() Sink { return h.shared.sink }

func groupPrefix(groups []string) string {
	if len(groups) == 0 {
		return ""
	}
	return strings.Join(groups, ".") + "."
}

// appendAttr flattens one attribute (and the attributes of a group) into
// fields.
func appendAttr(fields []Field, prefix string, a slog.Attr) []Field {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return fields
	}
	if a.Value.Kind() == slog.KindGroup {
		members := a.Value.Group()
		if len(members) == 0 {
			return fields
		}
		inner := prefix
		if a.Key != "" {
			inner = prefix + a.Key + "."
		}
		for _, m := range members {
			fields = appendAttr(fields, inner, m)
		}
		return fields
	}
	return append(fields, Field{Key: prefix + a.Key, Value: valueString(a.Value)})
}

func valueString(v slog.Value) string {
	switch v.Kind() {
	case slog.KindTime:
		return v.Time().Format(time.RFC3339Nano)
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindString:
		return v.String()
	default:
		return fmt.Sprint(v.Any())
	}
}

// Line renders a record as one line of text: the message followed by
// key=value pairs. Values that contain a space, a quote or an equals sign are
// quoted, so the line reads the same in every log viewer, and it never holds a
// line break.
func Line(rec Record) string {
	var b strings.Builder
	b.WriteString(oneLine(rec.Message))
	for _, f := range rec.Fields {
		b.WriteByte(' ')
		b.WriteString(oneLine(f.Key))
		b.WriteByte('=')
		b.WriteString(quoteValue(f.Value))
	}
	if rec.Source != nil {
		b.WriteString(" source=")
		b.WriteString(quoteValue(rec.Source.File + ":" + strconv.Itoa(rec.Source.Line)))
	}
	return b.String()
}

// oneLine replaces line breaks and other control characters with a space.
func oneLine(s string) string {
	if !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func quoteValue(v string) string {
	if v == "" {
		return `""`
	}
	if strings.ContainsFunc(v, func(r rune) bool {
		return r == ' ' || r == '"' || r == '=' || r == '\\' || !unicode.IsPrint(r)
	}) {
		return strconv.Quote(v)
	}
	return v
}

// truncate shortens s to at most max bytes without cutting a character in
// two, marking the cut.
func truncate(s string, max int) string {
	const mark = "…"
	if len(s) <= max {
		return s
	}
	if max < len(mark) {
		return ""
	}
	cut := max - len(mark)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + mark
}

// Open opens the sink of this platform. It fails, with an error that says
// why, when the platform has none or the facility cannot be reached; the
// caller then logs elsewhere.
func Open(opts Options) (Sink, error) { return open(opts) }

// Target describes the sink of this platform for documentation and reports
// ("journald"); it is empty where there is none.
func Target() string { return target }
