package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func tags(names ...string) []Tag {
	out := make([]Tag, len(names))
	for i, n := range names {
		out[i] = Tag{Name: n, SHA: strings.Repeat("a", 39) + string(rune('a'+i%6))}
	}
	return out
}

func ids(p Plan) []string {
	out := make([]string, 0, len(p.Versions))
	for _, v := range p.Versions {
		out = append(out, v.ID+"="+v.Tag)
	}
	return out
}

func TestSelectTakesTheNewestReleaseOfEachMajorVersion(t *testing.T) {
	cases := []struct {
		name     string
		tags     []string
		minMajor int
		max      int
		want     []string
	}{
		{"no tags", nil, 1, 3, []string{}},
		{"one release", []string{"v1.0.0"}, 1, 3, []string{"v1=v1.0.0"}},
		{"the newest of a major, by number and not by text", []string{"v1.9.0", "v1.10.0", "v1.2.3"}, 1, 3, []string{"v1=v1.10.0"}},
		{"patches of the same minor", []string{"v1.10.0", "v1.10.2", "v1.10.1"}, 1, 3, []string{"v1=v1.10.2"}},
		{"the newest major first", []string{"v1.4.2", "v3.0.0", "v2.1.0", "v2.0.0"}, 1, 3, []string{"v3=v3.0.0", "v2=v2.1.0", "v1=v1.4.2"}},
		{"only as many majors as asked for, the newest", []string{"v1.0.0", "v2.0.0", "v3.0.0", "v4.0.0"}, 1, 2, []string{"v4=v4.0.0", "v3=v3.0.0"}},
		{"all of them with no limit", []string{"v1.0.0", "v2.0.0", "v3.0.0", "v4.0.0"}, 1, 0, []string{"v4=v4.0.0", "v3=v3.0.0", "v2=v2.0.0", "v1=v1.0.0"}},
		{"a pre-release is not a release", []string{"v1.0.0-rc.1", "v1.0.0-beta.2", "v2.0.0-rc.1"}, 1, 3, []string{}},
		{"a pre-release does not replace a release", []string{"v1.0.0", "v1.1.0-rc.1"}, 1, 3, []string{"v1=v1.0.0"}},
		{"0.x has no documentation of its own", []string{"v0.9.0", "v0.10.1"}, 1, 3, []string{}},
		{"0.x has it when asked", []string{"v0.9.0", "v0.10.1"}, 0, 3, []string{"v0=v0.10.1"}},
		{"what is not a release tag is ignored", []string{"v1.2", "v1.2.3.4", "V1.2.3", "v01.2.3", "latest", "nightly", "v1.2.3+build", "v1.x.0"}, 1, 3, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ids(Select(tags(tc.tags...), tc.minMajor, tc.max))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAVersionIsServedUnderItsId(t *testing.T) {
	p := Select([]Tag{{Name: "v2.3.4", SHA: "abc"}}, 1, 3)
	want := Version{ID: "v2", Tag: "v2.3.4", SHA: "abc", Path: "/v2/"}
	if len(p.Versions) != 1 || p.Versions[0] != want {
		t.Fatalf("got %+v, want %+v", p.Versions, want)
	}
}

func TestTheKeyChangesWhenAVersionDoes(t *testing.T) {
	base := []Tag{{"v1.0.0", "aaa"}, {"v2.0.0", "bbb"}}
	key := Select(base, 1, 3).Key
	if len(key) != 64 {
		t.Fatalf("the key is %q", key)
	}
	reversed := []Tag{base[1], base[0]}
	if got := Select(reversed, 1, 3).Key; got != key {
		t.Fatalf("the order of the tags changed the key: %s and %s", got, key)
	}
	moved := []Tag{{"v1.0.0", "ccc"}, {"v2.0.0", "bbb"}}
	if got := Select(moved, 1, 3).Key; got == key {
		t.Fatal("a tag that names another commit has the same key: a cache would be taken for the new build")
	}
	if got := Select(append(base, Tag{"v3.0.0", "ddd"}), 1, 3).Key; got == key {
		t.Fatal("a new release has the same key")
	}
	if got := Select(append(base, Tag{"v1.0.1-rc.1", "eee"}), 1, 3).Key; got != key {
		t.Fatal("a pre-release changed the key")
	}
	if a, b := Select(nil, 1, 3).Key, Select([]Tag{{"v1.0.0-rc.1", "x"}}, 1, 3).Key; a != b || a == "" {
		t.Fatalf("the key of no versions is %q and %q", a, b)
	}
}

func TestParseTagsReadsTheObjectOrTheCommitItPointsAt(t *testing.T) {
	got := parseTags("v1.0.0 aaa \nv1.1.0 bbb ccc\n\n  \nbroken\nv2.0.0 ddd  \n")
	want := []Tag{{"v1.0.0", "aaa"}, {"v1.1.0", "ccc"}, {"v2.0.0", "ddd"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestListTagsAsksGitForTheTagsAndSaysWhatItSaid(t *testing.T) {
	old := runGit
	defer func() { runGit = old }()
	var gotDir string
	var gotArgs []string
	runGit = func(_ context.Context, dir string, args ...string) ([]byte, error) {
		gotDir, gotArgs = dir, args
		return []byte("v1.0.0 aaa\n"), nil
	}
	tagsRead, err := ListTags(context.Background(), "/repo")
	if err != nil || len(tagsRead) != 1 || tagsRead[0] != (Tag{"v1.0.0", "aaa"}) {
		t.Fatalf("got %v, %v", tagsRead, err)
	}
	if gotDir != "/repo" || gotArgs[0] != "for-each-ref" || gotArgs[len(gotArgs)-1] != "refs/tags/v*" {
		t.Fatalf("git was run as %q in %q", gotArgs, gotDir)
	}
	runGit = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("boom") }
	if _, err := ListTags(context.Background(), "."); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("got %v", err)
	}
}

// git is what the tags are read with, so the real one is asked once, in a repository that this makes.
func TestListTagsInARealRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	empty := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+k+"_NAME", "t")
		t.Setenv("GIT_"+k+"_EMAIL", "t@example.com")
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "one")
	first := git("rev-parse", "HEAD")
	git("tag", "v1.0.0")
	git("commit", "-q", "--allow-empty", "-m", "two")
	second := git("rev-parse", "HEAD")
	git("tag", "-a", "-m", "release", "v1.1.0")
	git("tag", "nightly")
	got, err := ListTags(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"v1.0.0": first, "v1.1.0": second}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for _, tag := range got {
		if want[tag.Name] != tag.SHA {
			t.Fatalf("%s names %s, want %s (an annotated tag is followed to its commit)", tag.Name, tag.SHA, want[tag.Name])
		}
	}
	plan := Select(got, 1, 3)
	if len(plan.Versions) != 1 || plan.Versions[0].SHA != second {
		t.Fatalf("got %+v", plan.Versions)
	}
	if _, err := ListTags(context.Background(), dir); err == nil {
		t.Fatal("a folder that is no repository was read")
	}
}
