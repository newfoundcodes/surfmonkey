package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `# Changelog

All notable changes are documented here.

## [Unreleased]

### Added

- A thing that is not released yet.

## [1.1.0] - 2026-03-02

Embedded browser: chrome-headless-shell 158.0.8127.36

### Added

- The second release.

## [1.0.0] - 2026-02-01

Embedded browser: chrome-headless-shell 157.0.1.2

### Added

- The first release.

[Unreleased]: https://github.com/o/r/compare/v1.1.0...HEAD
[1.1.0]: https://github.com/o/r/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/o/r/releases/tag/v1.0.0
`

const lockBrowser = "chrome-headless-shell 158.0.8127.36"

func mustParse(t *testing.T, text string) *changelog {
	t.Helper()
	c, err := parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestParseRenderRoundTrip(t *testing.T) {
	if got := mustParse(t, sample).render(); got != sample {
		t.Fatalf("render(parse(x)) differs:\n%s", got)
	}
	// The changelog of this repository has to survive the same way, so that a release changes nothing else.
	real, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	if got := mustParse(t, string(real)).render(); got != string(real) {
		t.Fatal("CHANGELOG.md is not rendered back the way it is written; keep one blank line between its parts")
	}
}

func TestParseFindsTheParts(t *testing.T) {
	c := mustParse(t, sample)
	if len(c.Sections) != 3 || c.Sections[0].Version != unreleased || c.Sections[1].Date != "2026-03-02" {
		t.Fatalf("sections: %+v", c.Sections)
	}
	if len(c.Links) != 3 || c.Links[2].Label != "1.0.0" {
		t.Fatalf("links: %+v", c.Links)
	}
	if c.repoURL() != "https://github.com/o/r" {
		t.Fatalf("repo: %q", c.repoURL())
	}
	if b, ok := c.Sections[1].browser(); !ok || b != lockBrowser {
		t.Fatalf("browser: %q %v", b, ok)
	}
	if got := c.Sections[1].withoutBrowserLine(); strings.Contains(got, "Embedded browser") || !strings.HasPrefix(got, "### Added") {
		t.Fatalf("body: %q", got)
	}
	if _, err := parse("just text\n"); err == nil {
		t.Fatal("a file without a section was accepted")
	}
	// A line that only looks like a reference inside a section is not the link block.
	c = mustParse(t, "## [Unreleased]\n\nSee\n[x]: https://example.com\n")
	if len(c.Links) != 0 || !strings.Contains(c.Sections[0].Body, "[x]:") {
		t.Fatalf("a reference without a blank line before it was taken for a link: %+v", c)
	}
}

func TestSemverPrecedence(t *testing.T) {
	// The order of the Semantic Versioning 2.0.0 specification, item 11.
	order := []string{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0", "2.0.0"}
	for i := range order {
		for j := range order {
			a, err := parseSemver(order[i])
			if err != nil {
				t.Fatal(err)
			}
			b, err := parseSemver(order[j])
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := compare(a, b); got != want {
				t.Errorf("compare(%s, %s) = %d, want %d", order[i], order[j], got, want)
			}
		}
	}
	for _, bad := range []string{"", "v1.2.3", "1.2", "01.2.3", "1.2.3+build", "1.2.3-", "1.2.3-01"} {
		if _, err := parseSemver(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestPrepare(t *testing.T) {
	c := mustParse(t, sample)
	if err := c.prepare("1.2.0", "2026-04-01", lockBrowser, ""); err != nil {
		t.Fatal(err)
	}
	got := c.render()
	for _, want := range []string{
		"## [Unreleased]\n\n## [1.2.0] - 2026-04-01\n\nEmbedded browser: " + lockBrowser + "\n\n### Added\n\n- A thing that is not released yet.\n\n## [1.1.0] - 2026-03-02",
		"[Unreleased]: https://github.com/o/r/compare/v1.2.0...HEAD\n[1.2.0]: https://github.com/o/r/compare/v1.1.0...v1.2.0\n[1.1.0]: https://github.com/o/r/compare/v1.0.0...v1.1.0\n[1.0.0]: https://github.com/o/r/releases/tag/v1.0.0\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if !strings.HasPrefix(got, "# Changelog\n\nAll notable changes are documented here.\n\n## [Unreleased]") {
		t.Fatalf("the preamble changed:\n%s", got)
	}
	if problems := mustParse(t, got).check(checkOptions{Version: "1.2.0", Browser: lockBrowser}); len(problems) != 0 {
		t.Fatalf("the prepared changelog does not pass the check: %v", problems)
	}
	// Preparing again finds nothing to release.
	if err := mustParse(t, got).prepare("1.3.0", "2026-04-02", lockBrowser, ""); err == nil || !strings.Contains(err.Error(), "nothing to release") {
		t.Fatalf("an empty [Unreleased] was released: %v", err)
	}
}

func TestPrepareTheFirstRelease(t *testing.T) {
	c := mustParse(t, "# Changelog\n\n## [Unreleased]\n\n- Everything.\n\n[Unreleased]: https://github.com/o/r/compare/main...HEAD\n")
	if err := c.prepare("0.1.0", "2026-12-01", lockBrowser, ""); err != nil {
		t.Fatal(err)
	}
	if got := c.render(); !strings.HasSuffix(got, "[Unreleased]: https://github.com/o/r/compare/v0.1.0...HEAD\n[0.1.0]: https://github.com/o/r/releases/tag/v0.1.0\n") {
		t.Fatalf("links:\n%s", got)
	}
	if p := mustParse(t, c.render()).check(checkOptions{Version: "0.1.0", Browser: lockBrowser}); len(p) != 0 {
		t.Fatalf("problems: %v", p)
	}
}

func TestPrepareRefuses(t *testing.T) {
	cases := []struct {
		name, version, date, browser, want string
	}{
		{"older", "1.0.5", "2026-04-01", lockBrowser, "not newer"},
		{"same as the newest", "1.1.0", "2026-04-01", lockBrowser, "already in the changelog"},
		{"not a version", "1.2", "2026-04-01", lockBrowser, "not a Semantic Version"},
		{"bad date", "1.2.0", "2026-02-30", lockBrowser, "not a date"},
		{"bad browser", "1.2.0", "2026-04-01", "chrome", "not a browser"},
		{"pre-release below its release", "1.1.0-rc.1", "2026-04-01", lockBrowser, "not newer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := mustParse(t, sample).prepare(tc.version, tc.date, tc.browser, "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	if p := mustParse(t, sample).check(checkOptions{Version: "1.1.0"}); len(p) != 0 {
		t.Fatalf("a good changelog has problems: %v", p)
	}
	cases := []struct {
		name  string
		edit  func(string) string
		opts  checkOptions
		wants string
	}{
		{"no browser line on the newest", func(s string) string {
			return strings.Replace(s, "Embedded browser: chrome-headless-shell 158.0.8127.36\n\n", "", 1)
		}, checkOptions{}, "needs the line"},
		{"another browser than the lock", func(s string) string { return s }, checkOptions{Browser: "chrome-headless-shell 159.0.0.1"}, "pins"},
		{"malformed browser line", func(s string) string {
			return strings.Replace(s, "Embedded browser: chrome-headless-shell 157.0.1.2", "Embedded browser: chrome", 1)
		}, checkOptions{}, "not of the form"},
		{"older release first", func(s string) string {
			return strings.Replace(s, "## [1.1.0] - 2026-03-02", "## [0.9.0] - 2026-03-02", 1)
		}, checkOptions{}, "not older"},
		{"dates run backwards", func(s string) string { return strings.Replace(s, "2026-02-01", "2026-04-01", 1) }, checkOptions{}, "after [1.1.0]"},
		{"impossible date", func(s string) string { return strings.Replace(s, "2026-02-01", "2026-02-31", 1) }, checkOptions{}, "not a day of the calendar"},
		{"no date", func(s string) string { return strings.Replace(s, "## [1.0.0] - 2026-02-01", "## [1.0.0]", 1) }, checkOptions{}, "has no date"},
		{"empty notes", func(s string) string {
			return strings.Replace(s, "### Added\n\n- The first release.\n", "", 1)
		}, checkOptions{}, "has no notes"},
		{"wrong unreleased link", func(s string) string { return strings.Replace(s, "compare/v1.1.0...HEAD", "compare/v1.0.0...HEAD", 1) }, checkOptions{}, "should compare the newest release"},
		{"missing link", func(s string) string {
			return strings.Replace(s, "[1.1.0]: https://github.com/o/r/compare/v1.0.0...v1.1.0\n", "", 1)
		}, checkOptions{}, "[1.1.0] is missing"},
		{"link of a section that is not there", func(s string) string { return s + "[0.5.0]: https://github.com/o/r/releases/tag/v0.5.0\n" }, checkOptions{}, "no section has that heading"},
		{"tagging a version that is not the newest", func(s string) string { return s }, checkOptions{Version: "1.0.0"}, "not the newest"},
		{"tagging a version that is not there", func(s string) string { return s }, checkOptions{Version: "1.3.0"}, "no section [1.3.0]"},
		{"unreleased not first", func(s string) string {
			return strings.Replace(strings.Replace(s, "## [Unreleased]", "## [Soon]", 1), "[Unreleased]:", "[Soon]:", 1)
		}, checkOptions{}, "has to be [Unreleased]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := mustParse(t, tc.edit(sample)).check(tc.opts)
			if !strings.Contains(strings.Join(p, "\n"), tc.wants) {
				t.Fatalf("problems %q do not contain %q", p, tc.wants)
			}
		})
	}
}

func TestTheChangelogOfThisRepositoryIsInOrder(t *testing.T) {
	data, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	browser, err := readLock("../../internal/bundled/browsers.lock.json")
	if err != nil {
		t.Fatal(err)
	}
	if p := mustParse(t, string(data)).check(checkOptions{Browser: browser}); len(p) != 0 {
		t.Fatalf("CHANGELOG.md: %v", p)
	}
}

func TestNotesKeepTheWordsOfTheOldReleaseScript(t *testing.T) {
	// testdata/legacy-tail.md is what the shell block of release.yml wrote before this tool took it over, for
	// version 1.2.3 of NewFoundCodes/Surfmonkey with the table below.
	legacy, err := os.ReadFile("testdata/legacy-tail.md")
	if err != nil {
		t.Fatal(err)
	}
	text := "# Changelog\n\n## [Unreleased]\n\n## [1.2.3] - 2026-04-01\n\nEmbedded browser: " + lockBrowser + "\n\n### Fixed\n\n- A fix.\n\n[Unreleased]: https://github.com/o/r/compare/v1.2.3...HEAD\n[1.2.3]: https://github.com/o/r/releases/tag/v1.2.3\n"
	got, err := mustParse(t, text).notes(notesOptions{
		Version: "1.2.3",
		Browser: lockBrowser,
		Hashes:  "| Platform | Archive SHA-256 |\n| --- | --- |\n| linux-amd64 | `0123456789abcdef` |\n",
		Repo:    "NewFoundCodes/Surfmonkey",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "### Fixed\n\n- A fix.\n\n" + strings.TrimPrefix(string(legacy), "\n")
	if got != want {
		t.Fatalf("the notes differ from the old script's:\n--- got\n%s\n--- want\n%s", got, want)
	}
}

func TestNotesWithCommits(t *testing.T) {
	c := mustParse(t, sample)
	got, err := c.notes(notesOptions{Version: "1.1.0", Browser: lockBrowser, Hashes: "table", Commits: "#### Fixes\n\n- Something (`abc1234`)\n", Repo: "o/r"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "Embedded browser: ") {
		t.Fatalf("the browser line stayed in the notes body:\n%s", got)
	}
	if !strings.HasSuffix(got, "### Commits\n\n#### Fixes\n\n- Something (`abc1234`)\n\n**Full changelog**: https://github.com/o/r/compare/v1.0.0...v1.1.0\n") {
		t.Fatalf("the commits are not at the end:\n%s", got)
	}
	// The first release has no earlier tag to compare with.
	got, err = c.notes(notesOptions{Version: "1.0.0", Browser: "chrome-headless-shell 157.0.1.2", Hashes: "t", Commits: "- x\n", Repo: "o/r"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "Full changelog") {
		t.Fatalf("a first release links a comparison:\n%s", got)
	}
}

func TestNotesRefuse(t *testing.T) {
	c := mustParse(t, sample)
	for name, o := range map[string]notesOptions{
		"unknown version":       {Version: "9.9.9", Browser: lockBrowser, Repo: "o/r"},
		"unreleased":            {Version: "Unreleased", Browser: lockBrowser, Repo: "o/r"},
		"browser of the lock":   {Version: "1.1.0", Browser: "chrome-headless-shell 1.2.3.4", Repo: "o/r"},
		"older section browser": {Version: "1.0.0", Browser: lockBrowser, Repo: "o/r"},
		"no repository":         {Version: "1.1.0", Browser: lockBrowser},
	} {
		if _, err := c.notes(o); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	noLine := mustParse(t, strings.Replace(sample, "Embedded browser: chrome-headless-shell 158.0.8127.36\n\n", "", 1))
	if _, err := noLine.notes(notesOptions{Version: "1.1.0", Browser: lockBrowser, Repo: "o/r"}); err == nil || !strings.Contains(err.Error(), "needs the line 'Embedded browser: "+lockBrowser+"'") {
		t.Fatalf("a section without the browser line: %v", err)
	}
}

func TestCommandLine(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "CHANGELOG.md")
	lock := filepath.Join(dir, "lock.json")
	hashes := filepath.Join(dir, "hashes.md")
	for p, content := range map[string]string{
		file:   strings.Replace(sample, "## [Unreleased]\n\n### Added\n\n- A thing that is not released yet.\n", "## [Unreleased]\n\n### Added\n\n- A thing that is not released yet.\n", 1),
		lock:   `{"name":"chrome-headless-shell","version":"158.0.8127.36"}`,
		hashes: "| a | b |\n",
	} {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out, errb bytes.Buffer
	do := func(args ...string) error {
		out.Reset()
		errb.Reset()
		return run(args, &out, &errb)
	}

	if err := do("check", "-changelog", file, "-lock", lock); err != nil || !strings.Contains(out.String(), "is in order") {
		t.Fatalf("check: %v %s %s", err, out.String(), errb.String())
	}
	if err := do("check", "-changelog", file, "-lock", lock, "-version", "v1.2.0"); err == nil || !strings.Contains(errb.String(), "no section [1.2.0]") {
		t.Fatalf("check of an unprepared version: %v %s", err, errb.String())
	}
	if err := do("prepare", "-changelog", file, "-lock", lock, "-version", "1.2.0", "-date", "2026-04-01", "-dry-run"); err != nil || !strings.Contains(out.String(), "## [1.2.0] - 2026-04-01") {
		t.Fatalf("dry run: %v %s", err, out.String())
	}
	if data, _ := os.ReadFile(file); strings.Contains(string(data), "1.2.0") {
		t.Fatal("a dry run wrote the file")
	}
	if err := do("prepare", "-changelog", file, "-lock", lock, "-version", "v1.2.0", "-date", "2026-04-01"); err != nil {
		t.Fatalf("prepare: %v %s", err, errb.String())
	}
	if err := do("check", "-changelog", file, "-lock", lock, "-version", "1.2.0"); err != nil {
		t.Fatalf("check after prepare: %v %s", err, errb.String())
	}
	if err := do("notes", "-changelog", file, "-lock", lock, "-version", "1.2.0", "-hashes", hashes, "-repo", "o/r", "-out", filepath.Join(dir, "notes.md")); err != nil {
		t.Fatalf("notes: %v %s", err, errb.String())
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "notes.md")); !strings.Contains(string(data), "A thing that is not released yet.") || !strings.Contains(string(data), "| a | b |") {
		t.Fatalf("notes.md: %s", data)
	}
	if err := do("versions", "-changelog", file); err != nil || out.String() != "1.2.0\n1.1.0\n1.0.0\n" {
		t.Fatalf("versions: %v %q", err, out.String())
	}
	if err := do("versions", "-changelog", file, "-n", "1"); err != nil || out.String() != "1.2.0\n" {
		t.Fatalf("versions -n: %v %q", err, out.String())
	}
	if err := do("nope"); err == nil {
		t.Fatal("an unknown command was accepted")
	}
	if err := do("prepare", "-changelog", file, "-lock", lock); err == nil || !strings.Contains(err.Error(), "-version is required") {
		t.Fatalf("prepare without a version: %v", err)
	}
}

func TestAnnotationsOnGitHub(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	var b bytes.Buffer
	annotate(&b, "CHANGELOG.md", "one\ntwo")
	if b.String() != "::error file=CHANGELOG.md::one two\n" {
		t.Fatalf("%q", b.String())
	}
	t.Setenv("GITHUB_ACTIONS", "")
	b.Reset()
	annotate(&b, "CHANGELOG.md", "one")
	if b.String() != "CHANGELOG.md: one\n" {
		t.Fatalf("%q", b.String())
	}
}

func TestSyncReplacesOnlyWhatTheChangelogWrote(t *testing.T) {
	c := mustParse(t, sample)
	published, err := c.notes(notesOptions{Version: "1.1.0", Browser: lockBrowser, Hashes: "table", Commits: "- a commit\n", Repo: "o/r"})
	if err != nil {
		t.Fatal(err)
	}
	// Nothing changed: the same text comes back.
	same, err := c.resync("1.1.0", published)
	if err != nil || same != published {
		t.Fatalf("a body that is up to date changed: %v\n%s", err, same)
	}
	// The changelog is corrected after the release.
	fixed := mustParse(t, strings.Replace(sample, "- The second release.", "- The second release, corrected.", 1))
	got, err := fixed.resync("1.1.0", strings.ReplaceAll(published, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "- The second release, corrected.") || strings.Contains(got, "- The second release.\n") {
		t.Fatalf("the corrected words are not there:\n%s", got)
	}
	if want := published[strings.Index(published, "### Embedded browser"):]; !strings.HasSuffix(got, want) {
		t.Fatalf("what the build wrote did not stay:\n%s", got)
	}
	if _, err := c.resync("1.1.0", "Written by hand.\n"); err == nil {
		t.Fatal("notes that this tool did not write were rewritten")
	}
	if _, err := c.resync("3.0.0", published); err == nil {
		t.Fatal("a version that is not in the changelog was synced")
	}
	// Through the command line.
	dir := t.TempDir()
	file, body := filepath.Join(dir, "CHANGELOG.md"), filepath.Join(dir, "body.md")
	os.WriteFile(file, []byte(fixed.render()), 0o644)
	os.WriteFile(body, []byte(published), 0o644)
	var out, errb bytes.Buffer
	if err := run([]string{"sync", "-changelog", file, "-version", "v1.1.0", "-body", body}, &out, &errb); err != nil || out.String() != strings.Replace(published, "- The second release.", "- The second release, corrected.", 1) {
		t.Fatalf("sync: %v\n%s", err, out.String())
	}
	if err := run([]string{"sync", "-changelog", file}, &out, &errb); err == nil {
		t.Fatal("sync without a version or a body")
	}
}

func TestNotesLeaveOutACommitListThatDoesNotFit(t *testing.T) {
	c := mustParse(t, sample)
	long := strings.Repeat("- a commit with a line of some length (`abc1234`)\n", 4000)
	got, err := c.notes(notesOptions{Version: "1.1.0", Browser: lockBrowser, Hashes: "t", Commits: long, Repo: "o/r"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > maxNotes || strings.Contains(got, "a commit with") || !strings.Contains(got, "more commits than a release page can show. They are listed at https://github.com/o/r/compare/v1.0.0...v1.1.0") {
		t.Fatalf("a body of %d characters:\n%.600s", len(got), got)
	}
	// The first release has no earlier tag, so the link lists the commits up to its own.
	got, err = c.notes(notesOptions{Version: "1.0.0", Browser: "chrome-headless-shell 157.0.1.2", Hashes: "t", Commits: long, Repo: "o/r"})
	if err != nil || !strings.Contains(got, "listed at https://github.com/o/r/commits/v1.0.0") {
		t.Fatalf("%v\n%.600s", err, got)
	}
}
