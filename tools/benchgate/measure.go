package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// commander runs a program in a directory, with more environment than the process has, and returns what it printed on
// stdout. The tests give it a fake.
type commander func(dir string, env []string, name string, args ...string) ([]byte, error)

func execCommander(dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, lastLines(stderr.String()+stdout.String(), 30))
	}
	return stdout.Bytes(), nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// statFunc is benchstat: it compares two files of benchmark output and prints a table, or the same as CSV.
type statFunc func(base, head string, alpha float64, csv bool) (string, error)

// benchstatModule pins the version of benchstat, so that the output that parseBenchstatCSV reads does not change under it.
const benchstatModule = "golang.org/x/perf/cmd/benchstat@v0.0.0-20261117185222-4febdb082b2c"

// runBenchstat runs the benchstat that BENCHSTAT names, or else the pinned one through go run.
func runBenchstat(base, head string, alpha float64, csv bool) (string, error) {
	args := []string{"-alpha", strconv.FormatFloat(alpha, 'g', -1, 64)}
	if csv {
		args = append(args, "-format", "csv")
	}
	// benchstat heads its columns with the names it was given, so two files of one folder are named without the folder.
	dir := ""
	if filepath.Dir(base) == filepath.Dir(head) {
		dir, base, head = filepath.Dir(base), filepath.Base(base), filepath.Base(head)
	}
	args = append(args, base, head)
	name, full := "go", append([]string{"run", benchstatModule}, args...)
	if path := os.Getenv("BENCHSTAT"); path != "" {
		name, full = path, args
	}
	cmd := exec.Command(name, full...) //nolint:gosec // G702: BENCHSTAT names the benchstat to run, on purpose
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("benchstat: %w\n%s", err, lastLines(stderr.String(), 20))
	}
	return stdout.String(), nil
}

// ---------------------------------------------------------------------------
// which packages have benchmarks

