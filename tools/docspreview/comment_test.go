package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/tools/internal/prcomment"
)

// fakeGH is GitHub as the commands see it.
type fakeGH struct {
	prs      []int
	files    []string
	existing map[int]int64
	created  map[int]string
	updated  map[int64]string
	fail     string
}

func newFakeGH(prs ...int) *fakeGH {
	return &fakeGH{prs: prs, existing: map[int]int64{}, created: map[int]string{}, updated: map[int64]string{}}
}

func (f *fakeGH) err(call string) error {
	if f.fail == call {
		return errors.New(call + " failed")
	}
	return nil
}

func (f *fakeGH) PullRequests(string) ([]int, error) { return f.prs, f.err("PullRequests") }
func (f *fakeGH) Find(pr int) (int64, error)         { return f.existing[pr], f.err("Find") }
func (f *fakeGH) ChangedFiles(int) ([]string, error) { return f.files, f.err("ChangedFiles") }
func (f *fakeGH) Create(pr int, body string) error   { f.created[pr] = body; return f.err("Create") }
func (f *fakeGH) Update(id int64, body string) error { f.updated[id] = body; return f.err("Update") }

var _ prcomment.API = (*fakeGH)(nil)

func depsWith(f *fakeGH) deps {
	return deps{api: func(repo, author string) ghAPI { return f }}
}

const goodManifest = `{"version": 1, "more": 2, "pages": [
  {"path": "/getting-started/quick-start/", "shots": [
    {"name": "desktop", "file": "getting-started-quick-start-desktop.png", "width": 1280, "height": 5230, "bytes": 1000},
    {"name": "mobile", "error": "the server answered 500: <script>alert(1)</script>"}]},
  {"path": "/", "shots": [
    {"name": "desktop", "file": "home-desktop.png", "width": 1280, "height": 900, "bytes": 10},
    {"name": "mobile", "file": "home-mobile.png", "width": 390, "height": 2000, "bytes": 10}]},
  {"path": "/project/changelog/", "shots": [
    {"name": "desktop", "file": "project-changelog-desktop.png", "width": 1280, "height": 10000, "bytes": 10, "cut": 10000},
    {"name": "mobile", "file": "project-changelog-mobile.png", "width": 390, "height": 10000, "bytes": 10, "cut": 99999999}]}
]}`

