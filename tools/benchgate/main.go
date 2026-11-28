// Command benchgate holds the benchmarks of a change to those of the commit it is based on, and tells the pull request when
// a hot path got slower.
//
//	benchgate check   -base DIR [-head DIR] [-out DIR]        measure both checkouts side by side and judge them
//	benchgate compare BASE.txt HEAD.txt                       judge two files of `go test -bench` output that exist
//	benchgate comment -result FILE -head-sha SHA              write the result of a check on its pull requests (gh, GH_TOKEN)
//
// check builds the test binaries of every package that has benchmarks, in both checkouts, and runs them in turns on the
// same machine, as many rounds as -count says, so that the slow minute of a shared runner does not fall on one side. It
// hands the two files to benchstat and calls a hot path slower when its time, memory or allocations are more than
// -threshold percent worse and benchstat does not call the difference noise. A hot path that looks slower is measured once
// more before it is believed. Which benchmarks are hot paths is in hotpaths.txt. It writes base.txt, head.txt,
// benchstat.txt, report.md and result.json to -out.
//
// comment is for the job that follows the pull request's run: the run itself has no write permission, because it runs the
// code of the pull request. It reads result.json as the untrusted input that it is, judges the rows again with its own
// rules, and writes one comment per pull request, rewriting it while the run says the same thing and when it stops.
//
// make bench-compare runs check against another commit; .github/workflows/bench.yml and bench-comment.yml call all three.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/newfoundcodes/surfmonkey/tools/internal/prcomment"
)

// deps are the parts of the world that the commands use, so that the tests can replace them.
type deps struct {
	cmd  commander
	stat statFunc
	api  func(repo, author string) prcomment.API
	hot  HotPaths
}

func realDeps() (deps, error) {
	hot, err := parseHotPaths(hotpathsText)
	if err != nil {
		return deps{}, err
	}
	return deps{
		cmd:  execCommander,
		stat: runBenchstat,
		api: func(repo, author string) prcomment.API {
			return prcomment.GH{Repo: repo, Author: author, Marker: commentMarker}
		},
		hot: hot,
	}, nil
}

func main() {
	d, err := realDeps()
	if err != nil {
		fmt.Fprintln(os.Stderr, "benchgate:", err)
		os.Exit(1)
	}
	os.Exit(run(os.Args[1:], d, os.Stdout, os.Stderr))
}

func run(args []string, d deps, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "check":
		err = cmdCheck(args[1:], d, stdout, stderr)
	case "compare":
		err = cmdCompare(args[1:], d, stdout, stderr)
	case "comment":
		err = cmdComment(args[1:], d, stdout, stderr)
	case "help", "-h", "--help":
		usage(stderr)
		return 0
	default:
		usage(stderr)
		err = fmt.Errorf("unknown command %q", args[0])
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "benchgate:", err)
		return 1
	}
	return 0
}

func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: go run ./tools/benchgate <command> [flags]

commands:
  check    measure the benchmarks of two checkouts side by side and say what got slower
  compare  say what got slower between two files of go test -bench output
  comment  write what a check found on the pull requests of a commit (needs the gh CLI and GH_TOKEN)

