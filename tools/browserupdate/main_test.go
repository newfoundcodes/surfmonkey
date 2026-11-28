package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMilestoneAndLinks(t *testing.T) {
	for _, bad := range []string{"", "158", "158.0.8127", "v158.0.8127.36", "158.0.8127.36-beta", "a.b.c.d"} {
		if _, err := milestone(bad); err == nil {
			t.Errorf("milestone(%q) must fail", bad)
		}
	}
	links, err := updateLinks("158.0.8127.36", "159.0.8200.10")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"https://developer.chrome.com/release-notes/159",
		"https://chromereleases.googleblog.com/search?q=159.0.8200.10",
		"https://chromium.googlesource.com/chromium/src/+log/158.0.8127.36..159.0.8200.10?n=1000",
	}
	if len(links) != len(want) {
		t.Fatalf("links: %+v", links)
	}
	for i, w := range want {
		if links[i].URL != w {
			t.Errorf("link %d: %s, want %s", i, links[i].URL, w)
		}
	}
	// With nothing to compare with there is no commit range, and a bad
	// version is an error instead of a broken link.
	if links, _ = updateLinks("", "159.0.8200.10"); len(links) != 2 {
		t.Errorf("without a previous version: %+v", links)
	}
	if _, err := updateLinks("158.0.8127.36", "159"); err == nil {
		t.Error("a bad new version must fail")
	}
	if _, err := updateLinks("158", "159.0.8200.10"); err == nil {
		t.Error("a bad old version must fail")
	}
}

const (
	from = "158.0.8127.36"
	mid  = "159.0.8200.10"
	to   = "159.0.8200.50"
)

