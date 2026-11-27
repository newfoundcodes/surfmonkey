// Command browserupdate does the parts of the embedded browser update that are
// more than a line of shell: the changelog line that links the Chromium
// release notes, the report that the weekly pull request and the beta dry run
// carry, and the tracking issue that a failing beta build opens.
//
//	go run ./tools/browserupdate changelog --from 158.0.8127.36 --to 159.0.8200.10 --write
//	go run ./tools/browserupdate report --channel Beta --from 158.0.8127.36 --to 159.0.8200.10 --results test.json --status failure
//	go run ./tools/browserupdate issue --channel Beta --version 159.0.8200.10 --status failure --body-file report.md
//
// .github/workflows/browser-update.yml calls them, which keeps the workflow
// short and puts the logic where it has tests.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "changelog":
		err = cmdChangelog(args[1:], stdout, stderr)
	case "report":
		err = cmdReport(args[1:], stdout, stderr)
	case "issue":
		err = cmdIssue(args[1:], stdout, stderr)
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
		_, _ = fmt.Fprintln(stderr, "browserupdate:", err)
		return 1
	}
	return 0
}

func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: go run ./tools/browserupdate <command> [flags]

commands:
  changelog  add (or update) the "Embedded Chromium updated" line in the [Unreleased] section of CHANGELOG.md
  report     write the Markdown report of a browser update or a beta dry run from go test -json output
  issue      open, update or close the tracking issue of a browser channel (needs the gh CLI and GH_TOKEN)

