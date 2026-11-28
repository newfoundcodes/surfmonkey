package main

import (
	"bytes"
	"errors"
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

func newFakeAPI(prs ...int) *fakeAPI {
	return &fakeAPI{prs: prs, existing: map[int]int64{}, created: map[int]string{}, updated: map[int64]string{}}
}

func (f *fakeAPI) err(call string) error {
	if f.fail == call {
		return errors.New(call + " failed")
	}
	return nil
}

func (f *fakeAPI) PullRequests(sha string) ([]int, error) { return f.prs, f.err("PullRequests") }
func (f *fakeAPI) Find(pr int) (int64, error)             { return f.existing[pr], f.err("Find") }
func (f *fakeAPI) Create(pr int, body string) error {
	f.created[pr] = body
	return f.err("Create")
}
func (f *fakeAPI) Update(id int64, body string) error {
	f.updated[id] = body
	return f.err("Update")
}

func TestTheCommentIsWrittenRewrittenOrNotWritten(t *testing.T) {
	slower := slowerRows(t)
	quiet := []Row{{Package: "m/internal/x", Name: "Fine", Unit: "sec/op", Base: 1, Head: 1, Change: "~", P: 1}}
	for _, c := range []struct {
		name         string
		rows         []Row
		prs          []int
		existing     map[int]int64
		wantCreated  []int
		wantUpdated  []int64
		wantInLog    string
		wantOnUpdate string
	}{
		{"a slowdown and no comment yet", slower, []int{7}, nil, []int{7}, nil, "#7: wrote the comment", ""},
		{"a slowdown and the comment of the earlier run", slower, []int{7}, map[int]int64{7: 99}, nil, []int64{99}, "#7: rewrote the comment", "got slower"},
		{"nothing slower any more", quiet, []int{7}, map[int]int64{7: 99}, nil, []int64{99}, "#7: rewrote the comment", "no longer holds"},
		{"nothing slower and nothing to correct", quiet, []int{7}, nil, nil, nil, "#7: nothing to say and no comment to correct", ""},
		{"two pull requests with the same head", slower, []int{7, 8}, map[int]int64{8: 55}, []int{7}, []int64{55}, "#8: rewrote", ""},
		{"no pull request", slower, nil, nil, nil, nil, "there is nobody to tell", ""},
	} {
		api := newFakeAPI(c.prs...)
		for pr, id := range c.existing {
			api.existing[pr] = id
		}
		var log bytes.Buffer
		if err := comment(c.rows, testHot(t), testRules, "0123456789ab", "https://github.com/o/r/actions/runs/1", api, &log); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(api.created) != len(c.wantCreated) || len(api.updated) != len(c.wantUpdated) {
			t.Errorf("%s: created %v, updated %v", c.name, api.created, api.updated)
		}
		for _, pr := range c.wantCreated {
			if body := api.created[pr]; !strings.HasPrefix(body, commentMarker) || !strings.Contains(body, "CounterInc") {
				t.Errorf("%s: the comment on #%d is %q", c.name, pr, body)
			}
		}
		for _, id := range c.wantUpdated {
			if body, ok := api.updated[id]; !ok || !strings.HasPrefix(body, commentMarker) || !strings.Contains(body, c.wantOnUpdate) {
				t.Errorf("%s: the comment %d is %q, want %q in it", c.name, id, body, c.wantOnUpdate)
			}
		}
		if !strings.Contains(log.String(), c.wantInLog) {
			t.Errorf("%s: the log says %q, want %q", c.name, log.String(), c.wantInLog)
		}
	}
}

func TestAFailureOfGitHubIsNotHidden(t *testing.T) {
	for _, call := range []string{"PullRequests", "Find", "Create", "Update"} {
		api := newFakeAPI(7)
		api.fail = call
		if call == "Update" {
			api.existing[7] = 99
		}
		if err := comment(slowerRows(t), testHot(t), testRules, "abcdef0", "", api, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), call+" failed") {
			t.Errorf("%s: %v", call, err)
		}
	}
}