func line(t *testing.T, from, to string) string {
	t.Helper()
	l, err := changelogLine(from, to)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestChangelogLine(t *testing.T) {
	got := line(t, from, mid)
	want := "- Embedded Chromium updated from 158.0.8127.36 to 159.0.8200.10 ([release notes](https://developer.chrome.com/release-notes/159), [Chrome Releases](https://chromereleases.googleblog.com/search?q=159.0.8200.10), [commits](https://chromium.googlesource.com/chromium/src/+log/158.0.8127.36..159.0.8200.10?n=1000))."
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if !bumpRE.MatchString(got) {
		t.Error("the line is not recognised by the pattern that finds it again")
	}
	// The release workflow and the feed look for lines that start with
	// "Embedded browser:"; this one must never be mistaken for them.
	if strings.Contains(got, "Embedded browser:") {
		t.Error("the line looks like the 'Embedded browser:' line of a release")
	}
	if _, err := changelogLine("", mid); err == nil {
		t.Error("an empty --from must fail")
	}
}

func TestUpdateChangelog(t *testing.T) {
	bump := func(f, t2 string) string { return line(t, f, t2) }
	cases := []struct {
		name, doc, from, to, want, action string
	}{
		{
			name: "a new Changed section goes before the next release",
			doc:  "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- A thing.\n\n## [1.0.0] - 2026-01-01\n\n- Old.\n",
			from: from, to: mid, action: "added",
			want: "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- A thing.\n\n### Changed\n\n" + bump(from, mid) + "\n\n## [1.0.0] - 2026-01-01\n\n- Old.\n",
		},
		{
			name: "a new Changed section at the end of the file",
			doc:  "# Changelog\n\n## [Unreleased]\n\n### Added\n\n#### Browser\n\n- A thing.\n",
			from: from, to: mid, action: "added",
			want: "# Changelog\n\n## [Unreleased]\n\n### Added\n\n#### Browser\n\n- A thing.\n\n### Changed\n\n" + bump(from, mid) + "\n",
		},
		{
			name: "Changed goes before Fixed to keep the order of Keep a Changelog",
			doc:  "## [Unreleased]\n\n### Added\n\n- A.\n\n### Fixed\n\n- B.\n\n## [1.0.0]\n",
			from: from, to: mid, action: "added",
			want: "## [Unreleased]\n\n### Added\n\n- A.\n\n### Changed\n\n" + bump(from, mid) + "\n\n### Fixed\n\n- B.\n\n## [1.0.0]\n",
		},
		{
			name: "the line is the first one of an existing Changed section",
			doc:  "## [Unreleased]\n\n### Changed\n\n- Something else.\n\n### Fixed\n\n- B.\n",
			from: from, to: mid, action: "added",
			want: "## [Unreleased]\n\n### Changed\n\n" + bump(from, mid) + "\n- Something else.\n\n### Fixed\n\n- B.\n",
		},
		{
			name: "an empty Changed section gets the line with a blank line after it",
			doc:  "## [Unreleased]\n\n### Changed\n\n## [1.0.0]\n",
			from: from, to: mid, action: "added",
			want: "## [Unreleased]\n\n### Changed\n\n" + bump(from, mid) + "\n\n## [1.0.0]\n",
		},
		{
			name: "a second update replaces the first and keeps the oldest version",
			doc:  "## [Unreleased]\n\n### Changed\n\n" + bump(from, mid) + "\n- Something else.\n\n## [1.0.0]\n",
			from: mid, to: to, action: "merged",
			want: "## [Unreleased]\n\n### Changed\n\n" + bump(from, to) + "\n- Something else.\n\n## [1.0.0]\n",
		},
		{
			name: "back at the released version the line and its empty section go",
			doc:  "## [Unreleased]\n\n### Added\n\n- A.\n\n### Changed\n\n" + bump(from, mid) + "\n\n### Fixed\n\n- B.\n",
			from: mid, to: from, action: "removed",
			want: "## [Unreleased]\n\n### Added\n\n- A.\n\n### Fixed\n\n- B.\n",
		},
		{
			name: "back at the released version, the Changed section at the end of the file goes too",
			doc:  "## [Unreleased]\n\n### Added\n\n- A.\n\n### Changed\n\n" + bump(from, mid) + "\n",
			from: mid, to: from, action: "removed",
			want: "## [Unreleased]\n\n### Added\n\n- A.\n",
		},
		{
			name: "back at the released version, other Changed entries stay",
			doc:  "## [Unreleased]\n\n### Changed\n\n" + bump(from, mid) + "\n- Something else.\n",
			from: mid, to: from, action: "removed",
			want: "## [Unreleased]\n\n### Changed\n\n- Something else.\n",
		},
		{
			name: "nothing to say when the version did not change",
			doc:  "## [Unreleased]\n\n### Added\n\n- A.\n",
			from: from, to: from, action: "unchanged",
			want: "## [Unreleased]\n\n### Added\n\n- A.\n",
		},
		{
			name: "lines of released sections are history and stay as they are",
			doc:  "## [Unreleased]\n\n### Added\n\n- A.\n\n## [1.0.0]\n\n### Changed\n\n" + bump("150.0.7871.100", from) + "\n",
			from: from, to: mid, action: "added",
			want: "## [Unreleased]\n\n### Added\n\n- A.\n\n### Changed\n\n" + bump(from, mid) + "\n\n## [1.0.0]\n\n### Changed\n\n" + bump("150.0.7871.100", from) + "\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, action, err := updateChangelog(c.doc, c.from, c.to)
			if err != nil {
				t.Fatal(err)
			}
			if action != c.action {
				t.Errorf("action %q, want %q", action, c.action)
			}
			if got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
			// Running it again changes nothing: the weekly job rebuilds the
			// branch from main every time, and a person may run it twice.
			if action == "added" || action == "merged" {
				again, action2, err := updateChangelog(got, c.from, c.to)
				if err != nil || again != got || action2 != "merged" {
					t.Errorf("a second run: %q, %q, %v", action2, again, err)
				}
			}
		})
	}

	if _, _, err := updateChangelog("# Changelog\n\n## [1.0.0]\n", from, mid); err == nil || !strings.Contains(err.Error(), "[Unreleased]") {
		t.Errorf("without an Unreleased section: %v", err)
	}
	if _, _, err := updateChangelog("## [Unreleased]\n", "", mid); err == nil {
		t.Error("an empty --from must fail")
	}
	if _, _, err := updateChangelog("## [Unreleased]\n", from, "159"); err == nil {
		t.Error("a bad --to must fail")
	}
}

// The real changelog must accept the line: its Unreleased section has "####"
// headings inside "### Added", and the update must not be confused by them.
func TestUpdateChangelogOnTheRealFile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "CHANGELOG.md"))
	if err != nil {
		t.Skip("no CHANGELOG.md next to the tools:", err)
	}
	got, action, err := updateChangelog(string(data), from, mid)
	if err != nil {
		t.Fatal(err)
	}
	if action != "added" || !strings.Contains(got, bump(t, from, mid)) {
		t.Fatalf("action %q", action)
	}
	// Only the new section was added: remove the line and its heading again and
	// the file is what it was.
	back, action, err := updateChangelog(got, mid, from)
	if err != nil || action != "removed" || back != string(data) {
		t.Fatalf("round trip: %q, %v, identical %v", action, err, back == string(data))
	}
}

func bump(t *testing.T, f, to string) string { return line(t, f, to) }

