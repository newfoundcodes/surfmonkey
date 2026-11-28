package prcomment

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeAPI is GitHub as the comment sees it.
type fakeAPI struct {
	prs      []int
	existing map[int]int64 // pull request -> id of the comment that is there
	created  map[int]string
	updated  map[int64]string
	fail     string // the call that fails
}

func newFake(prs ...int) *fakeAPI {
	return &fakeAPI{prs: prs, existing: map[int]int64{}, created: map[int]string{}, updated: map[int64]string{}}
}

func (f *fakeAPI) err(call string) error {
	if f.fail == call {
		return errors.New(call + " failed")
	}
	return nil
}

func (f *fakeAPI) PullRequests(string) ([]int, error) { return f.prs, f.err("PullRequests") }
func (f *fakeAPI) Find(pr int) (int64, error)         { return f.existing[pr], f.err("Find") }
func (f *fakeAPI) Create(pr int, body string) error {
	f.created[pr] = body
	return f.err("Create")
}
func (f *fakeAPI) Update(id int64, body string) error {
	f.updated[id] = body
	return f.err("Update")
}

func TestTheCommentIsWrittenRewrittenOrNotWritten(t *testing.T) {
	for _, c := range []struct {
		name        string
		prs         []int
		existing    map[int]int64
		create      bool
		wantCreated []int
		wantUpdated []int64
		wantInLog   string
	}{
		{"something to say and no comment yet", []int{7}, nil, true, []int{7}, nil, "#7: wrote the comment"},
		{"something to say and a comment of the run before", []int{7}, map[int]int64{7: 99}, true, nil, []int64{99}, "#7: rewrote the comment"},
		{"nothing to say, the comment is corrected", []int{7}, map[int]int64{7: 99}, false, nil, []int64{99}, "#7: rewrote the comment"},
		{"nothing to say and nothing to correct", []int{7}, nil, false, nil, nil, "#7: nothing to say and no comment to correct"},
		{"two pull requests with the same head", []int{7, 8}, map[int]int64{8: 55}, true, []int{7}, []int64{55}, "#8: rewrote the comment"},
		{"no pull request", nil, nil, true, nil, nil, "there is nobody to tell"},
	} {
		api := newFake(c.prs...)
		for pr, id := range c.existing {
			api.existing[pr] = id
		}
		var log bytes.Buffer
		if err := Sync(api, "abc1234", "the body", c.create, &log); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(api.created) != len(c.wantCreated) || len(api.updated) != len(c.wantUpdated) {
			t.Errorf("%s: created %v, updated %v", c.name, api.created, api.updated)
		}
		for _, pr := range c.wantCreated {
			if api.created[pr] != "the body" {
				t.Errorf("%s: the comment on #%d is %q", c.name, pr, api.created[pr])
			}
		}
		for _, id := range c.wantUpdated {
			if api.updated[id] != "the body" {
				t.Errorf("%s: the comment %d is %q", c.name, id, api.updated[id])
			}
		}
		if !strings.Contains(log.String(), c.wantInLog) {
			t.Errorf("%s: the log says %q, want %q", c.name, log.String(), c.wantInLog)
		}
	}
}

func TestAFailureOfGitHubIsNotHidden(t *testing.T) {
	for _, call := range []string{"PullRequests", "Find", "Create", "Update"} {
		api := newFake(7)
		api.fail = call
		if call == "Update" {
			api.existing[7] = 99
		}
		if err := Sync(api, "abcdef0", "body", true, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), call+" failed") {
			t.Errorf("%s: %v", call, err)
		}
	}
}

// ghScript writes a gh that records its arguments, one call to a line, and prints what the test says for the call.
func ghScript(t *testing.T, answers [][2]string) (calls string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls.txt")
	var script strings.Builder
	script.WriteString("#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + calls + "\ncase \"$*\" in\n")
	for _, a := range answers { // the first pattern that fits answers
		fmt.Fprintf(&script, "  *'%s'*) printf '%%s' '%s' ;;\n", a[0], a[1])
	}
	script.WriteString("  *) echo 'unexpected call' >&2; exit 1 ;;\nesac\n")
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls
}

