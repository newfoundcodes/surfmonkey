package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/tools/internal/prcomment"
)

func testDeps(t *testing.T, st *statSequence, api prcomment.API) deps {
	t.Helper()
	return deps{
		cmd:  (&fakeGo{}).run,
		stat: st.stat,
		api:  func(repo, author string) prcomment.API { return api },
		hot:  testHot(t),
	}
}

func runMain(t *testing.T, d deps, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, d, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestTheCheckCommandWritesWhatItFound(t *testing.T) {
	root := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks})
	out := filepath.Join(t.TempDir(), "bench")
	st := &statSequence{t: t, csv: []string{fixture(t, "benchstat-slower.csv")}, text: fixture(t, "benchstat-slower.txt")}
	code, stdout, stderr := runMain(t, testDeps(t, st, nil), "check", "-base", root, "-head", root, "-out", out, "-count", "6", "-benchtime", "1ms", "-confirm=false", "-base-label", "abc1234", "-annotate")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, f := range []string{"base.txt", "head.txt", "benchstat.txt", "report.md", "result.json"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("%s was not written: %v", f, err)
		}
	}
	report, _ := os.ReadFile(filepath.Join(out, "report.md"))
	if !strings.Contains(string(report), "than `abc1234`") || !strings.Contains(string(report), "6 runs each") {
		t.Errorf("report.md:\n%s", report)
	}
	for _, want := range []string{
		"CounterInc-2         380.9n",
		"3 measurements of hot paths are more than 10 % slower than the base: internal/metrics CounterInc (time, +34.99%)",
		"::warning title=Benchmarks::3 measurements of hot paths are more than 10 %25 slower than the base",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if !strings.Contains(stderr, "built internal/metrics") {
		t.Errorf("stderr does not say what it did:\n%s", stderr)
	}
	result, _ := os.ReadFile(filepath.Join(out, "result.json"))
	if rows, err := readResult(bytes.NewReader(result)); err != nil || len(slowerHot(rows, testHot(t), testRules)) != 3 {
		t.Errorf("result.json does not tell what report.md tells: %v, %d rows", err, len(rows))
	}
}

