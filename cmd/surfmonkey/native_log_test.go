package main

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/nativelog"
)

// fakeNative is a platform log that keeps what it is given.
type fakeNative struct {
	mu      sync.Mutex
	records []nativelog.Record
	fail    error
	closed  bool
}

func (f *fakeNative) Write(r nativelog.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.records = append(f.records, r)
	return nil
}
func (f *fakeNative) Close() error { f.closed = true; return nil }
func (f *fakeNative) Name() string { return "fake log (for tests)" }
func (f *fakeNative) messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.records))
	for _, r := range f.records {
		out = append(out, r.Message)
	}
	return out
}

// withNativeLog makes the platform log a fake (or a failure to open it).
func withNativeLog(t *testing.T, sink *fakeNative, openErr error) *nativelog.Options {
	t.Helper()
	var got nativelog.Options
	old := openNativeLog
	openNativeLog = func(o nativelog.Options) (nativelog.Sink, error) {
		got = o
		if openErr != nil {
			return nil, openErr
		}
		return sink, nil
	}
	t.Cleanup(func() { openNativeLog = old })
	return &got
}

func TestNativeFormatSendsRecordsToThePlatformLog(t *testing.T) {
	for _, format := range []string{"native", "NATIVE", "Native"} {
		t.Run(format, func(t *testing.T) {
			sink := &fakeNative{}
			opened := withNativeLog(t, sink, nil)
			var stderr bytes.Buffer
			log, level := newLogger(config.LoggingConfig{Level: "info", Format: format}, &stderr)

			log.Info("request", "method", "GET", "status", 200)
			log.Debug("detail")
			log.Warn("careful", "hint", "x y")
			level.Set(slog.LevelDebug)
			log.Debug("now visible")

			if got := strings.Join(sink.messages(), "|"); got != "logging to the platform log|request|careful|now visible" {
				t.Errorf("records: %s", got)
			}
			first := sink.records[0]
			if len(first.Fields) != 1 || first.Fields[0].Key != "sink" || first.Fields[0].Value != "fake log (for tests)" {
				t.Errorf("the startup record names the sink: %+v", first.Fields)
			}
			if r := sink.records[1]; len(r.Fields) != 2 || r.Fields[0] != (nativelog.Field{Key: "method", Value: "GET"}) || r.Fields[1].Value != "200" {
				t.Errorf("attributes: %+v", r.Fields)
			}
			if sink.records[2].Level != slog.LevelWarn {
				t.Errorf("level %v", sink.records[2].Level)
			}
			if !opened.Register {
				t.Error("the server registers the platform log (the Windows event source) when it can")
			}
			if stderr.Len() != 0 {
				t.Errorf("nothing on standard error when the platform log works: %q", stderr.String())
			}
		})
	}
}

func TestNativeFormatKeepsTheSourceWhenAsked(t *testing.T) {
	sink := &fakeNative{}
	withNativeLog(t, sink, nil)
	log, _ := newLogger(config.LoggingConfig{Level: "info", Format: "native", AddSource: true}, &bytes.Buffer{})
	log.Info("here")
	last := sink.records[len(sink.records)-1]
	if last.Source == nil || !strings.HasSuffix(last.Source.File, "native_log_test.go") {
		t.Errorf("source %+v", last.Source)
	}
}

func TestNativeFormatLogsTextWhenThePlatformLogIsMissing(t *testing.T) {
	withNativeLog(t, nil, errors.New("journald is not reachable at /run/systemd/journal/socket"))
	var stderr bytes.Buffer
	log, _ := newLogger(config.LoggingConfig{Level: "info", Format: "native"}, &stderr)
	log.Info("still logging", "k", "v")

	out := stderr.String()
	if !strings.HasPrefix(out, "logging.format native: journald is not reachable at /run/systemd/journal/socket; logging text to standard error instead\n") {
		t.Errorf("the reason comes first:\n%s", out)
	}
	if !strings.Contains(out, `msg="still logging" k=v`) {
		t.Errorf("the records are logged as text:\n%s", out)
	}
}

func TestNativeFormatWritesToStandardErrorWhenThePlatformLogGoesAway(t *testing.T) {
	sink := &fakeNative{}
	withNativeLog(t, sink, nil)
	var stderr bytes.Buffer
	log, _ := newLogger(config.LoggingConfig{Level: "info", Format: "native"}, &stderr)
	log.Info("before")
	sink.mu.Lock()
	sink.fail = errors.New("socket closed")
	sink.mu.Unlock()
	log.Error("lost without the fallback", "request_id", "r1")

	out := stderr.String()
	for _, want := range []string{
		"WARN the native log is not taking records, writing them here instead error=\"socket closed\"",
		"ERROR lost without the fallback request_id=r1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("standard error lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "before") {
		t.Errorf("a record that was delivered is not repeated:\n%s", out)
	}
}

func TestOtherFormatsDoNotTouchThePlatformLog(t *testing.T) {
	opened := false
	old := openNativeLog
	openNativeLog = func(nativelog.Options) (nativelog.Sink, error) { opened = true; return &fakeNative{}, nil }
	t.Cleanup(func() { openNativeLog = old })
	for _, format := range []string{"text", "json", ""} {
		var stderr bytes.Buffer
		log, _ := newLogger(config.LoggingConfig{Level: "info", Format: format}, &stderr)
		log.Info("plain")
		if !strings.Contains(stderr.String(), "plain") {
			t.Errorf("%q: nothing written to standard error", format)
		}
	}
	if opened {
		t.Error("the platform log was opened without logging.format native")
	}
}

func TestDoctorReportsTheNativeLogSink(t *testing.T) {
	t.Run("reachable", func(t *testing.T) {
		sink := &fakeNative{}
		opened := withNativeLog(t, sink, nil)
		code, out, _ := runDoctor(t, troubledHost(), "--logging.format", "native")
		if code != 0 || !strings.Contains(out, "[ OK ] logging        native: fake log (for tests)") {
			t.Errorf("exit %d:\n%s", code, out)
		}
		if opened.Register {
			t.Error("doctor must not change the system by registering a log source")
		}
		if !sink.closed {
			t.Error("doctor closes the sink it opened")
		}
		if opened.Identifier != "surfmonkey-doctor" {
			t.Errorf("doctor files its test under its own name, got %q", opened.Identifier)
		}
	})
	t.Run("missing", func(t *testing.T) {
		withNativeLog(t, nil, errors.New("journald is not reachable at /run/systemd/journal/socket"))
		code, out, _ := runDoctor(t, troubledHost(), "--logging.format", "native")
		if code != 0 {
			t.Errorf("a warning does not fail the doctor: exit %d", code)
		}
		for _, want := range []string{"[WARN] logging", "logging.format is native but journald is not reachable", "the server logs text to standard error instead", "fix: run Surfmonkey where the"} {
			if !strings.Contains(out, want) {
				t.Errorf("the report lacks %q:\n%s", want, out)
			}
		}
	})
	t.Run("not asked for", func(t *testing.T) {
		withNativeLog(t, nil, errors.New("must not be opened"))
		_, out, _ := runDoctor(t, troubledHost())
		if strings.Contains(out, "] logging") {
			t.Errorf("no native format, no logging check:\n%s", out)
		}
	})
}

func TestServeRefusesNativeWithALogFile(t *testing.T) {
	withNativeLog(t, &fakeNative{}, nil)
	code, _, errOut := runConfig(t, nil, "config", "validate", "--logging.format", "native", "--logging.file", "/tmp/surfmonkey.log")
	if code != 2 || !strings.Contains(errOut, "logging.file cannot be combined with logging.format native") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
}
