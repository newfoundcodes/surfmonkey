package main

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

// commentAPI is what the comment on a pull request needs of GitHub. The tests give it a fake.
type commentAPI interface {
	// PullRequests lists the open pull requests whose head is the commit.
	PullRequests(sha string) ([]int, error)
	// Find returns the id of the comment of the benchmarks on a pull request, 0 when it has none.
	Find(pr int) (int64, error)
	Create(pr int, body string) error
	Update(id int64, body string) error
}

// comment tells the pull requests of a commit what the benchmarks found. A run that finds a hot path that got slower writes
// the comment, or rewrites the one that is there; a run that finds none rewrites the comment that is there so that it does
// not go on warning, and writes none where there is none.
func comment(rows []Row, hot HotPaths, rules Rules, sha, runURL string, api commentAPI, log io.Writer) error {
	slower := slowerHot(rows, hot, rules)
	prs, err := api.PullRequests(sha)
	if err != nil {
		return err
	}
	if len(prs) == 0 {
		_, _ = fmt.Fprintf(log, "no open pull request has the commit %s as its head; there is nobody to tell\n", safeText(sha))
		return nil
	}
	body := renderComment(slower, rules, sha, runURL)
	for _, pr := range prs {
		id, err := api.Find(pr)
		if err != nil {
			return err
		}
		switch {
		case id == 0 && len(slower) == 0:
			_, _ = fmt.Fprintf(log, "#%d: nothing got slower and there is no comment to correct\n", pr)
		case id == 0:
			if err := api.Create(pr, body); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(log, "#%d: commented on %s\n", pr, plural(len(slower), "measurement", "measurements"))
		default:
			if err := api.Update(id, body); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(log, "#%d: rewrote the comment (%s slower)\n", pr, plural(len(slower), "measurement", "measurements"))
		}
	}
	return nil
}

// ghComments implements commentAPI with the gh command line tool, which reads the token from GH_TOKEN.
type ghComments struct {
	repo   string // owner/name
	author string // the login that wrote the comments of this tool: github-actions[bot] for the token of a workflow
}

func (g ghComments) gh(args ...string) (string, error) {
	cmd := exec.Command("gh", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("gh %s: %w: %s", strings.Join(args[:min(len(args), 2)], " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (g ghComments) PullRequests(sha string) ([]int, error) {
	out, err := g.gh("api", "repos/"+g.repo+"/commits/"+sha+"/pulls", "--jq",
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

func (g ghComments) Find(pr int) (int64, error) {
	out, err := g.gh("api", "--paginate", "repos/"+g.repo+"/issues/"+strconv.Itoa(pr)+"/comments", "--jq",
		fmt.Sprintf(`.[] | select(.user.login == %q and (.body | contains(%q))) | .id`, g.author, commentMarker))
	if err != nil || out == "" {
		return 0, err
	}
	id, err := strconv.ParseInt(strings.Fields(out)[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("gh api printed %q, not a comment id", out)
	}
	return id, nil
}

func (g ghComments) Create(pr int, body string) error {
	_, err := g.gh("api", "-X", "POST", "repos/"+g.repo+"/issues/"+strconv.Itoa(pr)+"/comments", "-f", "body="+body)
	return err
}

func (g ghComments) Update(id int64, body string) error {
	_, err := g.gh("api", "-X", "PATCH", "repos/"+g.repo+"/issues/comments/"+strconv.FormatInt(id, 10), "-f", "body="+body)
	return err
}
