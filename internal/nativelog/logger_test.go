package nativelog

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeLogger writes a stand-in for logger(1): it records, for every line of
// its standard input, its process id, its arguments and the line.
func fakeLogger(t *testing.T) (command, out string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	dir := shortTempDir(t)
	out = filepath.Join(dir, "out.txt")
	command = filepath.Join(dir, "logger")
	script := `#!/bin/sh
while IFS= read -r line; do
  printf '%s|%s|%s\n' "$$" "$*" "$line" >> "` + out + `"
  case "$line" in *die-now*) exit 0;; esac
done
`
	if err := os.WriteFile(command, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return command, out
}

type loggedLine struct{ pid, args, text string }

// waitLines waits until the fake has written n lines.
func waitLines(t *testing.T, out string, n int) []loggedLine {
	t.Helper()
	var lines []loggedLine
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		data, _ := os.ReadFile(out)
		lines = lines[:0]
		for _, l := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
			if l == "" {
				continue
			}
			parts := strings.SplitN(l, "|", 3)
			if len(parts) == 3 {
				lines = append(lines, loggedLine{parts[0], parts[1], parts[2]})
			}
		}
		if len(lines) >= n {
			return lines
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("only %d of %d lines arrived: %v", len(lines), n, lines)
	return nil
}

func TestLoggerSinkFilesRecordsByLevel(t *testing.T) {
	cmd, out := fakeLogger(t)
	sink, err := OpenLogger(cmd, "surfmonkey")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sink.Name(), "unified log") || !strings.Contains(sink.Name(), cmd) {
		t.Errorf("Name %q", sink.Name())
	}
	log := slog.New(NewHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug}, nil))
	log.Debug("d1")
	log.Info("i1", "k", "v w")
	log.Info("i2")
	log.Warn("w1")
	log.Error("e1", "err", "bad thing")
	lines := waitLines(t, out, 5)
	if err := sink.Close(); err != nil {
		t.Error(err)
	}

	byText := map[string]loggedLine{}
	for _, l := range lines {
		byText[l.text] = l
	}
	for text, wantArgs := range map[string]string{
		"surfmonkey: d1":                 "-t surfmonkey -p daemon.debug",
		`surfmonkey: i1 k="v w"`:         "-t surfmonkey -p daemon.info",
		"surfmonkey: i2":                 "-t surfmonkey -p daemon.info",
		"surfmonkey: w1":                 "-t surfmonkey -p daemon.warning",
		`surfmonkey: e1 err="bad thing"`: "-t surfmonkey -p daemon.err",
	} {
		l, ok := byText[text]
		if !ok {
			t.Errorf("no line %q in %v", text, lines)
			continue
		}
		if l.args != wantArgs {
			t.Errorf("%q was filed with %q, want %q", text, l.args, wantArgs)
		}
	}
	// One process per severity: the two info records share one, the others differ.
	if byText["surfmonkey: i2"].pid != byText[`surfmonkey: i1 k="v w"`].pid {
		t.Error("records of one level should go through one logger process")
	}
	pids := map[string]bool{}
	for _, l := range lines {
		pids[l.pid] = true
	}
	if len(pids) != 4 {
		t.Errorf("%d logger processes for 4 levels: %v", len(pids), pids)
	}
}

func TestLoggerSinkKeepsOneLinePerRecord(t *testing.T) {
	cmd, out := fakeLogger(t)
	sink, err := OpenLogger(cmd, "surfmonkey")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.Close() }()
	log := slog.New(NewHandler(sink, nil, nil))
	log.Info("first\nsecond", "stack", "a\nb\nc")
	log.Info("long", "blob", strings.Repeat("é", 3000))
	log.Info("last")
	lines := waitLines(t, out, 3)
	if len(lines) != 3 {
		t.Fatalf("%d lines for 3 records: %v", len(lines), lines)
	}
	if lines[0].text != `surfmonkey: first second stack="a\nb\nc"` {
		t.Errorf("line breaks: %q", lines[0].text)
	}
	if len(lines[1].text) > maxLoggerLine || !strings.HasSuffix(lines[1].text, "…") || !strings.HasPrefix(lines[1].text, `surfmonkey: long blob=`) {
		t.Errorf("a long record is cut at %d bytes on a character boundary: %d bytes, ends %q", maxLoggerLine, len(lines[1].text), lines[1].text[len(lines[1].text)-6:])
	}
	if lines[2].text != "surfmonkey: last" {
		t.Errorf("%q", lines[2].text)
	}
}