run a command with -h for its flags
`)
}

// ---------------------------------------------------------------------------
// versions and links

var versionRE = regexp.MustCompile(`^(\d+)\.\d+\.\d+\.\d+$`)

// milestone returns the major version of a Chrome version such as
// 158.0.8127.36.
func milestone(v string) (int, error) {
	m := versionRE.FindStringSubmatch(v)
	if m == nil {
		return 0, fmt.Errorf("%q is not a Chrome version (want MAJOR.MINOR.BUILD.PATCH, e.g. 158.0.8127.36)", v)
	}
	return strconv.Atoi(m[1])
}

type link struct{ Text, URL string }

// updateLinks are the places to read what a browser version changed: the
// developer release notes of its milestone, the Chrome Releases posts that
// name the exact version (their security fix lists), and the commits since
// the version that was pinned before. All three are derived from the version
// numbers, so no one has to look them up.
func updateLinks(from, to string) ([]link, error) {
	major, err := milestone(to)
	if err != nil {
		return nil, err
	}
	links := []link{
		{"release notes", fmt.Sprintf("https://developer.chrome.com/release-notes/%d", major)},
		{"Chrome Releases", "https://chromereleases.googleblog.com/search?q=" + to},
	}
	if from != "" && from != to {
		if _, err := milestone(from); err != nil {
			return nil, err
		}
		links = append(links, link{"commits", fmt.Sprintf("https://chromium.googlesource.com/chromium/src/+log/%s..%s?n=1000", from, to)})
	}
	return links, nil
}

func markdownLinks(links []link) string {
	parts := make([]string, len(links))
	for i, l := range links {
		parts[i] = "[" + l.Text + "](" + l.URL + ")"
	}
	return strings.Join(parts, ", ")
}

// ---------------------------------------------------------------------------
// changelog

const bumpPrefix = "- Embedded Chromium updated from "

// bumpRE matches the line changelogLine writes. It deliberately does not
// start with "Embedded browser:", the line a release section needs and the
// feed reads.
var bumpRE = regexp.MustCompile(`^- Embedded Chromium updated from (\S+) to (\S+)(?: \(.*\))?\.?$`)

func changelogLine(from, to string) (string, error) {
	if from == "" {
		return "", errors.New("--from is required")
	}
	links, err := updateLinks(from, to)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%s to %s (%s).", bumpPrefix, from, to, markdownLinks(links)), nil
}

// order of the sections Keep a Changelog defines after "Changed".
var sectionsAfterChanged = map[string]bool{
	"### Deprecated": true, "### Removed": true, "### Fixed": true, "### Security": true,
}

// updateChangelog puts the bump line into the [Unreleased] section and says
// what it did: "added", "merged" (an earlier line of the same section now
// starts at the oldest version and ends at the newest), "removed" (the browser
// is back where the last release had it) or "unchanged".
func updateChangelog(doc, from, to string) (string, string, error) {
	line, err := changelogLine(from, to)
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(doc, "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == "## [Unreleased]" {
			start = i
			break
		}
	}
	if start < 0 {
		return "", "", errors.New(`the changelog has no "## [Unreleased]" section`)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") {
			end = i
			break
		}
	}

	// A bump line from an earlier update that has not been released yet: the
	// changelog describes what a release changes, so the line spans from the
	// version the last release had to the newest one.
	for i := start + 1; i < end; i++ {
		m := bumpRE.FindStringSubmatch(strings.TrimRight(lines[i], " \t"))
		if m == nil {
			continue
		}
		if m[1] == to {
			return strings.Join(dropBullet(lines, i, end), "\n"), "removed", nil
		}
		merged, err := changelogLine(m[1], to)
		if err != nil {
			return "", "", err
		}
		lines[i] = merged
		return strings.Join(lines, "\n"), "merged", nil
	}
	if from == to {
		return doc, "unchanged", nil
	}

	changed, later := -1, -1
	for i := start + 1; i < end; i++ {
		switch t := strings.TrimSpace(lines[i]); {
		case t == "### Changed":
			changed = i
		case sectionsAfterChanged[t] && later < 0:
			later = i
		}
	}
	var out []string
	switch {
	case changed >= 0:
		pos := changed + 1
		for pos < end && strings.TrimSpace(lines[pos]) == "" {
			pos++
		}
		out = append(out, lines[:pos]...)
		out = append(out, line)
		if pos < len(lines) && strings.TrimSpace(lines[pos]) != "" && !strings.HasPrefix(lines[pos], "- ") {
			out = append(out, "")
		}
		out = append(out, lines[pos:]...)
	case later >= 0:
		out = append(out, lines[:later]...)
		out = append(out, "### Changed", "", line, "")
		out = append(out, lines[later:]...)
	default:
		pos := end
		for pos > start+1 && strings.TrimSpace(lines[pos-1]) == "" {
			pos--
		}
		out = append(out, lines[:pos]...)
		out = append(out, "", "### Changed", "", line)
		out = append(out, lines[pos:]...)
	}
	return strings.Join(out, "\n"), "added", nil
}

// dropBullet removes lines[i], and the "### Changed" heading above it when it
// was the only bullet there.
func dropBullet(lines []string, i, end int) []string {
	lines = append(lines[:i:i], lines[i+1:]...)
	end--
	h := i - 1
	for h >= 0 && !strings.HasPrefix(lines[h], "#") {
		h--
	}
	if h < 0 || strings.TrimSpace(lines[h]) != "### Changed" {
		return lines
	}
	next := h + 1
	for next < end && !strings.HasPrefix(lines[next], "#") {
		if strings.TrimSpace(lines[next]) != "" {
			return lines // other entries remain in the section
		}
		next++
	}
	out := append([]string(nil), lines[:h]...)
	return append(out, lines[next:]...)
}

func cmdChangelog(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("changelog", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "the version pinned before the update (required)")
	to := fs.String("to", "", "the version pinned now (required)")
	file := fs.String("file", "CHANGELOG.md", "changelog to update")
	write := fs.Bool("write", false, "write the file; without it the line is only printed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *to == "" {
		return errors.New("--to is required")
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	updated, action, err := updateChangelog(string(data), *from, *to)
	if err != nil {
		return err
	}
	if *write && updated != string(data) {
		if err := writeFileAtomic(*file, []byte(updated)); err != nil {
			return err
		}
	}
	verb := action
	if !*write && action != "unchanged" {
		verb = "would be " + action
	}
	if _, err := fmt.Fprintf(stdout, "%s: %s\n", *file, verb); err != nil {
		return err
	}
	if action == "added" || action == "merged" {
		for _, l := range strings.Split(updated, "\n") {
			if bumpRE.MatchString(strings.TrimRight(l, " \t")) {
				_, err = fmt.Fprintln(stdout, l)
				return err
			}
		}
	}
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if st, err := os.Stat(path); err == nil {
		_ = os.Chmod(name, st.Mode().Perm())
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// ---------------------------------------------------------------------------
// test results

// event is one line of `go test -json`. Since Go 1.24 the build steps of the
// packages are reported too, with an ImportPath instead of a Package.
type event struct {
	Action     string
	Package    string
	ImportPath string
	Test       string
	Output     string
}

type failure struct {
	Package string
	Test    string // empty for a package that failed as a whole
	Output  string
	Note    string
}

type results struct {
	Packages  int
	Passed    int
	Failed    int
	Skipped   int
	Failures  []failure
	Unparsed  []string // lines that were not JSON, the tail of them
	HasEvents bool
}

const (
	headLines      = 15 // the first lines of a failure's output: the panic message, the first assertion
	tailLines      = 24 // and the last ones: which test, which goroutine
	maxOutputBytes = 2500
	maxFailures    = 20
	maxUnparsed    = 15
)

// lineBuf keeps the start and the end of an output that may be thousands of
// lines long (a timeout dumps every goroutine).
type lineBuf struct {
	head, tail []string
	omitted    int
}

func (b *lineBuf) add(l string) {
	if len(b.head) < headLines {
		b.head = append(b.head, l)
		return
	}
	b.tail = append(b.tail, l)
	if len(b.tail) > tailLines {
		b.tail = b.tail[1:]
		b.omitted++
	}
}

func (b *lineBuf) lines() []string {
	if b == nil {
		return nil
	}
	out := append([]string(nil), b.head...)
	if b.omitted > 0 {
		out = append(out, fmt.Sprintf("[… %d lines omitted …]", b.omitted))
	}
	return append(out, b.tail...)
}

type testKey struct{ pkg, test string }

// summarize reads a `go test -json` stream. A parent test whose subtest
// failed is not listed again, a package that failed without any failing test
// (a build error, a panic, a timeout, os.Exit) is listed with the end of its
// output, and a test that started and never finished counts as failed.
func summarize(r io.Reader) (results, error) {
	var res results
	outputs := map[testKey]*lineBuf{}
	running := map[testKey]bool{}
	var order []testKey
	failedTests := map[testKey]bool{}
	pkgFailed := map[string]bool{}
	pkgSeen := map[string]bool{}
	skipped, passed := 0, 0

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		var ev event
		if raw[0] != '{' || json.Unmarshal([]byte(raw), &ev) != nil || ev.Action == "" {
			res.Unparsed = append(res.Unparsed, raw)
			if len(res.Unparsed) > maxUnparsed {
				res.Unparsed = res.Unparsed[1:]
			}
			continue
		}
		res.HasEvents = true
		pkg := ev.Package
		if pkg == "" && ev.ImportPath != "" {
			pkg = strings.Fields(ev.ImportPath)[0]
		}
		key := testKey{pkg, ev.Test}
		switch ev.Action {
		case "run":
			if ev.Test != "" {
				running[key] = true
				order = append(order, key)
			}
			pkgSeen[pkg] = true
		case "output", "build-output":
			if outputs[key] == nil {
				outputs[key] = &lineBuf{}
			}
			outputs[key].add(strings.TrimRight(ev.Output, "\r\n"))
		case "pass", "skip", "fail", "build-fail":
			pkgSeen[pkg] = true
			delete(running, key)
			switch {
			case ev.Test != "" && ev.Action == "pass":
				passed++
			case ev.Test != "" && ev.Action == "skip":
				skipped++
			case ev.Test != "" && ev.Action == "fail":
				failedTests[key] = true
			case ev.Action == "fail" || ev.Action == "build-fail":
				pkgFailed[pkg] = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		return res, err
	}
	for key := range running {
		failedTests[key] = true
		if outputs[key] == nil {
			outputs[key] = &lineBuf{}
		}
		outputs[key].add("(the test started and did not finish: the package crashed, timed out or exited)")
	}
	res.Passed, res.Skipped = passed, skipped
	delete(pkgSeen, "")
	res.Packages = len(pkgSeen)

	// Leaf failures only.
	leaf := func(k testKey) bool {
		for other := range failedTests {
			if other.pkg == k.pkg && strings.HasPrefix(other.test, k.test+"/") {
				return false
			}
		}
		return true
	}
	seen := map[testKey]bool{}
	var failures []failure
	for _, k := range order {
		if !failedTests[k] || seen[k] {
			continue
		}
		seen[k] = true
		if leaf(k) {
			res.Failed++
			failures = append(failures, failure{Package: k.pkg, Test: k.test, Output: excerpt(outputs[k].lines())})
		}
	}
	pkgsWithTestFailures := map[string]bool{}
	for k := range failedTests {
		pkgsWithTestFailures[k.pkg] = true
	}
	var broken []string
	for p := range pkgFailed {
		if !pkgsWithTestFailures[p] {
			broken = append(broken, p)
		}
	}
	sort.Strings(broken)
	for _, p := range broken {
		out := outputs[testKey{p, ""}].lines()
		if len(out) == 0 {
			out = []string{"(no output)"}
		}
		failures = append(failures, failure{Package: p, Output: excerpt(out), Note: "the package failed without a failing test: build error, panic, timeout or exit"})
		res.Failed++
	}
	res.Failures = failures
	return res, nil
}

// excerpt joins the lines of one failure and, when that is still long, cuts
// the middle: the start and the end are what tell the failure.
func excerpt(lines []string) string {
	out := strings.Join(lines, "\n")
	if len(out) > maxOutputBytes {
		first, last := out[:maxOutputBytes*2/5], out[len(out)-maxOutputBytes*3/5:]
		if i := strings.LastIndexByte(first, '\n'); i > 0 {
			first = first[:i]
		}
		if i := strings.IndexByte(last, '\n'); i >= 0 {
			last = last[i+1:]
		}
		out = first + "\n[… cut …]\n" + last
	}
	return strings.TrimSpace(out)
}

// fence returns a code fence longer than any run of backticks in s.
func fence(s string) string {
	longest, run := 0, 0
	for _, c := range s {
		if c == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	if longest < 3 {
		longest = 2
	}
	return strings.Repeat("`", longest+1)
}

