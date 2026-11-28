package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The weekly workflow is the only user of this tool, and it cannot run anywhere but on GitHub. What can be checked here is that
// the commands that it gives to the tool are ones that the tool runs, and that the outputs that it reads are ones that the tool
// writes.

const workflowFile = "../../.github/workflows/go-toolchain.yml"

func readWorkflow(t *testing.T) (text string, scripts []string) {
	t.Helper()
	data, err := os.ReadFile(workflowFile)
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Jobs map[string]struct {
			Steps []struct {
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &w); err != nil {
		t.Fatal(err)
	}
	for _, j := range w.Jobs {
		for _, s := range j.Steps {
			if s.Run != "" {
				scripts = append(scripts, s.Run)
			}
		}
	}
	return string(data), scripts
}

var toolCommand = regexp.MustCompile(`go run \./tools/gotoolchain ([a-z]+)([^>|;&\n]*)`)

func TestTheWorkflowGivesTheToolCommandsThatItRuns(t *testing.T) {
	_, scripts := readWorkflow(t)
	// Read before the test moves to the folder of a checkout.
	list := readTestdata(t, "releases.json")
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, script := range scripts {
		for _, m := range toolCommand.FindAllStringSubmatch(script, -1) {
			found = append(found, m[1])
			// Run the command as the workflow gives it: in a checkout (here a copy of the real go.mod), with the output file of a step.
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), mod, 0o644); err != nil {
				t.Fatal(err)
			}
			t.Chdir(dir)
			args := strings.Fields(strings.ReplaceAll(m[1]+m[2], `"$GITHUB_OUTPUT"`, filepath.Join(dir, "github-output")))
			var out, errb strings.Builder
			d := deps{
				fetch: func(string) ([]byte, error) { return list, nil },
				write: func(path string, data []byte) error { return os.WriteFile(path, data, 0o644) },
			}
			if code := run(args, d, &out, &errb); code != 0 {
				t.Errorf("go run ./tools/gotoolchain %s%s: exit %d: %s", m[1], m[2], code, errb.String())
			}
		}
	}
	sort.Strings(found)
	if strings.Join(found, " ") != "bump check" {
		t.Errorf("the workflow runs the commands %v of the tool, and should run check and bump", found)
	}
}

var outputUsed = regexp.MustCompile(`steps\.state\.outputs\.([a-z-]+)`)

func TestTheWorkflowReadsOnlyOutputsThatTheToolWrites(t *testing.T) {
	text, _ := readWorkflow(t)
	out := filepath.Join(t.TempDir(), "output")
	if err := appendOutput(out, state{Current: "go1.26.0", Latest: "go1.26.5", Series: "go1.26", Newest: "go1.27.2", NewSeries: "go1.27"}); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(written)), "\n") {
		name, _, _ := strings.Cut(line, "=")
		have[name] = true
	}
	read := 0
	for _, m := range outputUsed.FindAllStringSubmatch(text, -1) {
		read++
		if !have[m[1]] {
			t.Errorf("the workflow reads the output %q, which the tool does not write (it writes %v)", m[1], keys(have))
		}
	}
	if read == 0 {
		t.Error("the workflow reads no output of the tool")
	}
}

func keys(m map[string]bool) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
