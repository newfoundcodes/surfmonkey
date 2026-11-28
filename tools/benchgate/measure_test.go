package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// tree writes files below a new folder and returns it.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const metricsBenchmarks = `package metrics

import "testing"

func BenchmarkCounterInc(b *testing.B)       {}
func BenchmarkHistogramObserve(b *testing.B) {}
`

// fakeGo stands in for the go tool and for the test binaries it builds: it records what ran, in order, and prints the
// output of a benchmark that tells the two sides apart.
type fakeGo struct {
	mu    sync.Mutex
	calls []string // "build base internal/metrics", "run head internal/metrics ."
	fail  func(call string) error
}

func (f *fakeGo) run(dir string, env []string, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var call string
	switch {
	case name == "go" && len(args) >= 4 && args[0] == "test" && args[1] == "-c":
		bin := args[3]
		call = "build " + strings.TrimSuffix(filepath.Base(bin), ".test") + " " + strings.TrimPrefix(args[4], "./")
		if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
			return nil, err
		}
	default:
		side := "base"
		if strings.Contains(filepath.Base(name), "head") {
			side = "head"
		}
		pattern := ""
		for _, a := range args {
			if v, ok := strings.CutPrefix(a, "-test.bench="); ok {
				pattern = v
			}
		}
		call = fmt.Sprintf("run %s %s %s", side, filepath.ToSlash(dir[strings.LastIndex(dir, "internal"):]), pattern)
		if !contains(env, "SURFMONKEY_SKIP_BROWSER_TESTS=1") {
			return nil, errors.New("the benchmarks run without SURFMONKEY_SKIP_BROWSER_TESTS=1")
		}
	}
	f.calls = append(f.calls, call)
	if f.fail != nil {
		if err := f.fail(call); err != nil {
			return nil, err
		}
	}
	if strings.HasPrefix(call, "build") {
		return nil, nil
	}
	ns := "10.0"
	if strings.Contains(call, "head") {
		ns = "20.0"
	}
	pkg, bench := "internal/metrics", "CounterInc"
	for _, other := range []struct{ pkg, bench string }{{"internal/new", "Newcomer"}, {"internal/other", "Other"}} {
		if strings.Contains(call, other.pkg) {
			pkg, bench = other.pkg, other.bench
		}
	}
	return []byte("goos: linux\ngoarch: amd64\npkg: example.com/m/" + pkg + "\ncpu: X\nBenchmark" + bench + "-2\t100\t" + ns + " ns/op\t0 B/op\t0 allocs/op\nlog: not a result\nPASS\nok  \texample.com/m\t1.0s\n"), nil
}

func (f *fakeGo) runs() []string {
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "run ") {
			out = append(out, c)
		}
	}
	return out
}

func TestFindsTheBenchmarksOfTheGoCode(t *testing.T) {
	root := tree(t, map[string]string{
		"internal/metrics/m_test.go":       metricsBenchmarks,
		"internal/other/o_test.go":         "package other\n\nfunc TestNothing(t *testing.T) {}\nfunc BenchmarkLooksLikeOne(b *testing.B, extra int) {}\n",
		"internal/x/x_test.go":             "package x\n\nfunc Benchmark_snake(b *testing.B) {}\nfunc Benchmarklower(b *testing.B) {}\nfunc Benchmark(b *testing.B) {}\n",
		"internal/x/x.go":                  "package x\n\nfunc BenchmarkNotATest(b *testing.B) {}\n",
		"docs/node_modules/p/p_test.go":    "package p\n\nfunc BenchmarkVendored(b *testing.B) {}\n",
		"internal/y/testdata/t_test.go":    "package t\n\nfunc BenchmarkFixture(b *testing.B) {}\n",
		".hidden/h_test.go":                "package h\n\nfunc BenchmarkHidden(b *testing.B) {}\n",
		"_skipped/s_test.go":               "package s\n\nfunc BenchmarkSkipped(b *testing.B) {}\n",
		"deep/er/and/deeper/d_test.go":     "package d\n\nfunc BenchmarkDeep(b *testing.B) {}\n",
		"root_test.go":                     "package root\n\nfunc BenchmarkRoot(b *testing.B) {}\n",
		"internal/metrics/second_test.go":  "package metrics\n\nfunc BenchmarkAnother(b *testing.B) {}\n",
		"internal/z/z_external_test.go":    "package z_test\n\nfunc BenchmarkExternal(b *testing.B) {}\n",
		"internal/w/w_test.go":             "package w\n\n// func BenchmarkCommented(b *testing.B) {}\nvar source = `\nfunc BenchmarkInAString(b *testing.B) {}\n`\n",
		"internal/v/v_test.go":             "package v\n\nfunc (s suite) BenchmarkMethod(b *testing.B) {}\nfunc BenchmarkWrongType(b *testing.T) {}\nfunc BenchmarkNoType(b int) {}\nfunc BenchmarkTwo(b *testing.B, c int) {}\nfunc BenchmarkNone() {}\nfunc BenchmarkOK(tb *tst.B) {}\n",
		"internal/metrics/metrics_help.go": "package metrics\n",
	})
	got, err := findBenchmarks(root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"internal/metrics":   "Another CounterInc HistogramObserve",
		"internal/x":         " _snake", // Benchmark with no name, and Benchmark_snake; Benchmarklower is not a benchmark
		"deep/er/and/deeper": "Deep",
		".":                  "Root",
		"internal/z":         "External",
		"internal/v":         "OK", // a method, a wrong type, the wrong number of parameters and no parameter are not benchmarks
	}
	if len(got) != len(want) {
		t.Errorf("found %v, want the packages of %v", got, want)
	}
	for pkg, names := range want {
		if g := strings.Join(got[pkg], " "); g != names {
			t.Errorf("%s: %q, want %q", pkg, g, names)
		}
	}
}

func TestAGoFileThatDoesNotParseIsAnError(t *testing.T) {
	root := tree(t, map[string]string{"internal/x/x_test.go": "package x\n\nfunc BenchmarkBroken(b *testing.B) {\n"})
	if _, err := findBenchmarks(root); err == nil {
		t.Error("a test file that is not Go was skipped")
	}
}

func newSession(t *testing.T, base, head string, cmd commander) *session {
	t.Helper()
	return &session{cmd: cmd, log: &bytes.Buffer{}, baseRoot: base, headRoot: head, out: t.TempDir(), benchtime: "10ms"}
}

func TestMeasuresTheTwoSidesInTurns(t *testing.T) {
	base := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks})
	head := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks, "internal/new/n_test.go": "package n\n\nfunc BenchmarkNewcomer(b *testing.B) {}\n"})
	f := &fakeGo{}
	s := newSession(t, base, head, f.run)
	if err := os.MkdirAll(filepath.Join(s.out, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.prepare(); err != nil {
		t.Fatal(err)
	}
	if err := s.measure(4, nil); err != nil {
		t.Fatal(err)
	}
	wantBuilds := "build base-0 internal/metrics, build head-0 internal/metrics, build head-1 internal/new"
	if got := strings.Join(f.calls[:3], ", "); got != wantBuilds {
		t.Errorf("builds:\n got %s\nwant %s", got, wantBuilds)
	}
	// Round 1: base first; round 2: head first; and so on. The package that only the change has runs on one side.
	want := []string{
		"run base internal/metrics .", "run head internal/metrics .", "run head internal/new .",
		"run head internal/metrics .", "run base internal/metrics .", "run head internal/new .",
		"run base internal/metrics .", "run head internal/metrics .", "run head internal/new .",
		"run head internal/metrics .", "run base internal/metrics .", "run head internal/new .",
	}
	if got := f.runs(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("runs:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for side, ns := range map[string]string{"base": "10.0 ns/op", "head": "20.0 ns/op"} {
		data, err := os.ReadFile(s.file(side))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if strings.Count(text, "BenchmarkCounterInc-2") != 4 || !strings.Contains(text, ns) {
			t.Errorf("%s.txt does not hold 4 runs of the %s side:\n%s", side, side, text)
		}
		if newcomers := strings.Count(text, "BenchmarkNewcomer-2"); (side == "head") != (newcomers == 4) || (side == "base" && newcomers != 0) {
			t.Errorf("%s.txt holds %d runs of the benchmark that only the change has", side, newcomers)
		}
		if strings.Contains(text, "PASS") || strings.Contains(text, "not a result") || strings.Contains(text, "ok  ") {
			t.Errorf("%s.txt holds more than the results:\n%s", side, text)
		}
		if strings.Count(text, "pkg: example.com/m/internal/metrics") != 4 {
			t.Errorf("%s.txt does not say whose results they are before each run", side)
		}
	}
}

func TestRunsOnlyWhatIsNamed(t *testing.T) {
	root := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks, "internal/other/o_test.go": "package o\n\nfunc BenchmarkOther(b *testing.B) {}\n"})
	f := &fakeGo{}
	s := newSession(t, root, root, f.run)
	if err := os.MkdirAll(filepath.Join(s.out, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.prepare(); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	if err := s.measure(1, map[string][]string{"internal/metrics": {"CounterInc", "Sub.Name"}}); err != nil {
		t.Fatal(err)
	}
	want := `run base internal/metrics ^(CounterInc|Sub\.Name)$, run head internal/metrics ^(CounterInc|Sub\.Name)$`
	if got := strings.Join(f.calls, ", "); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestSaysWhichBuildOrRunFailed(t *testing.T) {
	root := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks})
	for _, c := range []struct{ fail, want string }{
		{"build head-0 internal/metrics", "building the benchmarks of internal/metrics"},
		{"run head internal/metrics .", "running the benchmarks of internal/metrics (head)"},
	} {
		f := &fakeGo{fail: func(call string) error {
			if call == c.fail {
				return errors.New("boom")
			}
			return nil
		}}
		_, err := check(checkOptions{Base: root, Head: root, Out: t.TempDir(), Count: 2, Benchtime: "10ms", Rules: testRules}, f.run, nil, nil, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "boom") {
			t.Errorf("%s: %v", c.fail, err)
		}
	}
	empty := tree(t, map[string]string{"README.md": "nothing"})
	if _, err := check(checkOptions{Base: empty, Head: empty, Out: t.TempDir(), Count: 2, Rules: testRules}, (&fakeGo{}).run, nil, nil, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "no benchmarks") {
		t.Errorf("a tree without benchmarks: %v", err)
	}
	if _, err := check(checkOptions{Base: root, Head: root, Out: t.TempDir(), Count: 0, Rules: testRules}, (&fakeGo{}).run, nil, nil, &bytes.Buffer{}); err == nil {
		t.Error("no runs at all was accepted")
	}
}

// statSequence answers benchstat with what the test says, one table per call, and says that what it was given exists.
type statSequence struct {
	t       *testing.T
	csv     []string
	text    string
	csvCall int
}

func (s *statSequence) stat(base, head string, alpha float64, csv bool) (string, error) {
	s.t.Helper()
	for _, p := range []string{base, head} {
		if _, err := os.Stat(p); err != nil {
			s.t.Errorf("benchstat was given %s, which does not exist", p)
		}
	}
	if alpha != testRules.Alpha {
		s.t.Errorf("alpha = %g", alpha)
	}
	if !csv {
		return s.text, nil
	}
	i := min(s.csvCall, len(s.csv)-1)
	s.csvCall++
	return s.csv[i], nil
}

func TestChecksWhatLooksSlowerOnceMoreBeforeCallingItSlower(t *testing.T) {
	root := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks, "internal/other/o_test.go": "package o\n\nfunc BenchmarkOther(b *testing.B) {}\n"})
	slower := fixture(t, "benchstat-slower.csv")
	calm := strings.NewReplacer("+34.99%", "~", "+100.00%", "~", "+42.86%", "~").Replace(slower)

	for _, c := range []struct {
		name          string
		second        string
		wantDismissed int
		wantSlower    int
	}{
		{"it was not there the second time", calm, 1, 0},
		{"it was there both times", slower, 0, 1},
	} {
		f := &fakeGo{}
		st := &statSequence{t: t, csv: []string{slower, c.second}, text: "table"}
		var log bytes.Buffer
		res, err := check(checkOptions{Base: root, Head: root, Out: t.TempDir(), Count: 3, Benchtime: "10ms", Rules: testRules, Confirm: true}, f.run, st.stat, testHot(t), &log)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := len(res.Dismissed); got != c.wantDismissed {
			t.Errorf("%s: dismissed %v", c.name, res.Dismissed)
		}
		if len(res.Remeasured) != 1 || res.Remeasured[0] != "internal/metrics CounterInc" {
			t.Errorf("%s: measured again %v, want the one benchmark once although it is slower in three units", c.name, res.Remeasured)
		}
		if got := len(slowerHot(res.Rows, testHot(t), testRules)); (got > 0) != (c.wantSlower > 0) {
			t.Errorf("%s: %d slower rows at the end", c.name, got)
		}
		// Three rounds of everything, then three of the one benchmark that looked slower, in the package that has it.
		again := 0
		for _, r := range f.runs() {
			if strings.HasSuffix(r, " ^(CounterInc)$") {
				again++
			}
		}
		if again != 6 {
			t.Errorf("%s: %d runs of the suspect, want 3 rounds on 2 sides:\n%s", c.name, again, strings.Join(f.runs(), "\n"))
		}
		for _, r := range f.runs() {
			if strings.Contains(r, "internal/other") && strings.Contains(r, "^(") {
				t.Errorf("%s: %s was measured again although nothing in it looked slower", c.name, r)
			}
		}
		if res.BenchstatText != "table" {
			t.Errorf("%s: benchstat text %q", c.name, res.BenchstatText)
		}
	}

	// Without -confirm the first look is the only one.
	f := &fakeGo{}
	st := &statSequence{t: t, csv: []string{slower, calm}, text: "table"}
	res, err := check(checkOptions{Base: root, Head: root, Out: t.TempDir(), Count: 3, Benchtime: "10ms", Rules: testRules}, f.run, st.stat, testHot(t), &bytes.Buffer{})
	if err != nil || len(res.Remeasured) != 0 || st.csvCall != 1 || len(slowerHot(res.Rows, testHot(t), testRules)) == 0 {
		t.Errorf("without confirm: %+v, %v, %d looks", res, err, st.csvCall)
	}
}

func TestACheckOfAPathThatIsNotHotNeverMeasuresItTwice(t *testing.T) {
	root := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks})
	cold := HotPaths{{pkg: "internal/metrics", name: "CounterInc", hot: false}}
	st := &statSequence{t: t, csv: []string{fixture(t, "benchstat-slower.csv")}, text: "table"}
	res, err := check(checkOptions{Base: root, Head: root, Out: t.TempDir(), Count: 2, Benchtime: "10ms", Rules: testRules, Confirm: true}, (&fakeGo{}).run, st.stat, cold, &bytes.Buffer{})
	if err != nil || len(res.Remeasured) != 0 || st.csvCall != 1 {
		t.Errorf("%+v, %v, %d looks", res, err, st.csvCall)
	}
}

func TestSaysItWhenTheRunsAreFew(t *testing.T) {
	root := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks})
	var log bytes.Buffer
	st := &statSequence{t: t, csv: []string{""}, text: ""}
	if _, err := check(checkOptions{Base: root, Head: root, Out: t.TempDir(), Count: 3, Benchtime: "10ms", Rules: testRules}, (&fakeGo{}).run, st.stat, testHot(t), &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "with 3 runs a side") {
		t.Errorf("no word about the number of runs in %q", log.String())
	}
}

func TestTheTestBinariesDoNotStayBehind(t *testing.T) {
	root := tree(t, map[string]string{"internal/metrics/m_test.go": metricsBenchmarks})
	out := t.TempDir()
	st := &statSequence{t: t, csv: []string{""}, text: ""}
	if _, err := check(checkOptions{Base: root, Head: root, Out: out, Count: 6, Benchtime: "10ms", Rules: testRules}, (&fakeGo{}).run, st.stat, testHot(t), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "bin")); !os.IsNotExist(err) {
		t.Errorf("the binaries are still in %s: %v", out, err)
	}
	for _, f := range []string{"base.txt", "head.txt"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("%s is gone: %v", f, err)
		}
	}
}
