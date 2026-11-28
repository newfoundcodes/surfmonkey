// Package prcomment keeps the one comment that a tool of this repository writes on a pull request.
//
// The tools that use it (tools/benchgate, tools/docspreview) run in a workflow that follows the run of a pull request, from
// the default branch, with the right to comment. They find the pull request from the commit that the run measured, write
// the comment when they have something to say, rewrite it when the next run says it again or says something else, and
// correct it when there is no longer anything to say, so that a comment never goes on warning about what was fixed.
package prcomment

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var (
	shaRE  = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	repoRE = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*/[A-Za-z0-9._-]+$`)
	urlRE  = regexp.MustCompile(`^https://[A-Za-z0-9._~:/?#@!$&'*+,;=%-]+$`)
)

// ValidSHA reports whether s is the hash of a commit, as the workflows pass it in.
func ValidSHA(s string) bool { return shaRE.MatchString(s) }

// ValidRepo reports whether s is owner/name, with nothing in it that makes a path of the API go elsewhere.
func ValidRepo(s string) bool {
	_, name, _ := strings.Cut(s, "/")
	return repoRE.MatchString(s) && name != "." && name != ".."
}

// ValidLink reports whether s can be the target of a link in a comment: an https address with no space, no bracket and no
// parenthesis in it, which would end the link and begin another.
func ValidLink(s string) bool { return urlRE.MatchString(s) }

// API is what the comment needs of GitHub. The tests of the tools give it a fake.
type API interface {
	// PullRequests lists the open pull requests whose head is the commit.
	PullRequests(sha string) ([]int, error)
	// Find returns the id of the comment of the tool on a pull request, 0 when it has none.
	Find(pr int) (int64, error)
	Create(pr int, body string) error
	Update(id int64, body string) error
}

// Sync writes body on the pull requests of a commit. A pull request that has the comment of the tool gets it rewritten; one
// that has none gets it written only when create is true, which is how a run with nothing to say stays quiet where it has
// said nothing and corrects the comment where it has said something.
func Sync(api API, sha, body string, create bool, log io.Writer) error {
	prs, err := api.PullRequests(sha)
	if err != nil {
		return err
	}
	if len(prs) == 0 {
		_, _ = fmt.Fprintf(log, "no open pull request has the commit %s as its head; there is nobody to tell\n", sha)
		return nil
	}
	for _, pr := range prs {
		id, err := api.Find(pr)
		if err != nil {
			return err
		}
		switch {
		case id != 0:
			if err := api.Update(id, body); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(log, "#%d: rewrote the comment\n", pr)
		case create:
			if err := api.Create(pr, body); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(log, "#%d: wrote the comment\n", pr)
		default:
			_, _ = fmt.Fprintf(log, "#%d: nothing to say and no comment to correct\n", pr)
		}
	}
	return nil
}

// GH implements API with the gh command line tool, which reads the token from GH_TOKEN.
type GH struct {
	Repo   string // owner/name
	Author string // the login that writes the comments: github-actions[bot] for the token of a workflow
	Marker string // a line that the comment of the tool has and no other comment has
}

func (g GH) gh(args ...string) (string, error) {
	cmd := exec.Command("gh", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("gh %s: %w: %s", strings.Join(args[:min(len(args), 2)], " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (g GH) PullRequests(sha string) ([]int, error) {
	out, err := g.gh("api", "repos/"+g.Repo+"/commits/"+sha+"/pulls", "--jq",
		fmt.Sprintf(`.[] | select(.state == "open" and .head.sha == %q) | .number`, sha))
	if err != nil {
		return nil, err
	}
	var prs []int
	for _, line := range strings.Fields(out) {
		n, err := strconv.Atoi(line)
		if err != nil {
			return nil, fmt.Errorf("gh api printed %q, not a pull request number", line)
		}
		prs = append(prs, n)
	}
	return prs, nil
}

func (g GH) Find(pr int) (int64, error) {
	out, err := g.gh("api", "--paginate", "repos/"+g.Repo+"/issues/"+strconv.Itoa(pr)+"/comments", "--jq",
		fmt.Sprintf(`.[] | select(.user.login == %q and (.body | contains(%q))) | .id`, g.Author, g.Marker))
	if err != nil || out == "" {
		return 0, err
	}
	id, err := strconv.ParseInt(strings.Fields(out)[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("gh api printed %q, not a comment id", out)
	}
	return id, nil
}

func (g GH) Create(pr int, body string) error {
	_, err := g.gh("api", "-X", "POST", "repos/"+g.Repo+"/issues/"+strconv.Itoa(pr)+"/comments", "-f", "body="+body)
	return err
}

func (g GH) Update(id int64, body string) error {
	_, err := g.gh("api", "-X", "PATCH", "repos/"+g.Repo+"/issues/comments/"+strconv.FormatInt(id, 10), "-f", "body="+body)
	return err
}

// ChangedFiles lists the files that a pull request changes, as GitHub names them.
func (g GH) ChangedFiles(pr int) ([]string, error) {
	out, err := g.gh("api", "--paginate", "repos/"+g.Repo+"/pulls/"+strconv.Itoa(pr)+"/files", "--jq", ".[].filename")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}