func TestChangelogCommand(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "CHANGELOG.md")
	doc := "## [Unreleased]\n\n### Added\n\n- A.\n"
	if err := os.WriteFile(file, []byte(doc), 0o640); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer

	// Without --write the file is not touched.
	if err := cmdChangelog([]string{"--file", file, "--from", from, "--to", mid}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != doc {
		t.Fatalf("the file changed without --write:\n%s", data)
	}
	if !strings.Contains(out.String(), "would be added") || !strings.Contains(out.String(), "159.0.8200.10") {
		t.Errorf("output:\n%s", out.String())
	}

	out.Reset()
	if err := cmdChangelog([]string{"--file", file, "--from", from, "--to", mid, "--write"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(file)
	if !strings.Contains(string(data), "### Changed") || !strings.Contains(out.String(), ": added\n") {
		t.Errorf("file:\n%s\noutput:\n%s", data, out.String())
	}
	// Windows has no permission bits: every file there reads as 0666.
	if st, _ := os.Stat(file); runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 {
		t.Errorf("the file mode changed to %v", st.Mode().Perm())
	}
	if left, _ := filepath.Glob(file + ".*"); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}

	// A second update prints the merged line.
	out.Reset()
	if err := cmdChangelog([]string{"--file", file, "--from", mid, "--to", to, "--write"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), ": merged\n") || !strings.Contains(out.String(), "from "+from+" to "+to) {
		t.Errorf("output:\n%s", out.String())
	}
	if err := cmdChangelog([]string{"--file", file, "--from", from}, &out, &errOut); err == nil {
		t.Error("--to is required")
	}
}

// ---------------------------------------------------------------------------

type ev struct {
	Action, Package, ImportPath, Test, Output string
}

func stream(t *testing.T, events ...ev) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	for _, e := range events {
		m := map[string]string{"Action": e.Action}
		if e.Package != "" {
			m["Package"] = e.Package
		}
		if e.ImportPath != "" {
			m["ImportPath"] = e.ImportPath
		}
		if e.Test != "" {
			m["Test"] = e.Test
		}
		if e.Output != "" {
			m["Output"] = e.Output
		}
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	return &b
}

func TestSummarizeCountsAndLists(t *testing.T) {
	res, err := summarize(stream(t,
		ev{Action: "run", Package: "p/a", Test: "TestOK"},
		ev{Action: "pass", Package: "p/a", Test: "TestOK"},
		ev{Action: "run", Package: "p/a", Test: "TestSkip"},
		ev{Action: "skip", Package: "p/a", Test: "TestSkip"},
		ev{Action: "pass", Package: "p/a"},
		ev{Action: "run", Package: "p/b", Test: "TestParent"},
		ev{Action: "run", Package: "p/b", Test: "TestParent/one"},
		ev{Action: "output", Package: "p/b", Test: "TestParent/one", Output: "    b_test.go:9: want 1, got 2\n"},
		ev{Action: "fail", Package: "p/b", Test: "TestParent/one"},
		ev{Action: "run", Package: "p/b", Test: "TestParent/two"},
		ev{Action: "pass", Package: "p/b", Test: "TestParent/two"},
		ev{Action: "fail", Package: "p/b", Test: "TestParent"},
		ev{Action: "fail", Package: "p/b"},
	))
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed != 2 || res.Skipped != 1 || res.Failed != 1 || res.Packages != 2 {
		t.Fatalf("counts: %+v", res)
	}
	if len(res.Failures) != 1 || res.Failures[0].Test != "TestParent/one" || !strings.Contains(res.Failures[0].Output, "want 1, got 2") {
		t.Fatalf("a failed subtest is listed once, without its parent: %+v", res.Failures)
	}
}

func TestSummarizeFindsPackagesThatDiedWithoutFailingATest(t *testing.T) {
	res, err := summarize(stream(t,
		// A package that does not build (Go 1.24 and later report it with an
		// import path and no Package).
		ev{Action: "build-output", ImportPath: "p/broken [p/broken.test]", Output: "broken_test.go:3: undefined: x\n"},
		ev{Action: "build-fail", ImportPath: "p/broken [p/broken.test]"},
		ev{Action: "output", Package: "p/broken", Output: "FAIL\tp/broken [build failed]\n"},
		ev{Action: "fail", Package: "p/broken"},
		// A test that started and never finished, in a package that went down.
		ev{Action: "run", Package: "p/slow", Test: "TestHang"},
		ev{Action: "output", Package: "p/slow", Test: "TestHang", Output: "panic: test timed out after 1s\n"},
		ev{Action: "fail", Package: "p/slow"},
		// A package that exits on its own: no test, no output.
		ev{Action: "fail", Package: "p/exits"},
		// A build that failed is reported even when no result for the
		// package follows it.
		ev{Action: "build-output", ImportPath: "p/onlybuild [p/onlybuild.test]", Output: "only_test.go:1: syntax error\n"},
		ev{Action: "build-fail", ImportPath: "p/onlybuild [p/onlybuild.test]"},
	))
	if err != nil {
		t.Fatal(err)
	}
	if res.Failed != 4 {
		t.Fatalf("failures: %+v", res)
	}
	byName := map[string]failure{}
	for _, f := range res.Failures {
		byName[f.Package+" "+f.Test] = f
	}
	if f := byName["p/broken "]; !strings.Contains(f.Output, "undefined: x") || !strings.Contains(f.Output, "[build failed]") || f.Note == "" {
		t.Errorf("build failure: %+v", f)
	}
	if f := byName["p/slow TestHang"]; !strings.Contains(f.Output, "timed out") || !strings.Contains(f.Output, "did not finish") {
		t.Errorf("a test that never finished: %+v", f)
	}
	if f := byName["p/onlybuild "]; !strings.Contains(f.Output, "syntax error") {
		t.Errorf("a build failure without a package result: %+v", f)
	}
	if f := byName["p/exits "]; f.Output != "(no output)" {
		t.Errorf("silent package: %+v", f)
	}
}

func TestSummarizeKeepsTheStartAndTheEndOfLongOutput(t *testing.T) {
	events := []ev{{Action: "run", Package: "p", Test: "TestBoom"}}
	for i := 0; i < 5000; i++ {
		events = append(events, ev{Action: "output", Package: "p", Test: "TestBoom", Output: fmt.Sprintf("line %d\n", i)})
	}
	events = append(events, ev{Action: "fail", Package: "p", Test: "TestBoom"}, ev{Action: "fail", Package: "p"})
	res, err := summarize(stream(t, events...))
	if err != nil {
		t.Fatal(err)
	}
	out := res.Failures[0].Output
	for _, want := range []string{"line 0\n", "line 14\n", "lines omitted", "line 4999"} {
		if !strings.Contains(out+"\n", want) {
			t.Errorf("the excerpt lost %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "line 1000\n") {
		t.Error("the middle of the output must go")
	}
	if strings.Count(out, "\n") > headLines+tailLines+2 {
		t.Errorf("%d lines kept", strings.Count(out, "\n"))
	}

	// One very long line is cut as well, and the result keeps both ends.
	long := strings.Repeat("x", 100_000)
	if cut := excerpt([]string{"first", long, "last"}); cut != "first\n[… cut …]\nlast" {
		t.Errorf("%d bytes: %.80q", len(cut), cut)
	}
}

func TestSummarizeIgnoresWhatIsNotJSON(t *testing.T) {
	in := "go: downloading example.com/x v1.0.0\nFAIL\texample.com/x [setup failed]\n" + `{"Action":"pass","Package":"p","Test":"TestA"}` + "\n\n{broken\n"
	res, err := summarize(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasEvents || res.Passed != 1 || len(res.Unparsed) != 3 {
		t.Errorf("%+v", res)
	}
	only, _ := summarize(strings.NewReader("go: no such tool\n"))
	if only.HasEvents || len(only.Unparsed) != 1 {
		t.Errorf("only noise: %+v", only)
	}
	// Only the last lines of a long stream of noise are kept.
	var many strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&many, "noise %d\n", i)
	}
	res, _ = summarize(strings.NewReader(many.String()))
	if len(res.Unparsed) != maxUnparsed || res.Unparsed[len(res.Unparsed)-1] != "noise 99" {
		t.Errorf("%d lines, last %q", len(res.Unparsed), res.Unparsed[len(res.Unparsed)-1])
	}
}

// testdata/go-test-json.txt is what `go test -json` printed (Go 1.26.0) for
// five small packages: one that passes (with a subtest and a skip), one with a
// failing test and a failing subtest, one that does not build, one that
// panics and one that runs into the timeout.
func TestSummarizeRealGoTestOutput(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "go-test-json.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	res, err := summarize(f)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(res.Failures))
	for _, fl := range res.Failures {
		n := fl.Test
		if n == "" {
			n = "(package)"
		}
		names = append(names, strings.TrimPrefix(fl.Package, "example.com/gt/")+":"+n)
	}
	want := "fail:TestFails fail:TestParent/bad panic:TestBoom slow:TestSlow build:(package)"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("failures\n got %s\nwant %s", got, want)
	}
	if res.Passed != 5 || res.Skipped != 1 || res.Failed != 5 || res.Packages != 5 {
		t.Errorf("counts: %+v", res)
	}
	for _, fl := range res.Failures {
		switch fl.Test {
		case "TestBoom":
			if !strings.Contains(fl.Output, "assignment to entry in nil map") {
				t.Errorf("the panic message is missing:\n%s", fl.Output)
			}
		case "TestSlow":
			if !strings.Contains(fl.Output, "test timed out after 3s") {
				t.Errorf("the timeout message is missing:\n%s", fl.Output)
			}
		case "":
			if !strings.Contains(fl.Output, "cannot use") {
				t.Errorf("the compiler's message is missing:\n%s", fl.Output)
			}
		}
	}
}

func TestRender(t *testing.T) {
	passed := &results{Passed: 412, Skipped: 3, Packages: 5, HasEvents: true}
	failed := &results{Passed: 410, Failed: 2, Skipped: 1, Packages: 5, HasEvents: true, Failures: []failure{
		{Package: "p/browser", Test: "TestNavigate<x>", Output: "a `tick` and ```fenced```\nboom"},
		{Package: "p/api", Note: "the package failed without a failing test: build error, panic, timeout or exit", Output: "undefined: y"},
	}}
	cases := []struct {
		name   string
		in     reportInput
		want   []string
		reject []string
	}{
		{
			name:   "passed",
			in:     reportInput{Channel: "Beta", From: from, To: mid, Status: "success", Platform: "linux/amd64", RunURL: "https://example.test/run/1", Results: passed},
			want:   []string{"### Chromium Beta 159.0.8200.10", "Pinned now: `158.0.8127.36`", "release-notes/159", "**Result: passed.** 412 tests passed on linux/amd64, 3 skipped in 5 packages.", "[Workflow run](https://example.test/run/1)"},
			reject: []string{"What failed", "Pins Chrome for Testing"},
		},
		{
			name: "failed, with a fence longer than the backticks in the output and escaped names",
			in:   reportInput{Channel: "Beta", From: from, To: mid, Status: "failure", Platform: "linux/amd64", Results: failed},
			want: []string{"**Result: failed.** 2 failures on linux/amd64, 410 tests passed, 1 skipped.", "#### What failed", "<code>TestNavigate&lt;x&gt;</code> in <code>p/browser</code>", "````text\na `tick` and ```fenced```\nboom\n````", "<code>p/api</code>", "the package failed without a failing test"},
		},
		{
			name: "one failure is singular",
			in:   reportInput{Channel: "Stable", From: from, To: mid, Status: "failure", Results: &results{Passed: 1, Failed: 1, HasEvents: true, Failures: []failure{{Package: "p", Test: "T", Output: "x"}}}},
			want: []string{"1 failure, 1 tests passed."},
		},
		{
			name: "the step failed but no test did",
			in:   reportInput{Channel: "Stable", From: from, To: mid, Status: "failure", Results: passed},
			want: []string{"**Result: failed.** The test step failed, but no test did"},
		},
		{
			name: "no results file",
			in:   reportInput{Channel: "Beta", From: from, To: mid, Status: "failure"},
			want: []string{"**Result: no test results.** The test step failed before it wrote any result"},
		},
		{
			name: "only noise in the results file",
			in:   reportInput{Channel: "Beta", From: from, To: mid, Status: "failure", Results: &results{Unparsed: []string{"go: downloading x", "FAIL setup"}}},
			want: []string{"no test results", "What it printed:", "```text\ngo: downloading x\nFAIL setup\n```"},
		},
		{
			name: "success without a results file",
			in:   reportInput{Channel: "Beta", From: from, To: mid, Status: "success"},
			want: []string{"The test step succeeded but wrote no result file."},
		},
		{
			name: "not run",
			in:   reportInput{Channel: "Beta", From: from, To: mid, Status: "skipped"},
			want: []string{"**Result: not tested.** The test step was skipped."},
		},
		{
			name: "the pull request text goes in front of the report",
			in:   reportInput{Channel: "Stable", From: from, To: mid, Status: "success", Results: passed, PullRequest: true},
			want: []string{"Pins Chrome for Testing `chrome-headless-shell` **159.0.8200.10** (previously `158.0.8127.36`) as the browser embedded in every Surfmonkey binary.", "*Build installers*", "### Chromium Stable 159.0.8200.10"},
		},
		{
			name:   "the pinned version itself",
			in:     reportInput{Channel: "Stable", From: from, To: from, Status: "success", Results: passed},
			want:   []string{"This is the version that is pinned now."},
			reject: []string{"Pinned now:", "+log"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := render(c.in)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in\n%s", w, got)
				}
			}
			for _, r := range c.reject {
				if strings.Contains(got, r) {
					t.Errorf("unexpected %q in\n%s", r, got)
				}
			}
			if !strings.HasSuffix(got, "\n") || strings.HasSuffix(got, "\n\n") {
				t.Errorf("must end with one newline: %q", got[max(0, len(got)-20):])
			}
		})
	}
	if _, err := render(reportInput{Channel: "Beta", To: "bad"}); err == nil {
		t.Error("a bad version must fail")
	}
}