// benchmarksIn lists the benchmarks that a Go test file declares: functions called Benchmark, or Benchmark and something
// that does not begin with a lower case letter, that take a *testing.B. The file is parsed, because a test of a tool like this
// one holds the source of benchmarks in its strings.
func benchmarksIn(path string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Benchmark") || fn.Type.Params == nil || len(fn.Type.Params.List) != 1 {
			continue
		}
		name := strings.TrimPrefix(fn.Name.Name, "Benchmark")
		if r, _ := utf8.DecodeRuneInString(name); name != "" && unicode.IsLower(r) {
			continue // Benchmarklower is not a benchmark to go test
		}
		star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		if sel, ok := star.X.(*ast.SelectorExpr); !ok || sel.Sel.Name != "B" {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

// findBenchmarks lists the benchmarks below root, by the directory of their package relative to root, the way go names
// them without the word Benchmark. The folders that are not part of the Go code are not looked into.
func findBenchmarks(root string) (map[string][]string, error) {
	found := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (name == "node_modules" || name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		names, err := benchmarksIn(path)
		if err != nil {
			return err
		}
		if len(names) == 0 {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		found[rel] = append(found[rel], names...)
		return nil
	})
	for rel := range found {
		sort.Strings(found[rel])
	}
	return found, err
}

// ---------------------------------------------------------------------------
// measuring two trees side by side

// pairing is a package with benchmarks and its two test binaries; one is empty when that side has no benchmarks in it.
type pairing struct {
	rel        string
	base, head string
}

// session measures the benchmarks of two checkouts. The same machine, the same minute: each round runs every package on
// both sides, one after the other, and the side that goes first alternates, so that a neighbour that gets busy, or a
// machine that warms up, does not fall on one side only.
type session struct {
	cmd        commander
	log        io.Writer
	baseRoot   string
	headRoot   string
	out        string // base.txt and head.txt are written here, and the test binaries below bin/
	benchtime  string
	pairs      []pairing
	roundsDone int
}

func (s *session) file(side string) string { return filepath.Join(s.out, side+".txt") }

// prepare builds a test binary per package and side, and starts both files empty.
func (s *session) prepare() error {
	baseBench, err := findBenchmarks(s.baseRoot)
	if err != nil {
		return err
	}
	headBench, err := findBenchmarks(s.headRoot)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var rels []string
	for _, m := range []map[string][]string{baseBench, headBench} {
		for rel := range m {
			if !seen[rel] {
				seen[rel] = true
				rels = append(rels, rel)
			}
		}
	}
	sort.Strings(rels)
	if len(rels) == 0 {
		return fmt.Errorf("there are no benchmarks in %s or in %s", s.baseRoot, s.headRoot)
	}
	for _, side := range []string{"base", "head"} {
		if err := os.WriteFile(s.file(side), nil, 0o644); err != nil {
			return err
		}
	}
	for i, rel := range rels {
		p := pairing{rel: rel}
		if _, ok := baseBench[rel]; ok {
			if p.base, err = s.build(s.baseRoot, rel, fmt.Sprintf("base-%d.test", i)); err != nil {
				return err
			}
		}
		if _, ok := headBench[rel]; ok {
			if p.head, err = s.build(s.headRoot, rel, fmt.Sprintf("head-%d.test", i)); err != nil {
				return err
			}
		}
		_, _ = fmt.Fprintf(s.log, "benchgate: built %s\n", rel)
		s.pairs = append(s.pairs, p)
	}
	return nil
}

func (s *session) build(root, rel, name string) (string, error) {
	bin := filepath.Join(s.out, "bin", name)
	if _, err := s.cmd(root, nil, "go", "test", "-c", "-o", bin, "./"+rel); err != nil {
		return "", fmt.Errorf("building the benchmarks of %s in %s: %w", rel, root, err)
	}
	return bin, nil
}

// measure runs rounds rounds. only, when it is not nil, limits them to the packages and the benchmarks it names.
func (s *session) measure(rounds int, only map[string][]string) error {
	for r := 0; r < rounds; r++ {
		for _, p := range s.pairs {
			pattern := "."
			if only != nil {
				names := only[p.rel]
				if len(names) == 0 {
					continue
				}
				quoted := make([]string, len(names))
				for i, n := range names {
					quoted[i] = regexp.QuoteMeta(n)
				}
				pattern = "^(" + strings.Join(quoted, "|") + ")$"
			}
			sides := []struct{ name, root, bin string }{
				{"base", s.baseRoot, p.base},
				{"head", s.headRoot, p.head},
			}
			if s.roundsDone%2 == 1 {
				sides[0], sides[1] = sides[1], sides[0]
			}
			for _, side := range sides {
				if side.bin == "" {
					continue
				}
				if err := s.runOne(side.name, side.root, side.bin, p.rel, pattern); err != nil {
					return err
				}
			}
		}
		s.roundsDone++
		_, _ = fmt.Fprintf(s.log, "benchgate: round %d of %d done\n", r+1, rounds)
	}
	return nil
}

func (s *session) runOne(side, root, bin, rel, pattern string) error {
	out, err := s.cmd(filepath.Join(root, filepath.FromSlash(rel)), []string{"SURFMONKEY_SKIP_BROWSER_TESTS=1"}, bin,
		"-test.run=^$", "-test.bench="+pattern, "-test.benchmem", "-test.count=1", "-test.benchtime="+s.benchtime)
	if err != nil {
		return fmt.Errorf("running the benchmarks of %s (%s): %w", rel, side, err)
	}
	var keep bytes.Buffer
	for _, line := range strings.Split(string(out), "\n") {
		for _, prefix := range []string{"goos:", "goarch:", "pkg:", "cpu:", "Benchmark"} {
			if strings.HasPrefix(line, prefix) {
				keep.WriteString(line + "\n")
				break
			}
		}
	}
	f, err := os.OpenFile(s.file(side), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(keep.Bytes()); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// ---------------------------------------------------------------------------
// the whole check

type checkOptions struct {
	Base, Head, Out string
	Count           int
	Benchtime       string
	Rules           Rules
	Confirm         bool // measure again what looks slower, before it is called slower
}

type checkResult struct {
	Rows          []Row
	BenchstatText string
	Remeasured    []string // the hot paths that looked slower and were measured again
	Dismissed     []string // those of them that were not slower the second time
}

// judge compares the two files with benchstat.
func (s *session) judge(stat statFunc, alpha float64) ([]Row, string, error) {
	csv, err := stat(s.file("base"), s.file("head"), alpha, true)
	if err != nil {
		return nil, "", err
	}
	rows, err := parseBenchstatCSV(csv)
	if err != nil {
		return nil, "", err
	}
	text, err := stat(s.file("base"), s.file("head"), alpha, false)
	return rows, text, err
}

// suspects names the hot paths that got slower, the way measure's only wants them: by package directory.
func (s *session) suspects(slower []Row) map[string][]string {
	only := map[string][]string{}
	for _, r := range slower {
		for _, p := range s.pairs {
			if r.Package == p.rel || strings.HasSuffix(r.Package, "/"+p.rel) {
				top, _, _ := strings.Cut(r.Name, "/")
				if !contains(only[p.rel], top) {
					only[p.rel] = append(only[p.rel], top)
				}
			}
		}
	}
	return only
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func label(r Row) string { return shortPackage(r.Package) + " " + r.Name }

// check measures the base and the change, says what got slower, and, when it is told to, measures the hot paths that look
// slower once more before it believes it: noise is a difference that is not there the second time.
func check(opts checkOptions, cmd commander, stat statFunc, hot HotPaths, log io.Writer) (checkResult, error) {
	var res checkResult
	var err error
	if opts.Out, err = filepath.Abs(opts.Out); err != nil {
		return res, err
	}
	if opts.Base, err = filepath.Abs(opts.Base); err != nil {
		return res, err
	}
	if opts.Head, err = filepath.Abs(opts.Head); err != nil {
		return res, err
	}
	if opts.Count < 1 {
		return res, fmt.Errorf("the number of runs has to be at least 1, not %d", opts.Count)
	}
	if opts.Count < 6 {
		_, _ = fmt.Fprintf(log, "benchgate: with %d runs a side, a difference can hardly be called more than noise; use 6 or more\n", opts.Count)
	}
	if err := os.MkdirAll(filepath.Join(opts.Out, "bin"), 0o755); err != nil {
		return res, err
	}
	defer func() { _ = os.RemoveAll(filepath.Join(opts.Out, "bin")) }() // tens of megabytes of test binaries
	s := &session{cmd: cmd, log: log, baseRoot: opts.Base, headRoot: opts.Head, out: opts.Out, benchtime: opts.Benchtime}
	if err := s.prepare(); err != nil {
		return res, err
	}
	if err := s.measure(opts.Count, nil); err != nil {
		return res, err
	}
	rows, text, err := s.judge(stat, opts.Rules.Alpha)
	if err != nil {
		return res, err
	}
	if first := slowerHot(rows, hot, opts.Rules); opts.Confirm && len(first) > 0 {
		for _, r := range first {
			if name := label(r); !contains(res.Remeasured, name) {
				res.Remeasured = append(res.Remeasured, name)
			}
		}
		_, _ = fmt.Fprintf(log, "benchgate: %d hot path(s) look slower; measuring them again\n", len(first))
		if err := s.measure(opts.Count, s.suspects(first)); err != nil {
			return res, err
		}
		if rows, text, err = s.judge(stat, opts.Rules.Alpha); err != nil {
			return res, err
		}
		still := map[string]bool{}
		for _, r := range slowerHot(rows, hot, opts.Rules) {
			still[label(r)] = true
		}
		for _, name := range res.Remeasured {
			if !still[name] {
				res.Dismissed = append(res.Dismissed, name)
			}
		}
	}
	res.Rows, res.BenchstatText = rows, text
	return res, nil
}