func TestTheGhCommentsOfTheWorkflow(t *testing.T) {
	calls := ghScript(t, [][2]string{
		{"-X POST", "{}"},
		{"-X PATCH", "{}"},
		{"commits/abc1234/pulls", "12\n13"},
		{"issues/12/comments", "4001\n4002"},
		{"issues/13/comments", ""},
	})
	g := GH{Repo: "o/r", Author: "github-actions[bot]", Marker: "<!-- the-marker -->"}
	prs, err := g.PullRequests("abc1234")
	if err != nil || len(prs) != 2 || prs[0] != 12 || prs[1] != 13 {
		t.Fatalf("PullRequests = %v, %v", prs, err)
	}
	if id, err := g.Find(12); err != nil || id != 4001 {
		t.Errorf("Find(12) = %d, %v: the first of the comments of this tool", id, err)
	}
	if id, err := g.Find(13); err != nil || id != 0 {
		t.Errorf("Find(13) = %d, %v", id, err)
	}
	if err := g.Create(13, "the *body*"); err != nil {
		t.Error(err)
	}
	if err := g.Update(4001, "another"); err != nil {
		t.Error(err)
	}
	data, _ := os.ReadFile(calls)
	log := string(data)
	for _, want := range []string{
		`api repos/o/r/commits/abc1234/pulls --jq .[] | select(.state == "open" and .head.sha == "abc1234") | .number`,
		`api --paginate repos/o/r/issues/12/comments --jq .[] | select(.user.login == "github-actions[bot]" and (.body | contains("<!-- the-marker -->"))) | .id`,
		"api -X POST repos/o/r/issues/13/comments -f body=the *body*",
		"api -X PATCH repos/o/r/issues/comments/4001 -f body=another",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("gh was not called with %q; the calls were:\n%s", want, log)
		}
	}
}

func TestTheGhCommentsThatGoWrong(t *testing.T) {
	ghScript(t, [][2]string{{"commits/bad/pulls", "twelve"}, {"issues/1/comments", "x"}})
	g := GH{Repo: "o/r", Author: "a", Marker: "m"}
	if _, err := g.PullRequests("bad"); err == nil || !strings.Contains(err.Error(), "not a pull request number") {
		t.Errorf("PullRequests: %v", err)
	}
	if _, err := g.Find(1); err == nil || !strings.Contains(err.Error(), "not a comment id") {
		t.Errorf("Find: %v", err)
	}
	if _, err := g.PullRequests("nothing-here"); err == nil || !strings.Contains(err.Error(), "unexpected call") {
		t.Errorf("a gh that fails does not say why: %v", err)
	}
	if err := g.Create(3, "x"); err == nil {
		t.Error("a gh that fails was not noticed")
	}
}

func TestTheFilesOfAPullRequest(t *testing.T) {
	calls := ghScript(t, [][2]string{{"pulls/12/files", "docs/a.md\ndocs/b dir/c.md"}, {"pulls/13/files", ""}})
	g := GH{Repo: "o/r"}
	files, err := g.ChangedFiles(12)
	if err != nil || len(files) != 2 || files[0] != "docs/a.md" || files[1] != "docs/b dir/c.md" {
		t.Errorf("ChangedFiles(12) = %q, %v", files, err)
	}
	if files, err := g.ChangedFiles(13); err != nil || len(files) != 0 {
		t.Errorf("ChangedFiles(13) = %q, %v", files, err)
	}
	if data, _ := os.ReadFile(calls); !strings.Contains(string(data), "api --paginate repos/o/r/pulls/12/files --jq .[].filename") {
		t.Errorf("gh was called as:\n%s", data)
	}
	if _, err := g.ChangedFiles(14); err == nil {
		t.Error("a gh that fails was not noticed")
	}
}

func TestWhatAWorkflowMayPassIn(t *testing.T) {
	for in, want := range map[string]bool{"abcdef0": true, "0123456789abcdef0123456789abcdef01234567": true, "abcdef": false, "ABCDEF0": false, "main": false, "abcdef0; rm -rf /": false, "": false} {
		if got := ValidSHA(in); got != want {
			t.Errorf("ValidSHA(%q) = %v", in, got)
		}
	}
	for in, want := range map[string]bool{"o/r": true, "new-found_codes/sur.fmonkey": true, "o/.github": true, "../x": false, "o/..": false, "o/.": false, "o": false, "o/r/s": false, "o/r s": false, "": false, "/r": false} {
		if got := ValidRepo(in); got != want {
			t.Errorf("ValidRepo(%q) = %v", in, got)
		}
	}
	for in, want := range map[string]bool{"https://github.com/o/r/actions/runs/7": true, "http://github.com/": false, "javascript:alert(1)": false, "https://x.example/a)[b](https://evil.example": false, "https://x.example/a b": false, "": false} {
		if got := ValidLink(in); got != want {
			t.Errorf("ValidLink(%q) = %v", in, got)
		}
	}
}