func TestRenderStaysUnderTheSizeLimitOfAnIssue(t *testing.T) {
	var failures []failure
	for i := 0; i < 100; i++ {
		failures = append(failures, failure{Package: fmt.Sprintf("p/pkg%d", i), Test: fmt.Sprintf("TestNumber%d", i), Output: strings.Repeat("a line of output that is rather long\n", 200)})
		failures[i].Output = excerpt(strings.Split(failures[i].Output, "\n"))
	}
	got, err := render(reportInput{Channel: "Beta", From: from, To: mid, Status: "failure", Results: &results{Failed: 100, HasEvents: true, Failures: failures}})
	if err != nil {
		t.Fatal(err)
	}
	// GitHub rejects an issue or pull request body over 65,536 characters.
	if len(got) > 60_000 {
		t.Errorf("%d bytes", len(got))
	}
	if !strings.Contains(got, fmt.Sprintf("And %d more", 100-maxFailures)) || strings.Contains(got, "TestNumber25") {
		t.Error("only the first failures are listed, with a note for the rest")
	}
}

func TestReportCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	args := []string{"--channel", "Beta", "--from", from, "--to", mid, "--platform", "linux/amd64", "--status", "failure",
		"--results", filepath.Join("testdata", "go-test-json.txt"), "--run-url", "https://example.test/run/9"}
	if err := cmdReport(args, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"5 failures on linux/amd64, 5 tests passed, 1 skipped.", "TestParent/bad", "[Workflow run](https://example.test/run/9)"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("missing %q in\n%s", w, out.String())
		}
	}
	if strings.Contains(out.String(), "Pins Chrome for Testing") {
		t.Errorf("the pull request text is only for --pull-request:\n%s", out.String())
	}
	out.Reset()
	if err := cmdReport(append([]string{"--pull-request"}, args...), &out, &errOut); err != nil || !strings.HasPrefix(out.String(), "Pins Chrome for Testing `chrome-headless-shell` **"+mid+"**") {
		t.Errorf("--pull-request: %v\n%s", err, out.String())
	}
	// A results file that was never written is a result of its own.
	out.Reset()
	missing := []string{"--channel", "Beta", "--from", from, "--to", mid, "--status", "failure", "--results", filepath.Join(t.TempDir(), "none.json")}
	if err := cmdReport(missing, &out, &errOut); err != nil || !strings.Contains(out.String(), "no test results") {
		t.Errorf("missing file: %v\n%s", err, out.String())
	}
	if err := cmdReport([]string{"--from", from}, &out, &errOut); err == nil {
		t.Error("--to is required")
	}
}

