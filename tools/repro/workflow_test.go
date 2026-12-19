package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/newfoundcodes/surfmonkey/tools/internal/platforms"
)

// The workflow is the main user of this tool and it cannot run anywhere but on GitHub. What can be checked here is that every
// command that it gives to the tool is one that the tool accepts and runs to the end, and that the files it keeps when builds
// differ are the files that the tool leaves.

const workflowFile = "../../.github/workflows/reproducible-build.yml"

type workflowFileContent struct {
	Jobs map[string]struct {
		Steps []struct {
			Name string            `yaml:"name"`
			Uses string            `yaml:"uses"`
			Run  string            `yaml:"run"`
			If   string            `yaml:"if"`
			With map[string]string `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func readWorkflow(t *testing.T) workflowFileContent {
	t.Helper()
	data, err := os.ReadFile(workflowFile)
	if err != nil {
		t.Fatal(err)
	}
	var w workflowFileContent
	if err := yaml.Unmarshal(data, &w); err != nil {
		t.Fatal(err)
	}
	return w
}

// toolCommand is a line of a script that runs the tool: the command and its arguments as they are written.
var toolCommand = regexp.MustCompile(`(?m)^\s*go run \./tools/repro ([a-z]+)([^\n]*)$`)

// workflowCommands are the commands of the tool in the scripts of the workflow, by job.
func workflowCommands(t *testing.T) map[string][][]string {
	t.Helper()
	found := map[string][][]string{}
	for id, job := range readWorkflow(t).Jobs {
		for _, s := range job.Steps {
			for _, m := range toolCommand.FindAllStringSubmatch(s.Run, -1) {
				found[id] = append(found[id], append([]string{m[1]}, strings.Fields(m[2])...))
			}
		}
	}
	return found
}

// expand gives the variables that the steps of a job have their values, and takes the quotes off the words.
func expand(args []string, vars map[string]string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		a = strings.Trim(a, `"`)
		a = os.Expand(a, func(name string) string { return vars[name] })
		out = append(out, a)
	}
	return out
}

func TestTheWorkflowRunsTheCommandsOfTheToolAsTheyAreWritten(t *testing.T) {
	commands := workflowCommands(t)

	// The jobs and what each of them runs, so that a command that the workflow loses or gains is noticed.
	want := map[string]string{
		"twice":   "check",
		"host":    "build",
		"same":    "compare",
		"bundled": "check",
	}
	for id, name := range want {
		if len(commands[id]) != 1 || commands[id][0][0] != name {
			t.Errorf("job %s runs %v, and should run one %s", id, commands[id], name)
		}
	}
	if len(commands) != len(want) {
		t.Errorf("the commands are in the jobs %v, and should be in %v", mapKeys(commands), mapKeys(want))
	}

	for _, id := range mapKeys(commands) {
		for _, cmd := range commands[id] {
			w := newWorld(t)
			temp := t.TempDir()
			summary := filepath.Join(temp, "summary.md")
			vars := map[string]string{"RUNNER_TEMP": temp, "GITHUB_STEP_SUMMARY": summary}
			args := expand(cmd, vars)

			if args[0] == "compare" {
				// What the jobs of the hosts upload, as the workflow downloads it: a folder of a report for each.
				for _, host := range []string{"linux/amd64", "darwin/arm64", "windows/amd64"} {
					r := sampleReport()
					r.Builder = host
					if err := writeReport(filepath.Join(temp, "reports", "build-"+strings.ReplaceAll(host, "/", "-")), r); err != nil {
						t.Fatal(err)
					}
				}
				t.Chdir(temp)
			} else {
				// The commands build in the checkout that they are in, which is the one that the test is running in.
				args = append(args, "-repo", w.repo)
			}

			a, out, errb := w.app()
			if code := a.run(expand(globbed(args), vars)); code != 0 {
				t.Errorf("job %s: go run ./tools/repro %s: exit %d\n%s\n%s", id, strings.Join(cmd, " "), code, out.String(), errb.String())
			}
			if args[0] == "build" {
				// The report is uploaded from the folder that the build was told to write it to.
				var uploaded string
				for _, step := range readWorkflow(t).Jobs[id].Steps {
					if strings.HasPrefix(step.Uses, "actions/upload-artifact@") {
						uploaded = strings.ReplaceAll(step.With["path"], "${{ runner.temp }}", temp)
					}
				}
				if _, err := os.Stat(filepath.FromSlash(uploaded)); uploaded == "" || err != nil {
					t.Errorf("job %s: go run ./tools/repro %s wrote no report where the step that uploads it looks (%q): %v", id, strings.Join(cmd, " "), uploaded, err)
				}
			} else if md, err := os.ReadFile(summary); err != nil || !strings.Contains(string(md), "### Reproducible build") {
				t.Errorf("job %s: go run ./tools/repro %s wrote no summary (%v)", id, strings.Join(cmd, " "), err)
			}
		}
	}
}

// globbed expands the words that the shell would: reports/*/report.json.
func globbed(args []string) []string {
	var out []string
	for _, a := range args {
		if strings.ContainsAny(a, "*?[") {
			if matches, err := filepath.Glob(a); err == nil && len(matches) > 0 {
				sort.Strings(matches)
				out = append(out, matches...)
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

func mapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestTheBundledJobBuildsWhatTheToolSaysIsBundled(t *testing.T) {
	var args []string
	for _, cmd := range workflowCommands(t)["bundled"] {
		args = cmd
	}
	joined := " " + strings.Join(args, " ") + " "
	if !strings.Contains(joined, " -bundled ") {
		t.Errorf("the job of the bundled build runs %q without -bundled", joined)
	}
	// The browser of the other platforms would be downloaded and embedded as well, and the check is of one binary.
	if !strings.Contains(joined, " -targets linux/amd64 ") {
		t.Errorf("the job of the bundled build runs %q, which does not build the Linux amd64 binary alone", joined)
	}
}

// A glob of the artifact upload, as upload-artifact reads it: * is a name or part of one, ** is any folders.
func globRegexp(t *testing.T, glob string) *regexp.Regexp {
	t.Helper()
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		switch {
		case strings.HasPrefix(glob[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i++
		case glob[i] == '*':
			b.WriteString("[^/]*")
		default:
			b.WriteString(regexp.QuoteMeta(string(glob[i])))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// releasePlatforms are the platforms that a release has installers for, which are what the tool builds when it is told no platform.
func releasePlatforms(t *testing.T) []string {
	t.Helper()
	l, err := platforms.Read(sourceTree)
	if err != nil {
		t.Fatal(err)
	}
	return l.Select("embedded").Strings()
}

func TestTheBuildsThatDifferAreKeptWhereTheWorkflowLooksForThem(t *testing.T) {
	temp := t.TempDir()
	keep := filepath.Join(temp, "repro")

	// Builds that differ, of every platform of a release.
	w := newWorld(t)
	w.binary = func(dir, target string) []byte { return []byte("binary of " + target + " built in " + dir) }
	a, _, _ := w.app()
	targets := releasePlatforms(t)
	err := a.check(checkOpts{buildOpts: buildOpts{repo: w.repo, script: defaultScript, targets: targets, env: nil}, keep: keep})
	if err == nil {
		t.Fatal("builds that differ passed")
	}

	var kept []string
	if err := filepath.WalkDir(keep, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(temp, path)
			kept = append(kept, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	binaries := make([]string, 0, len(variants)*len(targets))
	for _, v := range variants {
		for _, target := range targets {
			binaries = append(binaries, "repro/"+filepath.ToSlash(filepath.Join(v.path, binaryPath(target))))
		}
	}
	sort.Strings(binaries)

	text, err := os.ReadFile(workflowFile)
	if err != nil {
		t.Fatal(err)
	}
	uploads := regexp.MustCompile(`(?m)^\s*path: \$\{\{ runner\.temp \}\}/(repro/\S+)$`).FindAllStringSubmatch(string(text), -1)
	if len(uploads) != 2 {
		t.Fatalf("the workflow keeps builds that differ in %d steps and should in 2 (the build twice and the bundled one)", len(uploads))
	}
	for _, u := range uploads {
		re := globRegexp(t, u[1])
		var matched []string
		for _, k := range kept {
			if re.MatchString(k) {
				matched = append(matched, k)
			}
		}
		sort.Strings(matched)
		if strings.Join(matched, "\n") != strings.Join(binaries, "\n") {
			t.Errorf("the glob %s matches\n  %s\nand the builds that differ have the binaries\n  %s", u[1], strings.Join(matched, "\n  "), strings.Join(binaries, "\n  "))
		}
	}
}