func TestTheCheckCommandWhenNothingGotSlower(t *testing.T) {
	root := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks})
	st := &statSequence{t: t, csv: []string{""}, text: "no table"}
	code, stdout, stderr := runMain(t, testDeps(t, st, nil), "check", "-base", root, "-head", root, "-out", t.TempDir(), "-count", "6", "-annotate")
	if code != 0 || !strings.Contains(stdout, "No hot path is more than 10 % slower than the base.") || strings.Contains(stdout, "::warning") {
		t.Errorf("exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
}

func TestTheCompareCommand(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	for _, f := range []string{a, b} { // the fake benchstat insists that what it is given exists
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := &statSequence{t: t, csv: []string{fixture(t, "benchstat-slower.csv")}, text: fixture(t, "benchstat-slower.txt")}
	report, result := filepath.Join(dir, "r.md"), filepath.Join(dir, "r.json")
	code, stdout, stderr := runMain(t, testDeps(t, st, nil), "compare", "-report", report, "-json", result, a, b)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "3 measurements of hot paths are more than 10 % slower") {
		t.Errorf("stdout:\n%s", stdout)
	}
	if data, _ := os.ReadFile(report); !strings.Contains(string(data), "6 runs each") {
		t.Errorf("the report counts the runs from the rows, and says:\n%s", data)
	}
	if _, err := os.Stat(result); err != nil {
		t.Error(err)
	}

	for _, args := range [][]string{{"compare"}, {"compare", "only-one"}, {"compare", "-alpha", "2", a, b}, {"compare", "-threshold", "-1", a, b}} {
		if code, _, stderr := runMain(t, testDeps(t, st, nil), args...); code != 1 || stderr == "" {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
}

func TestTheCommentCommand(t *testing.T) {
	dir := t.TempDir()
	result := filepath.Join(dir, "result.json")
	if err := writeResult(result, slowerRows(t)); err != nil {
		t.Fatal(err)
	}
	sha := "0123456789abcdef0123456789abcdef01234567"
	api := newFakeAPI(5)
	d := testDeps(t, &statSequence{t: t}, api)

	code, stdout, stderr := runMain(t, d, "comment", "-result", result, "-head-sha", sha, "-repo", "o/r", "-run-url", "https://github.com/o/r/actions/runs/9")
	if code != 0 || !strings.Contains(stdout, "#5: wrote the comment") {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	if body := api.created[5]; !strings.Contains(body, "summary of the run](https://github.com/o/r/actions/runs/9)") || !strings.Contains(body, "`0123456789ab`") {
		t.Errorf("the comment:\n%s", body)
	}

	t.Setenv("GITHUB_REPOSITORY", "env/repo")
	code, stdout, _ = runMain(t, d, "comment", "-result", result, "-head-sha", sha, "-dry-run")
	if code != 0 || !strings.HasPrefix(stdout, commentMarker) || len(api.updated) != 0 {
		t.Errorf("a dry run: exit %d, %q, %v", code, stdout, api.updated)
	}

	for name, args := range map[string][]string{
		"no result":                    {"comment", "-head-sha", sha},
		"no sha":                       {"comment", "-result", result},
		"a sha that is not one":        {"comment", "-result", result, "-head-sha", "HEAD; rm -rf /"},
		"a repository that is not one": {"comment", "-result", result, "-head-sha", sha, "-repo", "../../etc"},
		"a link that is not one":       {"comment", "-result", result, "-head-sha", sha, "-run-url", "javascript:alert(1)"},
		"a link that closes the link":  {"comment", "-result", result, "-head-sha", sha, "-run-url", "https://x.example/a)[b](https://evil.example"},
		"a result that is not there":   {"comment", "-result", filepath.Join(dir, "none.json"), "-head-sha", sha},
		"alpha out of range":           {"comment", "-result", result, "-head-sha", sha, "-alpha", "0"},
	} {
		if code, _, stderr := runMain(t, d, args...); code != 1 || stderr == "" {
			t.Errorf("%s: exit %d, stderr %q", name, code, stderr)
		}
	}
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte("{}"), 0o644)
	if code, _, stderr := runMain(t, d, "comment", "-result", bad, "-head-sha", sha); code != 1 || !strings.Contains(stderr, "version") {
		t.Errorf("a result of no version: exit %d, stderr %q", code, stderr)
	}
}

func TestTheCommandLine(t *testing.T) {
	d := testDeps(t, &statSequence{t: t}, nil)
	if code, _, stderr := runMain(t, d); code != 2 || !strings.Contains(stderr, "usage:") {
		t.Errorf("no command: exit %d, %q", code, stderr)
	}
	if code, _, stderr := runMain(t, d, "frobnicate"); code != 1 || !strings.Contains(stderr, `unknown command "frobnicate"`) {
		t.Errorf("an unknown command: exit %d, %q", code, stderr)
	}
	for _, args := range [][]string{{"help"}, {"check", "-h"}, {"compare", "-h"}, {"comment", "-h"}} {
		if code, _, _ := runMain(t, d, args...); code != 0 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if code, _, stderr := runMain(t, d, "check"); code != 1 || !strings.Contains(stderr, "-base is required") {
		t.Errorf("check without a base: exit %d, %q", code, stderr)
	}
	if code, _, stderr := runMain(t, d, "check", "-base", "x", "-alpha", "1"); code != 1 || !strings.Contains(stderr, "alpha") {
		t.Errorf("check with an alpha that is not one: exit %d, %q", code, stderr)
	}
}

func TestRunsWhatItIsGiven(t *testing.T) {
	out, err := execCommander(t.TempDir(), nil, "go", "version")
	if err != nil || !strings.HasPrefix(string(out), "go version") {
		t.Errorf("go version printed %q, %v", out, err)
	}
	if _, err := execCommander(t.TempDir(), nil, "go", "nonsense"); err == nil || !strings.Contains(err.Error(), "go nonsense") || !strings.Contains(err.Error(), "unknown command") {
		t.Errorf("a command that fails does not say what it was, and what it said: %v", err)
	}
	if got := lastLines("a\nb\nc\nd\n", 2); got != "c\nd" {
		t.Errorf("lastLines = %q", got)
	}
	if got := lastLines("a", 5); got != "a" {
		t.Errorf("lastLines = %q", got)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the rest runs shell scripts")
	}
	out, err = execCommander(t.TempDir(), []string{"BENCHGATE_X=seen"}, "sh", "-c", "echo $BENCHGATE_X")
	if err != nil || strings.TrimSpace(string(out)) != "seen" {
		t.Errorf("the environment of the command: %q, %v", out, err)
	}
}

func TestRunsTheBenchstatThatItIsToldTo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for benchstat")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "benchstat")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$@\" > "+filepath.Join(dir, "args")+"\nif [ \"$3\" = fail ]; then echo 'no such file' >&2; exit 1; fi\necho table\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BENCHSTAT", script)
	out, err := runBenchstat("a.txt", "b.txt", 0.01, true)
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil || strings.TrimSpace(out) != "table" || strings.TrimSpace(string(args)) != "-alpha 0.01 -format csv a.txt b.txt" {
		t.Errorf("csv: %q, %v, args %q", out, err, args)
	}
	if _, err = runBenchstat("a.txt", "b.txt", 0.05, false); err != nil {
		t.Error(err)
	}
	if args, _ = os.ReadFile(filepath.Join(dir, "args")); strings.TrimSpace(string(args)) != "-alpha 0.05 a.txt b.txt" {
		t.Errorf("text: args %q", args)
	}
	if _, err := runBenchstat("fail", "b.txt", 0.01, false); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("a benchstat that fails: %v", err)
	}
}

func TestTheHotPathsThatAreCompiledIn(t *testing.T) {
	d, err := realDeps()
	if err != nil || len(d.hot) == 0 || d.cmd == nil || d.stat == nil || d.api("o/r", "bot") == nil {
		t.Errorf("realDeps() = %+v, %v", d, err)
	}
}

// With the real go and the real benchstat, on two small modules, one of which does three times the work of the other. It
// needs benchstat: BENCHSTAT names a binary, or go run fetches the pinned one when BENCHGATE_FETCH_BENCHSTAT is set.
func TestOnTwoRealModules(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs benchmarks")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
	if os.Getenv("BENCHSTAT") == "" && os.Getenv("BENCHGATE_FETCH_BENCHSTAT") == "" {
		t.Skip("set BENCHSTAT to a benchstat binary, or BENCHGATE_FETCH_BENCHSTAT=1, to run this against the real thing")
	}
	module := func(work int) string {
		return tree(t, map[string]string{
			"go.mod":                       "module example.com/speed\n\ngo 1.22\n",
			"internal/speed/speed.go":      "package speed\n\nvar Sink int\n\nfunc Work() {\n\tfor i := 0; i < " + strconv.Itoa(work) + "; i++ {\n\t\tSink += i % 7\n\t}\n}\n",
			"internal/speed/speed_test.go": "package speed\n\nimport \"testing\"\n\nfunc BenchmarkWork(b *testing.B) {\n\tfor i := 0; i < b.N; i++ {\n\t\tWork()\n\t}\n}\n",
		})
	}
	base, head := module(20000), module(60000)
	out := filepath.Join(t.TempDir(), "out")
	hot := HotPaths{}
	var log bytes.Buffer
	res, err := check(checkOptions{Base: base, Head: head, Out: out, Count: 6, Benchtime: "30ms", Rules: testRules, Confirm: true}, execCommander, runBenchstat, hot, &log)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	slower := slowerHot(res.Rows, hot, testRules)
	if len(slower) != 1 || slower[0].Name != "Work" || slower[0].Unit != "sec/op" {
		t.Fatalf("slower: %+v\nrows: %+v\nlog: %s", slower, res.Rows, log.String())
	}
	if pct, _ := slower[0].percent(); pct < 100 {
		t.Errorf("three times the work reads as %s", slower[0].Change)
	}
	if len(res.Remeasured) != 1 || len(res.Dismissed) != 0 {
		t.Errorf("remeasured %v, dismissed %v", res.Remeasured, res.Dismissed)
	}
	if !strings.Contains(res.BenchstatText, "sec/op") {
		t.Errorf("benchstat text:\n%s", res.BenchstatText)
	}
}