func TestRunDispatch(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 2 {
		t.Errorf("no command: %d", code)
	}
	if code := run([]string{"nonsense"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), `unknown command "nonsense"`) {
		t.Errorf("unknown command: %d %s", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"report", "-h"}, &out, &errOut); code != 0 {
		t.Errorf("-h: %d", code)
	}
	if code := run([]string{"report", "--to", "bad"}, &out, &errOut); code != 1 {
		t.Errorf("a bad version: %d", code)
	}
}

// ---------------------------------------------------------------------------
// tracking issue

type fakeIssues struct {
	open             int
	calls            []string
	fail             string // the name of the call that fails
	labelDescription string // what the label was made with
}

func (f *fakeIssues) step(name string) error {
	if f.fail == name {
		return fmt.Errorf("%s failed", name)
	}
	return nil
}

func (f *fakeIssues) EnsureLabel(name, desc string) error {
	f.calls = append(f.calls, "label "+name)
	f.labelDescription = desc
	return f.step("label")
}

func (f *fakeIssues) FindOpen(label string) (int, error) {
	f.calls = append(f.calls, "find "+label)
	return f.open, f.step("find")
}

func (f *fakeIssues) Create(title, body, label string) (int, error) {
	f.calls = append(f.calls, "create "+label+" | "+title+" | "+body)
	return 42, f.step("create")
}