run a command with -h for its flags
`)
}

func rulesFlags(fs *flag.FlagSet) *Rules {
	r := &Rules{}
	fs.Float64Var(&r.Threshold, "threshold", 10, "a hot path that is worse by more than this many percent is slower")
	fs.Float64Var(&r.Alpha, "alpha", 0.01, "a difference whose p-value is above this is noise")
	return r
}

func checkRules(r Rules) error {
	if r.Threshold < 0 || r.Alpha <= 0 || r.Alpha >= 1 {
		return fmt.Errorf("the threshold has to be 0 or more and alpha between 0 and 1, not %g and %g", r.Threshold, r.Alpha)
	}
	return nil
}

// ---------------------------------------------------------------------------
// check

func cmdCheck(args []string, d deps, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	base := fs.String("base", "", "the checkout of the commit to compare with (required)")
	head := fs.String("head", ".", "the checkout of the change")
	out := fs.String("out", "bench", "where the files of the run are written")
	count := fs.Int("count", 10, "how many times each side runs each benchmark")
	benchtime := fs.String("benchtime", "500ms", "go test -benchtime: how long each run of a benchmark lasts")
	confirm := fs.Bool("confirm", true, "measure a hot path that looks slower once more before saying it is")
	baseLabel := fs.String("base-label", "", "how the report names the base: a short commit hash")
	annotate := fs.Bool("annotate", false, "print a GitHub Actions warning when a hot path got slower")
	rules := rulesFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *base == "" {
		return errors.New("-base is required: the checkout of the commit to compare with")
	}
	if err := checkRules(*rules); err != nil {
		return err
	}
	res, err := check(checkOptions{Base: *base, Head: *head, Out: *out, Count: *count, Benchtime: *benchtime, Rules: *rules, Confirm: *confirm}, d.cmd, d.stat, d.hot, stderr)
	if err != nil {
		return err
	}
	meta := reportMeta{BaseLabel: *baseLabel, Count: *count, Rules: *rules, Remeasured: res.Remeasured, Dismissed: res.Dismissed}
	return finish(res.Rows, res.BenchstatText, d.hot, meta, filepath.Join(*out, "report.md"), filepath.Join(*out, "result.json"), filepath.Join(*out, "benchstat.txt"), *annotate, stdout)
}

// finish writes the files that say what the check found and prints what a person at a terminal wants to read.
func finish(rows []Row, text string, hot HotPaths, meta reportMeta, reportPath, resultPath, textPath string, annotate bool, stdout io.Writer) error {
	if reportPath != "" {
		if err := os.WriteFile(reportPath, []byte(renderReport(rows, text, hot, meta)), 0o644); err != nil {
			return err
		}
	}
	if resultPath != "" {
		if err := writeResult(resultPath, rows); err != nil {
			return err
		}
	}
	if textPath != "" {
		if err := os.WriteFile(textPath, []byte(text), 0o644); err != nil {
			return err
		}
	}
	slower := slowerHot(sortRows(rows), hot, meta.Rules)
	_, _ = fmt.Fprintln(stdout, strings.TrimSpace(text))
	_, _ = fmt.Fprintln(stdout)
	_, _ = fmt.Fprintln(stdout, summaryLine(slower, meta))
	if annotate && len(slower) > 0 {
		_, _ = fmt.Fprintf(stdout, "::warning title=Benchmarks::%s\n", escapeCommand(summaryLine(slower, meta)))
	}
	return nil
}

func summaryLine(slower []Row, meta reportMeta) string {
	if len(slower) == 0 {
		return fmt.Sprintf("No hot path is more than %s slower than the base.", percentText(meta.Rules.Threshold))
	}
	parts := make([]string, len(slower))
	for i, r := range slower {
		parts[i] = fmt.Sprintf("%s (%s, %s)", label(r), metricName(r.Unit), changeText(r))
	}
	return fmt.Sprintf("%s more than %s slower than the base: %s.", plural(len(slower), "measurement of a hot path is", "measurements of hot paths are"), percentText(meta.Rules.Threshold), strings.Join(parts, ", "))
}

// escapeCommand makes text safe as the message of a workflow command.
func escapeCommand(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

// ---------------------------------------------------------------------------
// compare

func cmdCompare(args []string, d deps, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	report := fs.String("report", "", "write the Markdown report here")
	result := fs.String("json", "", "write result.json here")
	rules := rulesFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("compare takes the two files, the base and the change: benchgate compare base.txt head.txt")
	}
	if err := checkRules(*rules); err != nil {
		return err
	}
	csv, err := d.stat(fs.Arg(0), fs.Arg(1), rules.Alpha, true)
	if err != nil {
		return err
	}
	rows, err := parseBenchstatCSV(csv)
	if err != nil {
		return err
	}
	text, err := d.stat(fs.Arg(0), fs.Arg(1), rules.Alpha, false)
	if err != nil {
		return err
	}
	meta := reportMeta{Count: modeSamples(rows), Rules: *rules}
	return finish(rows, text, d.hot, meta, *report, *result, "", false, stdout)
}

// modeSamples is the number of runs that most of the rows have.
func modeSamples(rows []Row) int {
	counts := map[int]int{}
	for _, r := range rows {
		first, _, _ := strings.Cut(r.Samples, "+")
		if n, err := strconv.Atoi(first); err == nil {
			counts[n]++
		}
	}
	best, bestN := 0, 0
	keys := make([]int, 0, len(counts))
	for n := range counts {
		keys = append(keys, n)
	}
	sort.Ints(keys)
	for _, n := range keys {
		if counts[n] > bestN {
			best, bestN = n, counts[n]
		}
	}
	return best
}

// ---------------------------------------------------------------------------
// comment

var (
	shaText = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	repoRE  = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	urlRE   = regexp.MustCompile(`^https://[A-Za-z0-9._~:/?#@!$&'*+,;=%-]+$`)
)

func cmdComment(args []string, d deps, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("comment", flag.ContinueOnError)
	fs.SetOutput(stderr)
	result := fs.String("result", "", "result.json of the check (required)")
	sha := fs.String("head-sha", "", "the commit that the check measured, which is the head of the pull requests to tell (required)")
	repo := fs.String("repo", os.Getenv("GITHUB_REPOSITORY"), "owner/name of the repository (default $GITHUB_REPOSITORY)")
	runURL := fs.String("run-url", "", "link to the run that has the whole report")
	author := fs.String("author", "github-actions[bot]", "the login that writes the comments, which is how the comment of an earlier run is found")
	dryRun := fs.Bool("dry-run", false, "print the comment and write nothing")
	rules := rulesFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *result == "" || *sha == "" {
		return errors.New("-result and -head-sha are required")
	}
	if !shaText.MatchString(*sha) {
		return fmt.Errorf("-head-sha %q is not a commit hash", *sha)
	}
	if !repoRE.MatchString(*repo) {
		return fmt.Errorf("-repo %q is not owner/name", *repo)
	}
	if *runURL != "" && !urlRE.MatchString(*runURL) {
		return fmt.Errorf("-run-url %q is not an https link", *runURL)
	}
	if err := checkRules(*rules); err != nil {
		return err
	}
	f, err := os.Open(*result)
	if err != nil {
		return err
	}
	rows, err := readResult(f)
	_ = f.Close()
	if err != nil {
		return err
	}
	if *dryRun {
		_, err = fmt.Fprint(stdout, renderComment(slowerHot(rows, d.hot, *rules), *rules, *sha, *runURL))
		return err
	}
	return comment(rows, d.hot, *rules, *sha, *runURL, d.api(*repo, *author), stdout)
}