func TestTheManifestIsNotBelieved(t *testing.T) {
	m, err := readManifest(strings.NewReader(goodManifest))
	if err != nil || len(m.Pages) != 3 || m.More != 2 {
		t.Fatalf("%+v, %v", m, err)
	}
	if s := m.Pages[0].Shots[1]; s.File != "" || s.Error != "failed" {
		t.Errorf("what a view says when it failed is repeated: %+v", s)
	}
	if d, p := m.Pages[2].Shots[0], m.Pages[2].Shots[1]; d.Cut != 10000 || p.Cut != 100000 {
		t.Errorf("the height of a cut is kept, within reason: %+v, %+v", d, p)
	}

	hostile := `{"version": 1, "more": -5, "pages": [
	  {"path": "/ok/", "shots": [
	    {"name": "desktop", "file": "../../etc/passwd.png", "width": 10, "height": 10, "bytes": 5},
	    {"name": "mobile", "file": "ok.png", "width": 0, "height": 10, "bytes": 5},
	    {"name": "Bad Name", "file": "x.png", "width": 1, "height": 1, "bytes": 1},
	    {"name": "tablet", "file": "tablet.png", "width": 768, "height": 1024, "bytes": 99, "cut": -3},
	    {"name": "wide", "file": "wide.png", "width": 768, "height": 1024, "bytes": 99, "cut": 7}]},
	  {"path": "/a b/", "shots": []},
	  {"path": "https://evil.example/", "shots": []},
	  {"path": "/x/..%2f/", "shots": []},
	  {"path": "/ok/\n[x](http://evil)", "shots": []}
	]}`
	m, err = readManifest(strings.NewReader(hostile))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Pages) != 1 || m.Pages[0].Path != "/ok/" || m.More != 0 {
		t.Fatalf("what was kept: %+v", m)
	}
	shots := m.Pages[0].Shots
	if len(shots) != 4 || shots[0].File != "" || shots[1].File != "" || shots[2].File != "tablet.png" || shots[2].Cut != 0 || shots[3].Cut != 7 {
		t.Errorf("the views that were kept: %+v", shots)
	}

	for name, body := range map[string]string{
		"a version that is not ours": `{"version": 2}`,
		"no JSON":                    `pages`,
		"too many pages":             `{"version": 1, "pages": [` + strings.Repeat(`{"path": "/"},`, 100) + `{"path": "/"}]}`,
		"too long":                   `{"version": 1, "note": "` + strings.Repeat("x", maxManifestBytes) + `"}`,
	} {
		if _, err := readManifest(strings.NewReader(body)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestTheCommentSaysWhatWasRendered(t *testing.T) {
	m, _ := readManifest(strings.NewReader(goodManifest))
	body := renderComment(m, "0123456789abcdef0123", "https://github.com/o/r/actions/runs/7", "https://github.com/o/r/actions/runs/6")
	for _, want := range []string{
		commentMarker + "\n### Documentation preview",
		"(commit `0123456789ab`)",
		"| `/getting-started/quick-start/` | 1280 × 5230 | failed |",
		"| `/` | 1280 × 900 | 390 × 2000 |",
		"| `/project/changelog/` | 1280 × 10000 (top) | 390 × 10000 (top) |",
		"A page too tall for one image is shown from its top, as far as 10000 px; its size says (top).",
		"a desktop (1280 px wide) in the light theme, and a phone (390 px) in the dark one",
		"2 more changed pages are not shown.",
		"artifact **docs-preview** of [this run](https://github.com/o/r/actions/runs/7)",
		"artifact **github-pages** of the Docs run ([here](https://github.com/o/r/actions/runs/6))",
		"python3 -m http.server",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the comment lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "script") {
		t.Errorf("an error of the other run is in the comment:\n%s", body)
	}
	none := renderComment(Manifest{Version: 1}, "abc1234", "", "")
	if !strings.HasPrefix(none, commentMarker) || !strings.Contains(none, "changes no page that the site builds") || strings.Contains(none, "| Page |") {
		t.Errorf("the correction:\n%s", none)
	}
	if body := renderComment(Manifest{Version: 1, Pages: m.Pages[:2]}, "", "", ""); strings.Contains(body, "too tall for one image") {
		t.Errorf("a comment tells of a cut that there was none of:\n%s", body)
	}
	bare := renderComment(m, "", "", "")
	if strings.Contains(bare, "(commit") || strings.Contains(bare, "this run]") || strings.Contains(bare, "([here]") {
		t.Errorf("a comment names what it was not given:\n%s", bare)
	}
	if cell(Page{Path: "/"}, "desktop") != "-" {
		t.Error("a view that was never tried is not a dash")
	}
}

func TestTheCommentCommand(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifest, []byte(goodManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(empty, []byte(`{"version": 1, "pages": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sha := "0123456789abcdef0123456789abcdef01234567"
	base := []string{"-head-sha", sha, "-repo", "o/r"}

	gh := newFakeGH(5)
	var out bytes.Buffer
	if err := cmdComment(append([]string{"-manifest", manifest, "-run-url", "https://github.com/o/r/actions/runs/7"}, base...), depsWith(gh), &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if body := gh.created[5]; !strings.Contains(body, "[this run](https://github.com/o/r/actions/runs/7)") || !strings.Contains(out.String(), "#5: wrote the comment") {
		t.Errorf("created %v, log %q", gh.created, out.String())
	}

	// A commit that changes no page corrects the comment that is there, and writes none where there is none.
	gh = newFakeGH(5, 6)
	gh.existing[6] = 77
	out.Reset()
	if err := cmdComment(append([]string{"-manifest", empty}, base...), depsWith(gh), &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(gh.created) != 0 || !strings.Contains(gh.updated[77], "no longer holds") || !strings.Contains(out.String(), "#5: nothing to say") {
		t.Errorf("created %v, updated %v, log %q", gh.created, gh.updated, out.String())
	}

	out.Reset()
	if err := cmdComment(append([]string{"-manifest", manifest, "-dry-run"}, base...), depsWith(newFakeGH()), &out, &bytes.Buffer{}); err != nil || !strings.HasPrefix(out.String(), commentMarker) {
		t.Errorf("a dry run: %v, %q", err, out.String())
	}

	for name, args := range map[string][]string{
		"no manifest":                  {"-head-sha", sha},
		"no sha":                       {"-manifest", manifest},
		"a sha that is not":            {"-manifest", manifest, "-head-sha", "main; rm -rf /", "-repo", "o/r"},
		"a repository that is not":     {"-manifest", manifest, "-head-sha", sha, "-repo", "../x"},
		"a link that is not":           append([]string{"-manifest", manifest, "-run-url", "javascript:alert(1)"}, base...),
		"a manifest that is not there": append([]string{"-manifest", filepath.Join(dir, "none.json")}, base...),
	} {
		if err := cmdComment(args, depsWith(newFakeGH()), &out, &bytes.Buffer{}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{"version": 9}`), 0o644)
	if err := cmdComment(append([]string{"-manifest", bad}, base...), depsWith(newFakeGH()), &out, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "version") {
		t.Errorf("a manifest of another version: %v", err)
	}
}

func TestTheFilesCommand(t *testing.T) {
	gh := newFakeGH(9, 10)
	gh.files = []string{"docs/a.md", "Makefile"}
	var out, errOut bytes.Buffer
	if err := cmdFiles([]string{"-head-sha", "abcdef0", "-repo", "o/r"}, depsWith(gh), &out, &errOut); err != nil || out.String() != "docs/a.md\nMakefile\n" {
		t.Errorf("%v, %q", err, out.String())
	}
	out.Reset()
	if err := cmdFiles([]string{"-head-sha", "abcdef0", "-repo", "o/r"}, depsWith(newFakeGH()), &out, &errOut); err != nil || out.Len() != 0 || !strings.Contains(errOut.String(), "no open pull request") {
		t.Errorf("a commit with no pull request: %v, %q, %q", err, out.String(), errOut.String())
	}
	for _, call := range []string{"PullRequests", "ChangedFiles"} {
		f := newFakeGH(1)
		f.fail = call
		if err := cmdFiles([]string{"-head-sha", "abcdef0", "-repo", "o/r"}, depsWith(f), &out, &errOut); err == nil || !strings.Contains(err.Error(), call) {
			t.Errorf("%s: %v", call, err)
		}
	}
	if err := cmdFiles([]string{"-head-sha", "nope", "-repo", "o/r"}, depsWith(newFakeGH()), &out, &errOut); err == nil {
		t.Error("a sha that is not one was accepted")
	}
}

func TestTheCommandLine(t *testing.T) {
	d := depsWith(newFakeGH())
	run1 := func(args ...string) (int, string) {
		var stderr bytes.Buffer
		return run(args, d, strings.NewReader(""), &bytes.Buffer{}, &stderr), stderr.String()
	}
	if code, msg := run1(); code != 2 || !strings.Contains(msg, "usage:") {
		t.Errorf("no command: %d %q", code, msg)
	}
	if code, msg := run1("frobnicate"); code != 1 || !strings.Contains(msg, `unknown command "frobnicate"`) {
		t.Errorf("unknown command: %d %q", code, msg)
	}
	for _, args := range [][]string{{"help"}, {"files", "-h"}, {"pages", "-h"}, {"shoot", "-h"}, {"comment", "-h"}} {
		if code, _ := run1(args...); code != 0 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if code, msg := run1("pages"); code != 1 || !strings.Contains(msg, "-site is required") {
		t.Errorf("pages without a site: %d %q", code, msg)
	}
	if realDeps().api("o/r", "bot") == nil || realDeps().client == nil {
		t.Error("realDeps is not complete")
	}
}