func (f *fakeIssues) Edit(n int, title, body string) error {
	f.calls = append(f.calls, fmt.Sprintf("edit %d | %s | %s", n, title, body))
	return f.step("edit")
}

func (f *fakeIssues) Close(n int, comment string) error {
	f.calls = append(f.calls, fmt.Sprintf("close %d | %s", n, comment))
	return f.step("close")
}

func TestSyncIssue(t *testing.T) {
	cases := []struct {
		name   string
		open   int
		status string
		calls  []string
		log    string
	}{
		{
			name: "a failing build opens an issue when none is open", open: 0, status: "failure",
			calls: []string{"find chromium-beta", "label chromium-beta", "create chromium-beta | Chromium Beta 159.0.8200.10 does not pass the embedded browser tests | report.md"},
			log:   "opened issue #42",
		},
		{
			name: "a failing build rewrites the open issue instead of opening another", open: 7, status: "failure",
			calls: []string{"find chromium-beta", "edit 7 | Chromium Beta 159.0.8200.10 does not pass the embedded browser tests | report.md"},
			log:   "updated issue #7",
		},
		{
			name: "a passing build closes the open issue", open: 7, status: "success",
			calls: []string{"find chromium-beta", "close 7 | Chromium Beta 159.0.8200.10 passes the tests. https://example.test/run/3"},
			log:   "closed issue #7",
		},
		{
			name: "a passing build with no open issue does nothing", open: 0, status: "success",
			calls: []string{"find chromium-beta"},
			log:   "no issue is open",
		},
		{
			name: "a cancelled run says nothing about the build", open: 7, status: "cancelled",
			calls: nil,
			log:   "left as it is",
		},
		{
			name: "a run that was skipped neither", open: 0, status: "",
			calls: nil,
			log:   "left as it is",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := &fakeIssues{open: c.open}
			var log bytes.Buffer
			if err := syncIssueNamed(api, chromiumIssue("Beta", mid), c.status, "report.md", "https://example.test/run/3", &log); err != nil {
				t.Fatal(err)
			}
			if strings.Join(api.calls, "\n") != strings.Join(c.calls, "\n") {
				t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(api.calls, "\n"), strings.Join(c.calls, "\n"))
			}
			if !strings.Contains(log.String(), c.log) {
				t.Errorf("log %q does not say %q", log.String(), c.log)
			}
		})
	}

	// One label per channel, so that a Canary problem never closes a Beta issue.
	api := &fakeIssues{}
	if err := syncIssueNamed(api, chromiumIssue("Canary", mid), "failure", "r.md", "", io.Discard); err != nil || !strings.Contains(strings.Join(api.calls, "\n"), "chromium-canary") {
		t.Errorf("canary: %v %v", err, api.calls)
	}

	// An error from GitHub stops the run and is returned, whichever call it is.
	for _, step := range []string{"find", "label", "create"} {
		if err := syncIssueNamed(&fakeIssues{fail: step}, chromiumIssue("Beta", mid), "failure", "r.md", "", io.Discard); err == nil || !strings.Contains(err.Error(), step) {
			t.Errorf("a failing %s: %v", step, err)
		}
	}
	for _, step := range []string{"edit", "close"} {
		status := map[string]string{"edit": "failure", "close": "success"}[step]
		if err := syncIssueNamed(&fakeIssues{open: 3, fail: step}, chromiumIssue("Beta", mid), status, "r.md", "", io.Discard); err == nil || !strings.Contains(err.Error(), step) {
			t.Errorf("a failing %s: %v", step, err)
		}
	}
}