func TestLoggerSinkStartsAgainWhenAProcessDies(t *testing.T) {
	cmd, out := fakeLogger(t)
	raw, err := OpenLogger(cmd, "surfmonkey")
	if err != nil {
		t.Fatal(err)
	}
	sink := raw.(*loggerSink)
	defer func() { _ = sink.Close() }()

	if err := sink.Write(Record{Level: slog.LevelInfo, Message: "one"}); err != nil {
		t.Fatal(err)
	}
	if err := sink.Write(Record{Level: slog.LevelInfo, Message: "die-now"}); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	dying := sink.proc["daemon.info"]
	sink.mu.Unlock()
	select {
	case <-dying.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the fake logger did not exit")
	}
	if err := sink.Write(Record{Level: slog.LevelInfo, Message: "two"}); err != nil {
		t.Fatalf("a write after the process died: %v", err)
	}
	lines := waitLines(t, out, 3)
	if lines[2].text != "surfmonkey: two" || lines[2].pid == lines[0].pid {
		t.Errorf("the record after the exit should go through a new process: %v", lines)
	}
}

func TestLoggerSinkClose(t *testing.T) {
	cmd, out := fakeLogger(t)
	raw, err := OpenLogger(cmd, "surfmonkey")
	if err != nil {
		t.Fatal(err)
	}
	sink := raw.(*loggerSink)
	for _, l := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
		if err := sink.Write(Record{Level: l, Message: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	waitLines(t, out, 4)
	sink.mu.Lock()
	procs := make([]*loggerProc, 0, len(sink.proc))
	for _, p := range sink.proc {
		procs = append(procs, p)
	}
	sink.mu.Unlock()
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	for _, p := range procs {
		select {
		case <-p.done:
		default:
			t.Error("Close returns after the logger processes have exited")
		}
	}
	if err := sink.Write(Record{Message: "late"}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("writing after Close: %v", err)
	}
	if err := sink.Close(); err != nil {
		t.Errorf("closing twice: %v", err)
	}
}

func TestOpenLoggerErrors(t *testing.T) {
	dir := shortTempDir(t)
	if _, err := OpenLogger(filepath.Join(dir, "absent"), "x"); err == nil || !strings.Contains(err.Error(), "logger command is not available") {
		t.Errorf("a missing command: %v", err)
	}
	notExec := filepath.Join(dir, "plain")
	if err := os.WriteFile(notExec, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenLogger(notExec, "x"); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Errorf("a file that cannot run: %v", err)
	}
	if _, err := OpenLogger(dir, "x"); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Errorf("a directory: %v", err)
	}
}

func TestLoggerSinkIsSafeForConcurrentUse(t *testing.T) {
	cmd, out := fakeLogger(t)
	sink, err := OpenLogger(cmd, "surfmonkey")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.Close() }()
	log := slog.New(NewHandler(sink, nil, nil))
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				log.Info(fmt.Sprintf("g%d-%d", g, i))
			}
		}(g)
	}
	wg.Wait()
	lines := waitLines(t, out, 100)
	seen := make([]string, 0, len(lines))
	for _, l := range lines {
		seen = append(seen, l.text)
	}
	sort.Strings(seen)
	for i := 1; i < len(seen); i++ {
		if seen[i] == seen[i-1] {
			t.Fatalf("line %q arrived twice", seen[i])
		}
	}
	if len(lines) != 100 {
		t.Errorf("%d lines, want 100", len(lines))
	}
	for _, l := range lines {
		if !strings.HasPrefix(l.text, "surfmonkey: g") {
			t.Errorf("garbled line %q: records interleaved", l.text)
		}
	}
}
