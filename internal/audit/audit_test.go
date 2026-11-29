package audit

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLoggerWritesAndRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "logs", "audit.log")
	var out bytes.Buffer
	l, err := Open(Options{Path: path, Stdout: true, Out: &out, MaxSize: 600, MaxFiles: 3})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		l.Write(Event{Actor: Actor{Name: "ci", Kind: "key", Scopes: []string{"capture"}}, Client: "10.0.0.1", Action: "screenshot", Method: "POST", Path: "/api/v1/screenshot", Status: 200, Targets: []string{"https://example.com/"}, BytesOut: 1234, DurationMs: 50})
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	// Windows has no permission bits: every file there reads as 0666.
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	// Every line is a JSON event with a UTC time; stdout saw them all.
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 12 {
		t.Fatalf("stdout lines: %d", len(lines))
	}
	var ev Event
	if err := json.Unmarshal([]byte(lines[0]), &ev); err != nil || ev.Actor.Name != "ci" || ev.Time.Location() != time.UTC || ev.Targets[0] != "https://example.com/" {
		t.Fatalf("event: %v %+v", err, ev)
	}
	// Rotation kept at most MaxFiles files and the newest in place.
	entries, _ := filepath.Glob(path + "*")
	if len(entries) < 2 || len(entries) > 3 {
		t.Fatalf("rotated files: %v", entries)
	}
	data, _ := os.ReadFile(path)
	if len(data) == 0 || int64(len(data)) > 600 {
		t.Fatalf("current file size %d", len(data))
	}
	if l.Dropped() != 0 {
		t.Fatalf("dropped %d", l.Dropped())
	}
	// Stdout-only loggers need no file.
	so, err := Open(Options{Stdout: true, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	so.Write(Event{Action: "x"})
	_ = so.Close()
}
