package ciconfig_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const automerge = "dependabot-automerge.yml"

// The workflow may write to pull requests, and it reads what Dependabot wrote. It runs nothing that the pull request holds, and
// takes only what it must from outside the repository.
func TestTheAutoMergeOfDependabotRunsNothingThatThePullRequestHolds(t *testing.T) {
	w, ok := workflows(t)[automerge]
	if !ok {
		t.Fatalf("there is no %s", automerge)
	}
	if len(w.On) != 1 || !hasKey(w.On, "pull_request") {
		t.Errorf("the workflow is started by %v: it must be pull_request alone (pull_request_target runs with the secrets and the write token of the base repository on code that a fork wrote)", sortedKeys(w.On))
	}
	if writes(w.Permissions) {
		t.Errorf("the workflow gives every job the permissions %v: the job that merges asks for its own", w.Permissions)
	}
	if len(w.Jobs) != 1 {
		t.Fatalf("the workflow has %d jobs", len(w.Jobs))
	}
	for name, j := range w.Jobs {
		if !strings.Contains(j.If, "github.event.pull_request.user.login == 'dependabot[bot]'") || !strings.Contains(j.If, "vars.AUTOMERGE_PATCH_UPDATES == 'true'") {
			t.Errorf("%s runs when %q: it must be for Dependabot's pull requests only, and only when the repository has opted in", name, j.If)
		}
		perms, _ := j.Permissions.(map[string]any)
		for scope, level := range perms {
			if level == "write" && scope != "contents" && scope != "pull-requests" {
				t.Errorf("%s may write %s: contents and pull-requests are all that it needs", name, scope)
			}
		}
		for _, s := range j.Steps {
			if strings.HasPrefix(s.Uses, "actions/checkout") {
				t.Errorf("%s checks out the pull request: this workflow has the right to write and must not run what the pull request holds", name)
			}
			if s.Uses != "" && !strings.HasPrefix(s.Uses, "dependabot/fetch-metadata@") {
				t.Errorf("%s uses %s: the only action that this workflow may use is the one of Dependabot that reads the metadata", name, s.Uses)
			}
			if strings.Contains(s.Run, "${{") {
				t.Errorf("%s %s puts an expression into a script: what the pull request names (its title, its branch) would run in it; values go through env", name, s.Name)
			}
		}
	}
}

func hasKey(m map[string]any, k string) bool { _, ok := m[k]; return ok }

// ecosystemNames are the names that fetch-metadata gives the ecosystems of dependabot.yml.
var ecosystemNames = map[string]string{
	"go_modules":     "gomod",
	"npm_and_yarn":   "npm",
	"github_actions": "github-actions",
	"docker":         "docker",
	"terraform":      "terraform",
	"devcontainers":  "devcontainers",
}

// caseMatch says whether a shell's case would take s for the pattern: * stands for anything, a slash included.
func caseMatch(pattern, s string) bool {
	re := "^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$"
	return regexp.MustCompile(re).MatchString(s)
}

// What the workflow is willing to merge is a manifest that dependabot.yml has an entry for.
func TestTheAutoMergeListIsMadeOfWhatDependabotUpdates(t *testing.T) {
	d := readDependabot(t)
	list := autoMergeList(t)
	if len(list) == 0 {
		t.Fatal("the allow-list of the workflow is empty")
	}
	files := tracked(t)
	for _, item := range list {
		eco, dir, _ := strings.Cut(item, ":")
		name, ok := ecosystemNames[eco]
		if !ok {
			t.Errorf("%s: %q is not an ecosystem that fetch-metadata names", item, eco)
			continue
		}
		switch name {
		case "docker", "terraform", "devcontainers":
			t.Errorf("%s is merged by itself, and nothing in CI builds or deploys what it updates", item)
		}
		matched := 0
		for _, f := range files {
			m, ok := classify(f)
			if !ok || m.ecosystem != name || !caseMatch(dir, m.dir) {
				continue
			}
			matched++
			covered := false
			for _, u := range d.Updates {
				covered = covered || u.covers(m)
			}
			if !covered {
				t.Errorf("%s is merged by itself, and no entry of dependabot.yml updates %s", item, f)
			}
		}
		if matched == 0 {
			t.Errorf("%s is on the list of what is merged by itself, and no manifest of it is tracked", item)
		}
	}
}

func autoMergeList(t *testing.T) []string {
	t.Helper()
	w := workflows(t)[automerge]
	for _, j := range w.Jobs {
		return strings.Fields(j.Env["AUTOMERGE"])
	}
	t.Fatal("the workflow has no job")
	return nil
}

// stepScript is the script of the step of a job that has the name.
func stepScript(t *testing.T, name string) string {
	t.Helper()
	for _, j := range workflows(t)[automerge].Jobs {
		for _, s := range j.Steps {
			if s.Name == name {
				return s.Run
			}
		}
	}
	t.Fatalf("the workflow has no step %q", name)
	return ""
}

func needBash(t *testing.T) string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not available")
	}
	return bash
}

