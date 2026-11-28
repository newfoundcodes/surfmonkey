package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeReports(t *testing.T, reports ...Report) []string {
	t.Helper()
	dir := t.TempDir()
	paths := make([]string, 0, len(reports))
	for i, r := range reports {
		d := filepath.Join(dir, string(rune('a'+i)))
		if err := writeReport(d, r); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, filepath.Join(d, "report.json"))
	}
	return paths
}

func TestRunPrintsTheUsage(t *testing.T) {
	w := newWorld(t)
	a, _, errb := w.app()
	if code := a.run(nil); code != 2 || !strings.Contains(errb.String(), "usage:") {
		t.Errorf("no command: %d, %q", code, errb.String())
	}
	for _, h := range []string{"help", "-h", "--help"} {
		a, _, errb = w.app()
		if code := a.run([]string{h}); code != 0 || !strings.Contains(errb.String(), "compare") {
			t.Errorf("%s: %d, %q", h, code, errb.String())
		}
	}
	a, _, errb = w.app()
	if code := a.run([]string{"verify"}); code != 1 || !strings.Contains(errb.String(), `unknown command "verify"`) {
		t.Errorf("an unknown command: %d, %q", code, errb.String())
	}
	for _, cmd := range []string{"check", "build", "compare"} {
		a, _, errb = w.app()
		if code := a.run([]string{cmd, "-h"}); code != 0 || !strings.Contains(errb.String(), "-summary") && !strings.Contains(errb.String(), "-out") {
			t.Errorf("%s -h: %d, %q", cmd, code, errb.String())
		}
		a, _, errb = w.app()
		if code := a.run([]string{cmd, "-nonsense"}); code != 1 || !strings.Contains(errb.String(), "repro:") {
			t.Errorf("%s -nonsense: %d, %q", cmd, code, errb.String())
		}
	}
}

func TestRunRefusesWhatCannotBeRight(t *testing.T) {
	w := newWorld(t)
	for _, args := range [][]string{
		{"check", "-targets", "linux"},
		{"check", "-version", "1 2"},
		{"check", "extra"},
		{"build", "-out", t.TempDir(), "-targets", ""},
		{"build", "-out", t.TempDir(), "extra"},
		{"build"},
		{"compare"},
		{"compare", "one.json"},
	} {
		a, _, errb := w.app()
		if code := a.run(args); code != 1 || !strings.HasPrefix(errb.String(), "repro:") && !strings.Contains(errb.String(), "repro:") {
			t.Errorf("%v: %d, %q", args, code, errb.String())
		}
	}
	if len(w.calls) != 0 {
		t.Errorf("a command that was refused ran %v", w.calls)
	}
}

