package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// harness runs the commands against a go.mod in a temporary directory and a list of releases that is served from memory.
type harness struct {
	t      *testing.T
	mod    string
	list   []byte
	err    error // what fetching the list fails with, when it is set
	wrote  int
	werr   error // what writing go.mod fails with, when it is set
	source string
}

func newHarness(t *testing.T, mod string) *harness {
	t.Helper()
	h := &harness{t: t, mod: filepath.Join(t.TempDir(), "go.mod"), list: readTestdata(t, "releases.json")}
	if err := os.WriteFile(h.mod, []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) deps() deps {
	return deps{
		fetch: func(source string) ([]byte, error) {
			h.source = source
			return h.list, h.err
		},
		write: func(path string, data []byte) error {
			h.wrote++
			if h.werr != nil {
				return h.werr
			}
			return os.WriteFile(path, data, 0o644)
		},
	}
}

func (h *harness) run(args ...string) (code int, stdout, stderr string) {
	h.t.Helper()
	var out, errb bytes.Buffer
	code = run(args, h.deps(), &out, &errb)
	return code, out.String(), errb.String()
}

func (h *harness) goMod() string {
	h.t.Helper()
	data, err := os.ReadFile(h.mod)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

const plainMod = "module x\n\ngo 1.26.0\n\nrequire y v1.0.0\n"

func TestRunPrintsTheUsage(t *testing.T) {
	h := newHarness(t, plainMod)
	if code, _, stderr := h.run(); code != 2 || !strings.Contains(stderr, "usage:") {
		t.Errorf("no command: %d, %q", code, stderr)
	}
	for _, a := range []string{"help", "-h", "--help"} {
		if code, _, stderr := h.run(a); code != 0 || !strings.Contains(stderr, "check") || !strings.Contains(stderr, "bump") {
			t.Errorf("%s: %d, %q", a, code, stderr)
		}
	}
	if code, _, stderr := h.run("upgrade"); code != 1 || !strings.Contains(stderr, `unknown command "upgrade"`) {
		t.Errorf("unknown command: %d, %q", code, stderr)
	}
	for _, cmd := range []string{"check", "bump"} {
		if code, _, stderr := h.run(cmd, "-h"); code != 0 || !strings.Contains(stderr, "-releases") {
			t.Errorf("%s -h: %d, %q", cmd, code, stderr)
		}
		if code, _, stderr := h.run(cmd, "-nonsense"); code != 1 || !strings.Contains(stderr, "gotoolchain:") {
			t.Errorf("%s -nonsense: %d, %q", cmd, code, stderr)
		}
	}
	if h.wrote != 0 {
		t.Error("a command that did nothing wrote go.mod")
	}
}

func TestCheckSaysWhereTheModuleStands(t *testing.T) {
	h := newHarness(t, plainMod)
	code, stdout, stderr := h.run("check", "-mod", h.mod)
	if code != 0 || stderr != "" {
		t.Fatalf("%d, %q", code, stderr)
	}
	for _, w := range []string{"built with go1.26.0", "newest release of go1.26 is go1.26.5", "behind", "go1.27"} {
		if !strings.Contains(stdout, w) {
			t.Errorf("missing %q in\n%s", w, stdout)
		}
	}
	if h.source != defaultReleases {
		t.Errorf("the list was read from %q, not from go.dev", h.source)
	}
	if h.goMod() != plainMod || h.wrote != 0 {
		t.Error("check changed go.mod")
	}
}

func TestCheckTakesTheListFromWhereItIsTold(t *testing.T) {
	h := newHarness(t, plainMod)
	if code, _, stderr := h.run("check", "-mod", h.mod, "-releases", "testdata/releases.json"); code != 0 {
		t.Fatalf("%d, %q", code, stderr)
	}
	if h.source != "testdata/releases.json" {
		t.Errorf("read %q", h.source)
	}
}

func TestCheckPrintsTheStateAsJSON(t *testing.T) {
	h := newHarness(t, plainMod)
	code, stdout, stderr := h.run("check", "-mod", h.mod, "-json")
	if code != 0 {
		t.Fatalf("%d, %q", code, stderr)
	}
	var got state
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v in %q", err, stdout)
	}
	want := state{Minimum: "go1.26.0", Current: "go1.26.0", Series: "go1.26", Latest: "go1.26.5", Behind: true, Newest: "go1.27.2", NewSeries: "go1.27"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestCheckWritesTheOutputsOfAStep(t *testing.T) {
	h := newHarness(t, plainMod)
	out := filepath.Join(t.TempDir(), "output")
	if err := os.WriteFile(out, []byte("earlier=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := h.run("check", "-mod", h.mod, "-output", out); code != 0 {
		t.Fatalf("%d, %q", code, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := "earlier=1\ncurrent=go1.26.0\nlatest=go1.26.5\nseries=go1.26\nnewest=go1.27.2\nbehind=true\nnew-series=go1.27\nunsupported=false\n"
	if string(data) != want {
		t.Errorf("got\n%s\nwant\n%s", data, want)
	}
}

func TestOutputsRefuseWhatCouldStartAnotherLine(t *testing.T) {
	out := filepath.Join(t.TempDir(), "output")
	for _, st := range []state{
		{Current: "go1.26.0\nbehind=false"},
		{Latest: "go1.26.5\nx=y"},
		{Series: "$(whoami)"},
		{NewSeries: "go1.27 "},
		{Newest: "go1.27.2\r\nz=1"},
	} {
		if err := appendOutput(out, st); err == nil {
			t.Errorf("%+v accepted", st)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a refused state left a file behind")
	}
	// A file that takes no more data (Linux has one) is a failure of the write, which is reported.
	if _, err := os.Stat("/dev/full"); err == nil {
		if err := appendOutput("/dev/full", state{Current: "go1.26.0"}); err == nil {
			t.Error("a write that failed was not reported")
		}
	}
	if err := appendOutput(filepath.Join(out, "no", "such", "dir"), state{}); err == nil {
		t.Error("an output that cannot be opened was accepted")
	}
}

func TestCheckFailsWithAReasonThatNamesWhatFailed(t *testing.T) {
	h := newHarness(t, plainMod)
	missing := filepath.Join(t.TempDir(), "nope", "go.mod")
	if code, _, stderr := h.run("check", "-mod", missing); code != 1 || !strings.Contains(stderr, "nope") {
		t.Errorf("a go.mod that is not there: %d, %q", code, stderr)
	}

	h.err = errors.New("go.dev answered 503 Service Unavailable")
	if code, _, stderr := h.run("check", "-mod", h.mod); code != 1 || !strings.Contains(stderr, "the list of releases: go.dev answered 503") {
		t.Errorf("no list: %d, %q", code, stderr)
	}

	h.err = nil
	h.list = []byte("<html>")
	if code, _, stderr := h.run("check", "-mod", h.mod); code != 1 || !strings.Contains(stderr, "the list of releases: not the JSON") {
		t.Errorf("a list that is not JSON: %d, %q", code, stderr)
	}

	h.list = readTestdata(t, "releases.json")
	if err := os.WriteFile(h.mod, []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := h.run("check", "-mod", h.mod); code != 1 || !strings.Contains(stderr, "no go line") {
		t.Errorf("a go.mod with no go line: %d, %q", code, stderr)
	}

	if err := os.WriteFile(h.mod, []byte(plainMod), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := h.run("check", "-mod", h.mod, "-output", filepath.Join(t.TempDir(), "no", "dir", "out")); code != 1 || stderr == "" {
		t.Errorf("an output that cannot be written: %d, %q", code, stderr)
	}
}

func TestBumpWritesTheNewestReleaseOfTheSeries(t *testing.T) {
	h := newHarness(t, plainMod)
	code, stdout, stderr := h.run("bump", "-mod", h.mod)
	if code != 0 || stderr != "" {
		t.Fatalf("%d, %q", code, stderr)
	}
	if !strings.Contains(stdout, "toolchain go1.26.0 -> go1.26.5") {
		t.Errorf("said %q", stdout)
	}
	want := "module x\n\ngo 1.26.0\n\ntoolchain go1.26.5\n\nrequire y v1.0.0\n"
	if got := h.goMod(); got != want {
		t.Errorf("go.mod is\n%s\nwant\n%s", got, want)
	}

	// The next run finds nothing to do, and does not write.
	h.wrote = 0
	code, stdout, _ = h.run("bump", "-mod", h.mod)
	if code != 0 || !strings.Contains(stdout, "nothing to do") || h.wrote != 0 || h.goMod() != want {
		t.Errorf("the second run: %d, %q, %d writes", code, stdout, h.wrote)
	}
}

func TestBumpChangesTheLineThatIsThere(t *testing.T) {
	h := newHarness(t, "module x\n\ngo 1.26.0\n\ntoolchain go1.26.2\n")
	if code, stdout, stderr := h.run("bump", "-mod", h.mod); code != 0 || !strings.Contains(stdout, "go1.26.2 -> go1.26.5") {
		t.Fatalf("%d, %q, %q", code, stdout, stderr)
	}
	if got := h.goMod(); got != "module x\n\ngo 1.26.0\n\ntoolchain go1.26.5\n" {
		t.Errorf("go.mod is\n%s", got)
	}
}

func TestBumpStaysInTheSeries(t *testing.T) {
	// go1.27.2 is out, and is not what a module that needs go 1.26 is moved to.
	h := newHarness(t, plainMod)
	if code, _, stderr := h.run("bump", "-mod", h.mod); code != 0 {
		t.Fatalf("%d, %q", code, stderr)
	}
	if got := h.goMod(); strings.Contains(got, "1.27") {
		t.Errorf("moved to the next series:\n%s", got)
	}
}

func TestBumpNeverMovesBack(t *testing.T) {
	const ahead = "module x\n\ngo 1.26.0\n\ntoolchain go1.26.9\n"
	h := newHarness(t, ahead)
	code, stdout, _ := h.run("bump", "-mod", h.mod)
	if code != 0 || !strings.Contains(stdout, "nothing to do") || h.goMod() != ahead || h.wrote != 0 {
		t.Errorf("%d, %q, %q", code, stdout, h.goMod())
	}
}

func TestBumpLeavesAnUnsupportedSeriesToAPerson(t *testing.T) {
	const old = "module x\n\ngo 1.24.0\n"
	h := newHarness(t, old)
	code, _, stderr := h.run("bump", "-mod", h.mod)
	if code != 1 || !strings.Contains(stderr, "no longer supported") || h.goMod() != old || h.wrote != 0 {
		t.Errorf("%d, %q, %q", code, stderr, h.goMod())
	}
}

func TestBumpReportsWhatItCannotWrite(t *testing.T) {
	h := newHarness(t, plainMod)
	h.werr = errors.New("read-only file system")
	if code, _, stderr := h.run("bump", "-mod", h.mod); code != 1 || !strings.Contains(stderr, "read-only file system") {
		t.Errorf("%d, %q", code, stderr)
	}
	if h.goMod() != plainMod {
		t.Error("go.mod changed although the write failed")
	}
	h.err = errors.New("no network")
	if code, _, stderr := h.run("bump", "-mod", h.mod); code != 1 || !strings.Contains(stderr, "no network") {
		t.Errorf("no list: %d, %q", code, stderr)
	}
}

func TestTheRealWriterKeepsTheModeOfTheFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits")
	}
	path := filepath.Join(t.TempDir(), "go.mod")
	if err := os.WriteFile(path, []byte(plainMod), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := realDeps().write(path, []byte("module y\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
}

func TestFetchReadsTheListOverHTTPS(t *testing.T) {
	body := readTestdata(t, "releases.json")
	var asked string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		switch r.URL.Path {
		case "/dl/":
			_, _ = w.Write(body)
		case "/big":
			_, _ = w.Write(make([]byte, maxListBytes+1))
		case "/exact":
			_, _ = w.Write(make([]byte, maxListBytes))
		case "/cut":
			// Says there is more than is sent, and hangs up.
			w.Header().Set("Content-Length", "100000")
			_, _ = w.Write([]byte("[{"))
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	get := fetcher(srv.Client())

	got, err := get(srv.URL + "/dl/?mode=json")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("%v, %d bytes", err, len(got))
	}
	if asked != "/dl/?mode=json" {
		t.Errorf("asked for %q", asked)
	}
	if _, err := get(srv.URL + "/gone"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a page that is not there: %v", err)
	}
	if _, err := get(srv.URL + "/big"); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("a list that is too big: %v", err)
	}
	if data, err := get(srv.URL + "/exact"); err != nil || len(data) != maxListBytes {
		t.Errorf("a list of exactly the limit: %v, %d bytes", err, len(data))
	}
	if data, err := get(srv.URL + "/cut"); err == nil {
		t.Errorf("a list that was cut short was read: %q", data)
	}
	srv.Close()
	if _, err := get(srv.URL + "/dl/"); err == nil {
		t.Error("a server that is gone was read")
	}
}

func TestFetchReadsFilesAndRefusesPlainHTTP(t *testing.T) {
	get := fetcher(http.DefaultClient)
	if data, err := get("testdata/releases.json"); err != nil || !bytes.Equal(data, readTestdata(t, "releases.json")) {
		t.Errorf("a file: %v", err)
	}
	if _, err := get("testdata/not-there.json"); err == nil {
		t.Error("a file that is not there")
	}
	// A refused address is refused before any connection is made: a client that fails the test if it is used.
	trap := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("a request was made over plain HTTP")
		return nil, errors.New("not here")
	})}
	if _, err := fetcher(trap)("http://go.dev/dl/?mode=json"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("plain HTTP: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
