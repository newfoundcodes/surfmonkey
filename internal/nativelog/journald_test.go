package nativelog

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// parseJournal decodes a datagram of the native journal protocol into
// fields, as journald does.
func parseJournal(t *testing.T, data []byte) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for len(data) > 0 {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			t.Fatalf("field without a line end: %q", data)
		}
		head := data[:nl]
		if eq := bytes.IndexByte(head, '='); eq >= 0 {
			out[string(head[:eq])] = append(out[string(head[:eq])], string(head[eq+1:]))
			data = data[nl+1:]
			continue
		}
		// NAME \n <uint64 LE length> <value> \n
		name := string(head)
		rest := data[nl+1:]
		if len(rest) < 8 {
			t.Fatalf("binary field %s is cut short", name)
		}
		n := binary.LittleEndian.Uint64(rest[:8])
		if uint64(len(rest)) < 8+n+1 || rest[8+n] != '\n' {
			t.Fatalf("binary field %s has a bad length %d", name, n)
		}
		out[name] = append(out[name], string(rest[8:8+n]))
		data = rest[8+n+1:]
	}
	return out
}

func TestJournaldDatagram(t *testing.T) {
	rec := Record{
		Time: time.Now(), Level: slog.LevelWarn, Message: "request failed",
		Fields: []Field{{"request_id", "abc123"}, {"http.status", "502"}, {"stack", "line one\nline two"}, {"empty", ""}},
		Source: &Source{Function: "pkg.Func", File: "/src/x.go", Line: 42},
	}
	data := journaldDatagram(rec, "surfmonkey")
	got := parseJournal(t, data)
	for name, want := range map[string]string{
		"MESSAGE": "request failed", "PRIORITY": "4", "SYSLOG_IDENTIFIER": "surfmonkey",
		"REQUEST_ID": "abc123", "HTTP_STATUS": "502", "STACK": "line one\nline two", "EMPTY": "",
		"CODE_FILE": "/src/x.go", "CODE_LINE": "42", "CODE_FUNC": "pkg.Func",
	} {
		if v := got[name]; len(v) != 1 || v[0] != want {
			t.Errorf("%s = %q, want %q", name, v, want)
		}
	}
	// The simple form is the one journald documents.
	if !bytes.HasPrefix(data, []byte("MESSAGE=request failed\nPRIORITY=4\nSYSLOG_IDENTIFIER=surfmonkey\n")) {
		t.Errorf("datagram starts %q", data[:80])
	}
	// A value with a line break is in the binary form: name, newline, 8 byte length, value, newline.
	var want bytes.Buffer
	want.WriteString("STACK\n")
	_ = binary.Write(&want, binary.LittleEndian, uint64(len("line one\nline two")))
	want.WriteString("line one\nline two\n")
	if !bytes.Contains(data, want.Bytes()) {
		t.Errorf("no binary encoded STACK in %q", data)
	}
}

func TestJournaldPriority(t *testing.T) {
	for level, want := range map[slog.Level]int{
		slog.LevelDebug - 4: 7, slog.LevelDebug: 7, slog.LevelInfo - 1: 7,
		slog.LevelInfo: 6, slog.LevelInfo + 2: 6,
		slog.LevelWarn: 4, slog.LevelError - 1: 4,
		slog.LevelError: 3, slog.LevelError + 8: 3,
	} {
		if got := journaldPriority(level); got != want {
			t.Errorf("journaldPriority(%v) = %d, want %d", level, got, want)
		}
	}
}