// The decision is shell, and runs on GitHub only: run it here, with what fetch-metadata gives, and see what it says.
func TestTheAutoMergeDecidesOnPatchUpdatesOfTheEcosystemsThatCIExercises(t *testing.T) {
	bash := needBash(t)
	script := stepScript(t, "Decide")
	list := strings.Join(autoMergeList(t), " ")
	cases := []struct {
		updateType, ecosystem, dir string
		want                       bool
	}{
		{"version-update:semver-patch", "go_modules", "/", true},
		{"version-update:semver-patch", "npm_and_yarn", "/docs", true},
		{"version-update:semver-patch", "npm_and_yarn", "/tools/sitecheck", true},
		{"version-update:semver-patch", "github_actions", "/", true},
		{"version-update:semver-patch", "github_actions", "/.github/actions/cache-browsers", true},
		{"version-update:semver-patch", "github_actions", "/packaging/github-action", true},
		{"version-update:semver-minor", "go_modules", "/", false},
		{"version-update:semver-major", "go_modules", "/", false},
		{"version-update:semver-minor", "github_actions", "/", false},
		{"", "go_modules", "/", false},
		{"version-update:semver-patch", "docker", "/", false},
		{"version-update:semver-patch", "terraform", "/deploy/terraform/aws-ec2", false},
		{"version-update:semver-patch", "devcontainers", "/", false},
		{"version-update:semver-patch", "npm_and_yarn", "/deploy/pulumi/aws-ec2", false},
		{"version-update:semver-patch", "npm_and_yarn", "/", false},
		{"version-update:semver-patch", "go_modules", "/docs", false},
		{"version-update:semver-patch", "", "", false},
		// Values that are not what they should be are text and nothing else.
		{"version-update:semver-patch", "go_modules", "/; touch pwned #", false},
		{"version-update:semver-patch", "$(touch pwned)", "/", false},
		{"version-update:semver-patch", "go_modules", "/ npm_and_yarn:/docs", false},
	}
	for _, c := range cases {
		dir := t.TempDir()
		out := filepath.Join(dir, "output")
		summary := filepath.Join(dir, "summary")
		cmd := exec.Command(bash, "-c", script)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"AUTOMERGE="+list, "UPDATE_TYPE="+c.updateType, "ECOSYSTEM="+c.ecosystem, "DIRECTORY="+c.dir,
			"GITHUB_OUTPUT="+out, "GITHUB_STEP_SUMMARY="+summary)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%+v: %v\n%s", c, err, b)
			continue
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Errorf("%+v: %v", c, err)
			continue
		}
		want := "merge=false\n"
		if c.want {
			want = "merge=true\n"
		}
		if string(got) != want {
			t.Errorf("%+v: the step wrote %q, want %q", c, got, want)
		}
		if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
			t.Errorf("%+v: a value was run as a command", c)
		}
		if s, _ := os.ReadFile(summary); len(s) == 0 {
			t.Errorf("%+v: nothing was said in the summary of the run", c)
		}
	}
}

// The merge asks the repository how it may be merged, and turns on auto-merge by that. A fake gh stands for GitHub: it keeps what it
// was asked, and answers the question about the repository from JSON as the real one does with its --jq.
func TestTheAutoMergeMergesTheWayTheRepositoryAllows(t *testing.T) {
	bash := needBash(t)
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq is not available")
	}
	script := stepScript(t, "Merge when the checks pass")
	fake := `#!/bin/sh
echo "$*" >> "$LOG"
if [ "$1 $2" = "repo view" ]; then
  while [ $# -gt 0 ]; do
    if [ "$1" = "--jq" ]; then expr="$2"; fi
    shift
  done
  printf '%s' "$REPO_JSON" | "` + filepath.ToSlash(jq) + `" -r "$expr" | tr -d '\r'  # gh ends lines with LF everywhere
fi
`
	cases := []struct{ name, repo, want string }{
		{"squash allowed", `{"squashMergeAllowed":true,"rebaseMergeAllowed":true,"mergeCommitAllowed":true}`, "pr merge --auto --squash https://github.com/o/r/pull/7"},
		{"only rebase", `{"squashMergeAllowed":false,"rebaseMergeAllowed":true,"mergeCommitAllowed":true}`, "pr merge --auto --rebase https://github.com/o/r/pull/7"},
		{"only merge commits", `{"squashMergeAllowed":false,"rebaseMergeAllowed":false,"mergeCommitAllowed":true}`, "pr merge --auto --merge https://github.com/o/r/pull/7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}
			log := filepath.Join(dir, "log")
			cmd := exec.Command(bash, "-c", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"LOG="+log, "REPO_JSON="+c.repo, "PR_URL=https://github.com/o/r/pull/7", "GH_TOKEN=x")
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, b)
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) != 2 || !strings.HasPrefix(lines[0], "repo view --json") || lines[1] != c.want {
				t.Errorf("gh was asked\n%s\nwant the question about the repository and then %q", data, c.want)
			}
		})
	}
	// Whatever gh says, the pull request is only ever the one that the event names.
	if !strings.Contains(script, `"$PR_URL"`) {
		t.Error("the pull request is not passed as the quoted PR_URL")
	}
}