// Another nightly run keeps an issue of its own, with its own label and words, and the issue of a channel is not touched.
func TestSyncIssueWithTheWordsOfAnotherRun(t *testing.T) {
	var out, errOut bytes.Buffer
	api := &fakeIssues{}
	args := []string{"--version", mid, "--status", "failure", "--body-file", "r.md", "--label", "chrome-flavour", "--subject", "The full Chrome build " + mid, "--label-description", "The full Chrome build does not pass the tests"}
	if err := runIssue(args, api, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"find chrome-flavour",
		"label chrome-flavour",
		"create chrome-flavour | The full Chrome build " + mid + " does not pass the embedded browser tests | r.md",
	}
	if strings.Join(api.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(api.calls, "\n"), strings.Join(want, "\n"))
	}
	if got := api.labelDescription; got != "The full Chrome build does not pass the tests" {
		t.Errorf("the label was made with the description %q", got)
	}

	// It closes its own issue when the build passes again.
	api = &fakeIssues{open: 9}
	if err := runIssue([]string{"--version", mid, "--status", "success", "--label", "chrome-flavour", "--subject", "The full Chrome build " + mid, "--run-url", "https://example.test/run/4"}, api, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(api.calls, "\n"); got != "find chrome-flavour\nclose 9 | The full Chrome build "+mid+" passes the tests. https://example.test/run/4" {
		t.Errorf("calls:\n%s", got)
	}

	// What the title says is wrong can be put in other words.
	api = &fakeIssues{}
	if err := runIssue([]string{"--version", mid, "--status", "failure", "--body-file", "r.md", "--label", "old-system-debian-11", "--subject", "Chromium " + mid + " on Debian 11", "--problem", "does not install or start"}, api, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(api.calls, "\n"); !strings.HasSuffix(got, "create old-system-debian-11 | Chromium "+mid+" on Debian 11 does not install or start | r.md") {
		t.Errorf("calls:\n%s", got)
	}

	// A label alone gets a plain description, and the version still names what was tried.
	api = &fakeIssues{}
	if err := runIssue([]string{"--version", mid, "--status", "failure", "--body-file", "r.md", "--label", "old-glibc"}, api, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if api.labelDescription != "A build that does not pass the embedded browser tests" || !strings.Contains(strings.Join(api.calls, "\n"), "Chromium Beta "+mid+" does not pass") {
		t.Errorf("%q %v", api.labelDescription, api.calls)
	}
}

func TestIssueCommandChecksItsFlags(t *testing.T) {
	var out, errOut bytes.Buffer
	api := &fakeIssues{}
	if err := runIssue([]string{"--version", "nonsense", "--status", "failure", "--body-file", "r.md"}, api, &out, &errOut); err == nil || !strings.Contains(err.Error(), "--version") {
		t.Errorf("a bad version: %v", err)
	}
	if err := runIssue([]string{"--version", mid, "--status", "failure"}, api, &out, &errOut); err == nil || !strings.Contains(err.Error(), "--body-file") {
		t.Errorf("a failed build needs the report: %v", err)
	}
	if len(api.calls) != 0 {
		t.Errorf("GitHub was called: %v", api.calls)
	}
	// A passing build needs no report.
	if err := runIssue([]string{"--version", mid, "--status", "success"}, api, &out, &errOut); err != nil {
		t.Errorf("a passing build: %v", err)
	}
}

// ghCLI is a thin layer over the gh command; with a stand-in gh on the path
// the test sees exactly what it is asked to run.
func TestGHCLIRunsTheRightCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in gh is a shell script")
	}
	dir := t.TempDir()
	record := filepath.Join(dir, "calls.txt")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$RECORD"
case "$1 $2" in
  "issue list") printf '%s\n' "$LIST_OUTPUT" ;;
  "issue create") echo "https://github.com/example/repo/issues/42" ;;
  "label create") [ -z "$LABEL_FAILS" ] || { echo "label trouble" >&2; exit 1; } ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("RECORD", record)
	g := ghCLI{}

	t.Setenv("LIST_OUTPUT", "")
	if n, err := g.FindOpen("chromium-beta"); err != nil || n != 0 {
		t.Errorf("no open issue: %d %v", n, err)
	}
	t.Setenv("LIST_OUTPUT", "17")
	if n, err := g.FindOpen("chromium-beta"); err != nil || n != 17 {
		t.Errorf("an open issue: %d %v", n, err)
	}
	t.Setenv("LIST_OUTPUT", "not a number")
	if _, err := g.FindOpen("chromium-beta"); err == nil {
		t.Error("garbage from gh must be an error")
	}
	if err := g.EnsureLabel("chromium-beta", "a description"); err != nil {
		t.Error(err)
	}
	if n, err := g.Create("a title", "body.md", "chromium-beta"); err != nil || n != 42 {
		t.Errorf("create: %d %v", n, err)
	}
	if err := g.Edit(17, "new title", "body.md"); err != nil {
		t.Error(err)
	}
	if err := g.Close(17, "all good"); err != nil {
		t.Error(err)
	}
	t.Setenv("LABEL_FAILS", "1")
	if err := g.EnsureLabel("x", "y"); err == nil || !strings.Contains(err.Error(), "label trouble") {
		t.Errorf("gh's own message must reach the log: %v", err)
	}

	data, _ := os.ReadFile(record)
	want := []string{
		"issue list --label chromium-beta --state open --limit 1 --json number --jq .[0].number // empty",
		"label create chromium-beta --force --color FBCA04 --description a description",
		"issue create --title a title --body-file body.md --label chromium-beta",
		"issue edit 17 --title new title --body-file body.md",
		"issue close 17 --comment all good",
	}
	got := string(data)
	for _, w := range want {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("gh was never run as %q; it ran:\n%s", w, got)
		}
	}
}