func TestBuildWritesTheReportOfWhatItMade(t *testing.T) {
	w := newWorld(t)
	a, out, errb := w.app()
	dir := filepath.Join(t.TempDir(), "report")
	code := a.run([]string{"build", "-repo", w.repo, "-out", dir, "-targets", "linux/amd64,darwin/arm64", "-version", "1.2.3"})
	if code != 0 {
		t.Fatalf("%d: %s", code, errb.String())
	}
	rep, err := readReport(filepath.Join(dir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Version != "1.2.3" || len(rep.Binaries) != 2 || rep.Binaries[1].Target != "darwin/arm64" {
		t.Errorf("the report: %+v", rep)
	}
	if !strings.Contains(out.String(), "built 1.2.3") || !strings.Contains(out.String(), rep.Binaries[0].SHA256) {
		t.Errorf("what was printed:\n%s", out.String())
	}
	// It builds where it is told and in the environment that it was given.
	s := w.ran("bash ")[0]
	if s.dir != w.repo || s.getenv("TZ") != "America/New_York" {
		t.Errorf("the build ran in %s with TZ %q", s.dir, s.getenv("TZ"))
	}
	var raw map[string]any
	data, _ := os.ReadFile(filepath.Join(dir, "report.json"))
	if err := json.Unmarshal(data, &raw); err != nil || raw["go"] != "go1.26.0" {
		t.Errorf("the file: %s (%v)", data, err)
	}
}

func TestBuildFailsWhenTheBuildDoes(t *testing.T) {
	w := newWorld(t)
	w.buildErr = errBoom
	a, _, errb := w.app()
	dir := t.TempDir()
	if code := a.run([]string{"build", "-repo", w.repo, "-out", dir}); code != 1 || !strings.Contains(errb.String(), "boom") {
		t.Errorf("%d, %q", code, errb.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "report.json")); err == nil {
		t.Error("a report was written for a build that failed")
	}
	// A report that cannot be written is reported.
	w = newWorld(t)
	a, _, errb = w.app()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := a.run([]string{"build", "-repo", w.repo, "-out", filepath.Join(file, "x")}); code != 1 || errb.Len() == 0 {
		t.Errorf("%d, %q", code, errb.String())
	}
}

func TestCompareSaysWhetherTheBuildsOfOtherMachinesAreTheSame(t *testing.T) {
	linux, mac, windows := sampleReport(), sampleReport(), sampleReport()
	mac.Builder, windows.Builder = "darwin/arm64", "windows/amd64"
	w := newWorld(t)

	paths := writeReports(t, linux, mac, windows)
	summary := filepath.Join(t.TempDir(), "summary.md")
	a, out, errb := w.app()
	if code := a.run(append([]string{"compare", "-summary", summary}, paths...)); code != 0 {
		t.Fatalf("%d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "all 2 binaries are the same in every build") {
		t.Errorf("what was printed:\n%s", out.String())
	}
	if md, _ := os.ReadFile(summary); !strings.Contains(string(md), "| Platform | a | b | c | Result |") {
		t.Errorf("the summary:\n%s", md)
	}

	windows.Binaries = append([]Binary(nil), windows.Binaries...)
	windows.Binaries[0].SHA256 = hashC
	paths = writeReports(t, linux, mac, windows)
	a, out, errb = w.app()
	if code := a.run(append([]string{"compare", "-summary", summary}, paths...)); code != 1 {
		t.Fatalf("builds that differ passed: %d", code)
	}
	if !strings.Contains(out.String(), "1 of 2 binaries differ: linux/amd64") {
		t.Errorf("what was printed:\n%s", out.String())
	}
	// A comparison that finds the builds different has said so in the table, and does not say it again as an error.
	if strings.Contains(errb.String(), "the builds differ") {
		t.Errorf("stderr: %q", errb.String())
	}
	if md, _ := os.ReadFile(summary); strings.Count(string(md), "### Reproducible build") != 2 {
		t.Errorf("the summary of two comparisons:\n%s", md)
	}
}

func TestCompareRefusesWhatItCannotCompare(t *testing.T) {
	w := newWorld(t)
	other := sampleReport()
	other.Commit = strings.Repeat("e", 40)
	paths := writeReports(t, sampleReport(), other)
	a, _, errb := w.app()
	if code := a.run(append([]string{"compare"}, paths...)); code != 1 || !strings.Contains(errb.String(), "not of the same build") {
		t.Errorf("reports of two commits: %d, %q", code, errb.String())
	}
	a, _, errb = w.app()
	if code := a.run([]string{"compare", paths[0], filepath.Join(t.TempDir(), "missing.json")}); code != 1 || !strings.Contains(errb.String(), "missing.json") {
		t.Errorf("a report that is not there: %d, %q", code, errb.String())
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"version": "1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, errb = w.app()
	if code := a.run([]string{"compare", paths[0], bad}); code != 1 || !strings.Contains(errb.String(), "bad.json") {
		t.Errorf("a report that is wrong: %d, %q", code, errb.String())
	}
	// A summary that cannot be written is an error and not a pass.
	a, _, errb = w.app()
	ok := writeReports(t, sampleReport(), sampleReport())
	if code := a.run(append([]string{"compare", "-summary", filepath.Join(t.TempDir(), "no", "dir", "s.md")}, ok...)); code != 1 || errb.Len() == 0 {
		t.Errorf("a summary that cannot be written: %d, %q", code, errb.String())
	}
}

func TestTheRealMachine(t *testing.T) {
	d := realDeps()
	dir := t.TempDir()
	env := os.Environ()

	out, err := d.output(dir, env, "go", "env", "GOVERSION")
	if err != nil || !goRE.MatchString(out) {
		t.Errorf("go env GOVERSION: %q, %v", out, err)
	}
	if _, err := d.output(dir, env, "go", "no-such-subcommand"); err == nil || !strings.Contains(err.Error(), "no-such-subcommand") {
		t.Errorf("a command that fails: %v", err)
	}
	if _, err := d.output(dir, env, "no-such-program-here"); err == nil {
		t.Error("a program that is not there was run")
	}

	skipOnWindows(t)
	bash, ok := lookBash()
	if !ok {
		t.Skip("bash is not available")
	}
	var buf bytes.Buffer
	if err := d.stream(&buf, dir, env, bash, "-c", "echo out; echo err >&2; exit 3"); err == nil || !strings.Contains(buf.String(), "out") || !strings.Contains(buf.String(), "err") {
		t.Errorf("stream: %q, %v", buf.String(), err)
	}
	buf.Reset()
	if err := d.stream(&buf, dir, env, bash, "-c", "pwd"); err != nil || !strings.Contains(buf.String(), filepath.Base(dir)) {
		t.Errorf("stream in a folder: %q, %v", buf.String(), err)
	}

	tmp, err := d.mkdirTemp()
	if err != nil || !strings.Contains(filepath.Base(tmp), "repro-") {
		t.Fatalf("mkdirTemp: %q, %v", tmp, err)
	}
	_ = os.Remove(tmp)
	if len(d.environ()) == 0 {
		t.Error("no environment")
	}
	start := time.Now()
	d.sleep(5 * time.Millisecond)
	if time.Since(start) < 5*time.Millisecond {
		t.Error("sleep did not wait")
	}
}

func lookBash() (string, bool) {
	p, err := exec.LookPath("bash")
	return p, err == nil
}