func TestJournaldFieldNames(t *testing.T) {
	for in, want := range map[string]string{
		"request_id":             "REQUEST_ID",
		"requestId":              "REQUEST_ID", // camelCase, as the request log writes it
		"durationMs":             "DURATION_MS",
		"http.requestId":         "HTTP_REQUEST_ID",
		"userAgent2Go":           "USER_AGENT2_GO",
		"HTTPStatus":             "HTTPSTATUS", // a run of capitals stays together
		"ip":                     "IP",
		"http.status":            "HTTP_STATUS",
		"user-agent":             "USER_AGENT",
		"_trusted":               "TRUSTED", // a leading underscore is the journal's own
		"__x":                    "X",
		"9lives":                 "ATTR_9LIVES",
		"":                       "ATTR",
		"...":                    "ATTR",
		"mensagem de erro":       "MENSAGEM_DE_ERRO",
		"größe":                  "GR__E", // one underscore for each non-ASCII character
		"message":                "ATTR_MESSAGE",
		"priority":               "ATTR_PRIORITY",
		"syslog_identifier":      "ATTR_SYSLOG_IDENTIFIER",
		"code.file":              "ATTR_CODE_FILE",
		strings.Repeat("a", 100): strings.Repeat("A", 64),
	} {
		if got := journaldField(in); got != want {
			t.Errorf("journaldField(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJournaldDatagramIsBounded(t *testing.T) {
	rec := Record{Message: strings.Repeat("m", 100<<10), Level: slog.LevelInfo}
	for i := 0; i < 50; i++ {
		rec.Fields = append(rec.Fields, Field{Key: fmt.Sprintf("field%d", i), Value: strings.Repeat("v", 40<<10)})
	}
	data := journaldDatagram(rec, "surfmonkey")
	if len(data) > journaldMaxDatagram+journaldMaxValue {
		t.Errorf("datagram of %d bytes is not bounded", len(data))
	}
	got := parseJournal(t, data)
	if len(got["MESSAGE"][0]) > journaldMaxMessage || !strings.HasSuffix(got["MESSAGE"][0], "…") {
		t.Errorf("message of %d bytes", len(got["MESSAGE"][0]))
	}
	if n := got["TRUNCATED_FIELDS"]; len(n) != 1 || n[0] == "0" {
		t.Errorf("a record that does not fit says how many fields were left out: %v", n)
	}
	for name, vals := range got {
		if strings.HasPrefix(name, "FIELD") && len(vals[0]) > journaldMaxValue {
			t.Errorf("%s has %d bytes", name, len(vals[0]))
		}
	}
}

// fakeJournald listens on a unix datagram socket like journald does.
type fakeJournald struct {
	path string
	conn *net.UnixConn
}

func newFakeJournald(t *testing.T, dir string) *fakeJournald {
	t.Helper()
	f := &fakeJournald{path: filepath.Join(dir, "j.sock")}
	f.listen(t)
	t.Cleanup(func() { _ = f.conn.Close() })
	return f
}

func (f *fakeJournald) listen(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("journald listens on a Unix datagram socket, which Windows does not have")
	}
	_ = os.Remove(f.path)
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: f.path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	f.conn = conn
}

func (f *fakeJournald) read(t *testing.T) map[string][]string {
	t.Helper()
	_ = f.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 1<<18)
	n, _, err := f.conn.ReadFromUnix(buf)
	if err != nil {
		t.Fatalf("nothing arrived at journald: %v", err)
	}
	return parseJournal(t, buf[:n])
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "nl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestJournaldSinkDeliversRecords(t *testing.T) {
	j := newFakeJournald(t, shortTempDir(t))
	sink, err := OpenJournald(j.path, "surfmonkey")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.Close() }()
	if !strings.Contains(sink.Name(), "journald") || !strings.Contains(sink.Name(), j.path) {
		t.Errorf("Name %q", sink.Name())
	}

	log := slog.New(NewHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug}, nil))
	log.With("node", "n1").Error("render failed", "request_id", "r-9", "error", fmt.Errorf("browser: %w", os.ErrDeadlineExceeded))
	got := j.read(t)
	for name, want := range map[string]string{
		"MESSAGE": "render failed", "PRIORITY": "3", "SYSLOG_IDENTIFIER": "surfmonkey",
		"NODE": "n1", "REQUEST_ID": "r-9", "ERROR": "browser: i/o timeout",
	} {
		if v := got[name]; len(v) != 1 || v[0] != want {
			t.Errorf("%s = %q, want %q", name, v, want)
		}
	}
	log.Debug("fine detail")
	if got := j.read(t); got["PRIORITY"][0] != "7" || got["MESSAGE"][0] != "fine detail" {
		t.Errorf("debug record: %v", got)
	}
}

func TestJournaldSinkReconnectsAfterJournaldRestarts(t *testing.T) {
	j := newFakeJournald(t, shortTempDir(t))
	sink, err := OpenJournald(j.path, "surfmonkey")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.Close() }()
	if err := sink.Write(Record{Message: "before"}); err != nil {
		t.Fatal(err)
	}
	if got := j.read(t); got["MESSAGE"][0] != "before" {
		t.Fatalf("%v", got)
	}

	// journald restarts: the old socket goes away and a new one takes its path.
	_ = j.conn.Close()
	_ = os.Remove(j.path)
	if err := sink.Write(Record{Message: "while it is down"}); err == nil {
		t.Error("with journald gone a write is an error")
	}
	j.listen(t)
	if err := sink.Write(Record{Message: "after"}); err != nil {
		t.Fatalf("the sink connects again: %v", err)
	}
	if got := j.read(t); got["MESSAGE"][0] != "after" {
		t.Errorf("%v", got)
	}
}

func TestJournaldSinkErrors(t *testing.T) {
	if _, err := OpenJournald(filepath.Join(shortTempDir(t), "absent.sock"), "x"); err == nil || !strings.Contains(err.Error(), "journald is not reachable") {
		t.Errorf("an absent socket: %v", err)
	}
	j := newFakeJournald(t, shortTempDir(t))
	sink, err := OpenJournald(j.path, "x")
	if err != nil {
		t.Fatal(err)
	}
	if err := sink.Close(); err != nil {
		t.Error(err)
	}
	if err := sink.Close(); err != nil {
		t.Errorf("closing twice: %v", err)
	}
	if err := sink.Write(Record{Message: "late"}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("writing after Close: %v", err)
	}
}

func TestJournaldSinkIsSafeForConcurrentUse(t *testing.T) {
	j := newFakeJournald(t, shortTempDir(t))
	sink, err := OpenJournald(j.path, "surfmonkey")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.Close() }()
	done := make(chan struct{})
	received := 0
	go func() {
		defer close(done)
		buf := make([]byte, 1<<16)
		for received < 200 {
			_ = j.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			if _, _, err := j.conn.ReadFromUnix(buf); err != nil {
				return
			}
			received++
		}
	}()
	log := slog.New(NewHandler(sink, nil, nil))
	for g := 0; g < 4; g++ {
		go func() {
			for i := 0; i < 50; i++ {
				log.Info("tick", "i", i)
				time.Sleep(time.Millisecond)
			}
		}()
	}
	<-done
	if received != 200 {
		t.Errorf("%d of 200 records arrived", received)
	}
}

func TestOpenWithoutJournald(t *testing.T) {
	if Target() != "journald" {
		t.Skip("journald is the sink of Linux only")
	}
	if _, err := os.Stat(JournaldSocket); err == nil {
		t.Skip("this machine runs journald")
	}
	if _, err := Open(Options{}); err == nil || !strings.Contains(err.Error(), "journald is not reachable") {
		t.Errorf("Open without journald: %v", err)
	}
}