// ---------------------------------------------------------------------------
// report

type reportInput struct {
	Channel  string
	From, To string
	Status   string // outcome of the test step: success, failure, cancelled, skipped, or empty
	RunURL   string
	Platform string
	Results  *results // nil when there is no results file
	// PullRequest puts the explanation of the weekly pull request in front of
	// the report.
	PullRequest bool
}

func render(in reportInput) (string, error) {
	links, err := updateLinks(in.From, in.To)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if in.PullRequest {
		fmt.Fprintf(&b, "Pins Chrome for Testing `chrome-headless-shell` **%s**", in.To)
		if in.From != "" && in.From != in.To {
			fmt.Fprintf(&b, " (previously `%s`)", in.From)
		}
		b.WriteString(" as the browser embedded in every Surfmonkey binary.\n\n")
		b.WriteString("`internal/bundled/browsers.lock.json` carries the download URLs and SHA-256 checksums for all six release platforms and the SHA-256 of the reproducible archive built from each download; `CHANGELOG.md` gets one line that links the Chromium release notes. ")
		b.WriteString("The test results below are from the *Embedded browser update* workflow on Linux. The other platforms are covered by the *CI*, *Build installers* and *Reproducible bundles* runs on this branch, which are listed under Checks.\n\n")
	}
	fmt.Fprintf(&b, "### Chromium %s %s\n\n", in.Channel, in.To)
	if in.From != "" && in.From != in.To {
		fmt.Fprintf(&b, "Pinned now: `%s`. Read: %s.\n\n", in.From, markdownLinks(links))
	} else {
		fmt.Fprintf(&b, "This is the version that is pinned now. Read: %s.\n\n", markdownLinks(links))
	}

	res := in.Results
	where := ""
	if in.Platform != "" {
		where = " on " + in.Platform
	}
	switch {
	case in.Status == "cancelled" || in.Status == "skipped":
		fmt.Fprintf(&b, "**Result: not tested.** The test step was %s.", in.Status)
	case res == nil || !res.HasEvents:
		switch in.Status {
		case "success":
			b.WriteString("**Result: no test results.** The test step succeeded but wrote no result file.")
		default:
			b.WriteString("**Result: no test results.** The test step failed before it wrote any result: a build error, a download that failed, or a crash.")
		}
		if res != nil && len(res.Unparsed) > 0 {
			text := excerpt(res.Unparsed)
			f := fence(text)
			fmt.Fprintf(&b, " What it printed:\n\n%stext\n%s\n%s", f, text, f)
		}
	case res.Failed == 0 && in.Status == "failure":
		fmt.Fprintf(&b, "**Result: failed.** The test step failed, but no test did%s; look at the workflow run.", where)
	case res.Failed == 0:
		fmt.Fprintf(&b, "**Result: passed.** %d tests passed%s", res.Passed, where)
		if res.Skipped > 0 {
			fmt.Fprintf(&b, ", %d skipped", res.Skipped)
		}
		fmt.Fprintf(&b, " in %d packages.", res.Packages)
	default:
		noun := "failures"
		if res.Failed == 1 {
			noun = "failure"
		}
		fmt.Fprintf(&b, "**Result: failed.** %d %s%s, %d tests passed", res.Failed, noun, where, res.Passed)
		if res.Skipped > 0 {
			fmt.Fprintf(&b, ", %d skipped", res.Skipped)
		}
		b.WriteString(".")
	}
	if in.RunURL != "" {
		fmt.Fprintf(&b, " [Workflow run](%s).", in.RunURL)
	}
	b.WriteString("\n")

	if res != nil && len(res.Failures) > 0 {
		b.WriteString("\n#### What failed\n\n")
		for i, f := range res.Failures {
			if i == maxFailures {
				fmt.Fprintf(&b, "And %d more; the workflow run has all of them.\n", len(res.Failures)-maxFailures)
				break
			}
			summary := "<code>" + html.EscapeString(f.Package) + "</code>"
			if f.Test != "" {
				summary = "<code>" + html.EscapeString(f.Test) + "</code> in " + summary
			}
			fmt.Fprintf(&b, "<details><summary>%s</summary>\n\n", summary)
			if f.Note != "" {
				b.WriteString(f.Note + ".\n\n")
			}
			fc := fence(f.Output)
			fmt.Fprintf(&b, "%stext\n%s\n%s\n\n</details>\n\n", fc, f.Output, fc)
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n", nil
}

func cmdReport(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	channel := fs.String("channel", "Stable", "Chrome for Testing channel the tested version comes from")
	from := fs.String("from", "", "the version pinned now")
	to := fs.String("to", "", "the version that was tested (required)")
	resultsFile := fs.String("results", "", "go test -json output of the run (a missing file counts as no results)")
	status := fs.String("status", "", "outcome of the test step: success, failure, cancelled or skipped")
	runURL := fs.String("run-url", "", "link to the workflow run")
	platform := fs.String("platform", runtime.GOOS+"/"+runtime.GOARCH, "where the tests ran")
	pullRequest := fs.Bool("pull-request", false, "put the explanation of the weekly pull request in front of the report")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *to == "" {
		return errors.New("--to is required")
	}
	in := reportInput{Channel: *channel, From: *from, To: *to, Status: *status, RunURL: *runURL, Platform: *platform, PullRequest: *pullRequest}
	if *resultsFile != "" {
		data, err := os.ReadFile(*resultsFile)
		switch {
		case err == nil:
			res, err := summarize(bytes.NewReader(data))
			if err != nil {
				return err
			}
			in.Results = &res
		case !errors.Is(err, os.ErrNotExist):
			return err
		}
	}
	text, err := render(in)
	if err != nil {
		return err
	}
	_, err = io.WriteString(stdout, text)
	return err
}

// ---------------------------------------------------------------------------
// tracking issue

// issueAPI is what the issue command needs from GitHub. The real one runs the
// gh CLI; the tests use a fake.
type issueAPI interface {
	EnsureLabel(name, description string) error
	// FindOpen returns the number of the open issue with the label, or 0.
	FindOpen(label string) (int, error)
	Create(title, bodyFile, label string) (int, error)
	Edit(number int, title, bodyFile string) error
	Close(number int, comment string) error
}

// issueNames are the words of a tracking issue: the label that marks it and what it says passes or does not pass.
type issueNames struct {
	Label       string // marks the one open issue
	Subject     string // what was tried: "Chromium Beta 159.0.1.2"
	Problem     string // what is wrong when the issue is open, after the subject; empty says it does not pass the tests
	Description string // of the label, the first time it is made
}

// chromiumIssue names the issue of a Chrome for Testing channel, which is the one that the weekly preview keeps.
func chromiumIssue(channel, version string) issueNames {
	return issueNames{
		Label:       "chromium-" + strings.ToLower(channel),
		Subject:     fmt.Sprintf("Chromium %s %s", channel, version),
		Description: fmt.Sprintf("A Chromium %s build that does not pass the embedded browser tests", channel),
	}
}

// syncIssue keeps one issue per channel in step with the latest dry run: it
// opens the issue when the build fails and none is open, rewrites it when one
// is (so that there is never more than one and it names the build that fails
// now), and closes it when the build passes. A run that was cancelled or
// skipped says nothing about the build, so it leaves the issue alone.
func syncIssue(api issueAPI, channel, version, status, bodyFile, runURL string, log io.Writer) error {
	return syncIssueNamed(api, chromiumIssue(channel, version), status, bodyFile, runURL, log)
}

// syncIssueNamed is syncIssue for an issue with the words of names, so that other nightly runs (the full Chrome
// build, an old system) keep an issue of their own in the same way.
func syncIssueNamed(api issueAPI, names issueNames, status, bodyFile, runURL string, log io.Writer) error {
	if status != "success" && status != "failure" {
		_, err := fmt.Fprintf(log, "the test step was %q: the issue is left as it is\n", status)
		return err
	}
	number, err := api.FindOpen(names.Label)
	if err != nil {
		return err
	}
	if status == "success" {
		if number == 0 {
			_, err = fmt.Fprintf(log, "%s passes and no issue is open\n", names.Subject)
			return err
		}
		comment := fmt.Sprintf("%s passes the tests.", names.Subject)
		if runURL != "" {
			comment += " " + runURL
		}
		if err := api.Close(number, comment); err != nil {
			return err
		}
		_, err = fmt.Fprintf(log, "closed issue #%d\n", number)
		return err
	}
	problem := names.Problem
	if problem == "" {
		problem = "does not pass the embedded browser tests"
	}
	title := names.Subject + " " + problem
	if number != 0 {
		if err := api.Edit(number, title, bodyFile); err != nil {
			return err
		}
		_, err = fmt.Fprintf(log, "updated issue #%d\n", number)
		return err
	}
	if err := api.EnsureLabel(names.Label, names.Description); err != nil {
		return err
	}
	number, err = api.Create(title, bodyFile, names.Label)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(log, "opened issue #%d\n", number)
	return err
}

// ghCLI implements issueAPI with the gh command line tool, which reads the
// token from GH_TOKEN and the repository from GH_REPO or the checkout.
type ghCLI struct{}

func (ghCLI) run(args ...string) (string, error) {
	cmd := exec.Command("gh", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("gh %s: %w: %s", strings.Join(args[:min(len(args), 2)], " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func (g ghCLI) EnsureLabel(name, description string) error {
	_, err := g.run("label", "create", name, "--force", "--color", "FBCA04", "--description", description)
	return err
}

func (g ghCLI) FindOpen(label string) (int, error) {
	out, err := g.run("issue", "list", "--label", label, "--state", "open", "--limit", "1", "--json", "number", "--jq", ".[0].number // empty")
	if err != nil || out == "" {
		return 0, err
	}
	n, err := strconv.Atoi(out)
	if err != nil {
		return 0, fmt.Errorf("gh issue list printed %q, not an issue number", out)
	}
	return n, nil
}

func (g ghCLI) Create(title, bodyFile, label string) (int, error) {
	out, err := g.run("issue", "create", "--title", title, "--body-file", bodyFile, "--label", label)
	if err != nil {
		return 0, err
	}
	// gh prints the URL of the new issue: .../issues/42
	n, err := strconv.Atoi(out[strings.LastIndex(out, "/")+1:])
	if err != nil {
		return 0, fmt.Errorf("gh issue create printed %q, not an issue URL", out)
	}
	return n, nil
}

func (g ghCLI) Edit(number int, title, bodyFile string) error {
	_, err := g.run("issue", "edit", strconv.Itoa(number), "--title", title, "--body-file", bodyFile)
	return err
}

func (g ghCLI) Close(number int, comment string) error {
	_, err := g.run("issue", "close", strconv.Itoa(number), "--comment", comment)
	return err
}

func cmdIssue(args []string, stdout, stderr io.Writer) error {
	return runIssue(args, ghCLI{}, stdout, stderr)
}

func runIssue(args []string, api issueAPI, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("issue", flag.ContinueOnError)
	fs.SetOutput(stderr)
	channel := fs.String("channel", "Beta", "Chrome for Testing channel that was tried")
	version := fs.String("version", "", "the version that was tested (required)")
	status := fs.String("status", "", "outcome of the test step: success or failure; anything else leaves the issue alone")
	bodyFile := fs.String("body-file", "", "Markdown file with the report (required unless the build passes)")
	runURL := fs.String("run-url", "", "link to the workflow run")
	label := fs.String("label", "", "the label that marks the issue (default chromium-<channel>); another one keeps another issue")
	subject := fs.String("subject", "", "what was tried, as the title says it (default \"Chromium <channel> <version>\")")
	problem := fs.String("problem", "", "what the title says of it when it fails (default \"does not pass the embedded browser tests\")")
	labelDescription := fs.String("label-description", "", "what the label means, for when it is made (default: says it is a build that does not pass the tests)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, err := milestone(*version); err != nil {
		return fmt.Errorf("--version: %w", err)
	}
	if *status == "failure" && *bodyFile == "" {
		return errors.New("--body-file is required for a failed build")
	}
	names := chromiumIssue(*channel, *version)
	if *label != "" {
		names.Label = *label
		names.Description = "A build that does not pass the embedded browser tests"
	}
	if *subject != "" {
		names.Subject = *subject
	}
	names.Problem = *problem
	if *labelDescription != "" {
		names.Description = *labelDescription
	}
	return syncIssueNamed(api, names, *status, *bodyFile, *runURL, stdout)
}
