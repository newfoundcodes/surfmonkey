package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// cliff finds git-cliff: the GIT_CLIFF variable names it, otherwise it is looked for on the PATH. The tests that
// need it are skipped without it; CI installs the version that the release workflow pins, so they run there.
func cliff(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("GIT_CLIFF"); p != "" {
		return p
	}
	p, err := exec.LookPath("git-cliff")
	if err != nil {
		t.Skip("git-cliff is not installed (pip install git-cliff)")
	}
	return p
}

// repoWith makes a repository with a copy of cliff.toml and runs the steps in it: "commit: subject" makes an
// empty commit, "tag: v1.2.3" tags HEAD.
func repoWith(t *testing.T, steps ...string) string {
	t.Helper()
	dir := t.TempDir()
	config, err := os.ReadFile("../../cliff.toml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cliff.toml"), config, 0o644); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	for _, s := range steps {
		kind, arg, _ := strings.Cut(s, ": ")
		switch kind {
		case "commit":
			git("-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", arg)
		case "tag":
			git("tag", arg)
		default:
			t.Fatalf("unknown step %q", s)
		}
	}
	return dir
}

func cliffIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(cliff(t), args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git-cliff %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// TestTheRulesOfTheVersionBump holds cliff.toml to the table in "Release process and CI".
func TestTheRulesOfTheVersionBump(t *testing.T) {
	cases := []struct {
		name   string
		last   string
		commit []string
		want   string
	}{
		{"no tag yet starts at 0.1.0", "", []string{"feat: a"}, "v0.1.0"},
		{"0.x: a fix is a patch", "v0.3.0", []string{"fix: a"}, "v0.3.1"},
		{"0.x: documentation alone is a patch", "v0.3.0", []string{"docs: a"}, "v0.3.1"},
		{"0.x: a feature is a minor", "v0.3.0", []string{"fix: a", "feat(api): b"}, "v0.4.0"},
		{"0.x: a breaking change is a minor, not a major", "v0.3.0", []string{"fix: a", "feat(api)!: b"}, "v0.4.0"},
		{"nothing but the commit that prepares a release: nothing new to release", "v0.3.0", []string{"chore(release): v0.4.0"}, "v0.3.0"},
		{"1.x: a fix is a patch", "v1.2.3", []string{"fix: a"}, "v1.2.4"},
		{"1.x: a feature is a minor", "v1.2.3", []string{"fix: a", "feat: b"}, "v1.3.0"},
		{"1.x: a breaking change is a major", "v1.2.3", []string{"feat: a", "refactor(core)!: b"}, "v2.0.0"},
		{"a release candidate counts up", "v1.3.0-rc.1", []string{"fix: a"}, "v1.3.0-rc.2"},
		{"tags that are not versions are ignored", "v1.2.3", []string{"fix: a"}, "v1.2.4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var steps []string
			steps = append(steps, "commit: feat: before the last tag")
			if tc.last != "" {
				steps = append(steps, "tag: "+tc.last)
			}
			if strings.HasPrefix(tc.name, "tags that are not versions") {
				steps = append(steps, "tag: nightly-1")
			}
			for _, c := range tc.commit {
				steps = append(steps, "commit: "+c)
			}
			dir := repoWith(t, steps...)
			if got := cliffIn(t, dir, "--bumped-version"); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

// TestTheListOfCommitsOfARelease checks what ends the GitHub release body: the commits since the previous tag
// in groups, breaking changes first, without the commit that prepares the release.
func TestTheListOfCommitsOfARelease(t *testing.T) {
	dir := repoWith(t,
		"commit: feat: an old feature",
		"tag: v0.1.0",
		"commit: docs: describe the thing",
		"commit: fix(api): stop a panic",
		"commit: feat(browser)!: change a default",
		"commit: feat: add a thing",
		"commit: ci: pin a tool",
		"commit: chore(release): v0.2.0",
		"tag: v0.2.0",
	)
	got := cliffIn(t, dir, "--latest", "--strip", "all")
	var headings []string
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "#### ") {
			headings = append(headings, strings.TrimPrefix(l, "#### "))
		}
	}
	if want := "Breaking changes,Features,Fixes,Documentation,Build and CI"; strings.Join(headings, ",") != want {
		t.Fatalf("groups %v, want %s\n%s", headings, want, got)
	}
	for _, want := range []string{"- **browser:** Change a default (`", "- **api:** Stop a panic (`", "- Add a thing (`"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "an old feature") || strings.Contains(got, "chore(release)") || strings.Contains(got, "v0.2.0") {
		t.Errorf("commits of other releases or the release commit are listed:\n%s", got)
	}
	// What git-cliff writes goes into the notes as the list of commits.
	text := "## [Unreleased]\n\n## [0.2.0] - 2026-04-01\n\nEmbedded browser: " + lockBrowser + "\n\nNotes.\n\n## [0.1.0] - 2026-03-01\n\nEmbedded browser: " + lockBrowser + "\n\nOld.\n\n[Unreleased]: https://github.com/o/r/compare/v0.2.0...HEAD\n[0.2.0]: https://github.com/o/r/compare/v0.1.0...v0.2.0\n[0.1.0]: https://github.com/o/r/releases/tag/v0.1.0\n"
	notes, err := mustParse(t, text).notes(notesOptions{Version: "0.2.0", Browser: lockBrowser, Hashes: "t", Commits: got, Repo: "o/r"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notes, "### Commits\n\n#### Breaking changes\n") || !strings.HasSuffix(notes, "compare/v0.1.0...v0.2.0\n") {
		t.Fatalf("notes:\n%s", notes)
	}
}
