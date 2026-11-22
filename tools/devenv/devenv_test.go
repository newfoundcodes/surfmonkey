package devenv_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// repo is the root of the repository; the tests run in tools/devenv.
func repo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatalf("the repository is not two folders up from the test: %v", err)
	}
	return dir
}

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// stripComments turns JSON with comments, which is what VS Code and the dev containers CLI read,
// into JSON. A comment becomes spaces, so that an error still points at the right place, and
// whatever is inside a string is left alone ("https://example.com" has two slashes in it).
func stripComments(src string) string {
	var out strings.Builder
	inString := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case inString:
			out.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				out.WriteByte(src[i])
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				out.WriteByte(' ')
				i++
			}
			i-- // the line break is written by the next round
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return src // not terminated: let the JSON decoder say where it breaks
			}
			stop := i + 2 + end + 2
			for ; i < stop; i++ {
				if src[i] == '\n' {
					out.WriteByte('\n')
				} else {
					out.WriteByte(' ')
				}
			}
			i-- // the loop moves on by one
		default:
			out.WriteByte(c)
		}
	}
	return out.String()
}

func TestStripComments(t *testing.T) {
	cases := map[string]string{
		`{"a": 1} // trailing`:                `{"a": 1}`,
		"{\n// one\n\"a\": 1\n}":              "{\n      \n\"a\": 1\n}",
		`{"url": "https://example.com/a"}`:    `{"url": "https://example.com/a"}`,
		`{"a": "/* not a comment */"}`:        `{"a": "/* not a comment */"}`,
		`{"a": /* inline */ 1}`:               `{"a":              1}`,
		`{"a": "quote \" // still a string"}`: `{"a": "quote \" // still a string"}`,
	}
	for in, want := range cases {
		got := stripComments(in)
		if strings.TrimRight(got, " ") != strings.TrimRight(want, " ") {
			t.Errorf("stripComments(%q) = %q, want %q", in, got, want)
		}
		var v any
		if err := json.Unmarshal([]byte(got), &v); err != nil {
			t.Errorf("stripComments(%q) is not JSON: %v", in, err)
		}
	}
}

func decode(t *testing.T, rel string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(stripComments(read(t, rel))), v); err != nil {
		t.Fatalf("%s is not JSON with comments (trailing commas are not accepted by this test): %v", rel, err)
	}
}

var (
	ruleLine = regexp.MustCompile(`(?m)^([a-zA-Z0-9][a-zA-Z0-9_.-]*):(?:[^=]|$)`)
	helpLine = regexp.MustCompile(`(?m)^## ([a-zA-Z0-9][a-zA-Z0-9_.-]*):`)
	// targetWord is what a make target looks like on a command line, as opposed to a variable
	// assignment, an option or a shell operator.
	targetWord = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// makeTargets are the targets of the Makefile: the ones with a rule and the ones that make help lists.
func makeTargets(t *testing.T) map[string]bool {
	t.Helper()
	text := read(t, "Makefile")
	targets := map[string]bool{}
	for _, m := range ruleLine.FindAllStringSubmatch(text, -1) {
		targets[m[1]] = true
	}
	for _, m := range helpLine.FindAllStringSubmatch(text, -1) {
		targets[m[1]] = true
	}
	for _, name := range []string{"help", "setup", "build", "test", "lint"} {
		if !targets[name] {
			t.Fatalf("the Makefile has no target %q, so this test does not read it right (found %d targets)", name, len(targets))
		}
	}
	return targets
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestSharedEditorFilesAreJSONWithComments(t *testing.T) {
	for _, rel := range []string{
		".vscode/extensions.json", ".vscode/launch.json", ".vscode/settings.json",
		".vscode/tasks.json", ".devcontainer/devcontainer.json",
	} {
		var v map[string]any
		decode(t, rel, &v)
		if len(v) == 0 {
			t.Errorf("%s is empty", rel)
		}
	}
}

func TestGitignoreKeepsTheSharedEditorFiles(t *testing.T) {
	ignore := read(t, ".gitignore")
	lines := map[string]bool{}
	for _, l := range strings.Split(ignore, "\n") {
		lines[strings.TrimSpace(l)] = true
	}
	if !lines[".vscode/*"] {
		t.Error(".gitignore does not ignore .vscode/* (an editor writes its own state there)")
	}
	for _, name := range []string{"extensions", "launch", "settings", "tasks"} {
		if !lines["!.vscode/"+name+".json"] {
			t.Errorf(".gitignore does not keep .vscode/%s.json, which the repository shares", name)
		}
	}
}

type task struct {
	Label   string          `json:"label"`
	Command string          `json:"command"`
	Group   json.RawMessage `json:"group"`
}

// group is the kind of a task (build, test) and whether it is the default of that kind.
func (k task) group() (kind string, isDefault bool) {
	var s string
	if json.Unmarshal(k.Group, &s) == nil && s != "" {
		return s, false
	}
	var g struct {
		Kind      string `json:"kind"`
		IsDefault bool   `json:"isDefault"`
	}
	if json.Unmarshal(k.Group, &g) == nil {
		return g.Kind, g.IsDefault
	}
	return "", false
}

func TestEditorTasksAreMakeTargets(t *testing.T) {
	var file struct {
		Tasks []task `json:"tasks"`
	}
	decode(t, ".vscode/tasks.json", &file)
	if len(file.Tasks) == 0 {
		t.Fatal(".vscode/tasks.json has no tasks")
	}
	targets := makeTargets(t)
	labels := map[string]bool{}
	defaults := map[string]int{}
	for _, k := range file.Tasks {
		if k.Label == "" {
			t.Errorf("a task has no label: %+v", k)
		}
		if labels[k.Label] {
			t.Errorf("two tasks are called %q", k.Label)
		}
		labels[k.Label] = true
		words := strings.Fields(k.Command)
		if len(words) < 2 || words[0] != "make" {
			t.Errorf("task %q runs %q: every task is a make target, so that the editor and the terminal do the same", k.Label, k.Command)
			continue
		}
		for _, w := range words[1:] {
			if !targetWord.MatchString(w) || !targets[w] {
				t.Errorf("task %q runs make %s, and the Makefile has no target %q", k.Label, w, w)
			}
		}
		if kind, def := k.group(); def {
			defaults[kind]++
		}
	}
	for _, kind := range []string{"build", "test"} {
		if defaults[kind] != 1 {
			t.Errorf("%d tasks are the default %s task, want exactly one", defaults[kind], kind)
		}
	}
	for kind, n := range defaults {
		if n > 1 {
			t.Errorf("%d tasks are the default %s task", n, kind)
		}
	}
}

func TestLaunchConfigurationsStartTheCommand(t *testing.T) {
	var file struct {
		Configurations []struct {
			Name    string   `json:"name"`
			Request string   `json:"request"`
			Mode    string   `json:"mode"`
			Program string   `json:"program"`
			Args    []string `json:"args"`
		} `json:"configurations"`
	}
	decode(t, ".vscode/launch.json", &file)
	if len(file.Configurations) == 0 {
		t.Fatal(".vscode/launch.json has no configurations")
	}
	commands := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s+Name:\s+"([a-z][a-z-]*)",`).FindAllStringSubmatch(read(t, "cmd/surfmonkey/commands_table.go"), -1) {
		commands[m[1]] = true
	}
	if !commands["serve"] || !commands["mcp"] {
		t.Fatalf("the command table was not read right: found %v", keys(commands))
	}
	for _, c := range file.Configurations {
		if c.Request != "launch" || c.Program == "" {
			t.Errorf("configuration %q: want a launch with a program", c.Name)
			continue
		}
		rel, ok := strings.CutPrefix(c.Program, "${workspaceFolder}/")
		if !ok {
			continue // ${fileDirname}: the folder of the open file
		}
		dir := filepath.Join(repo(t), filepath.FromSlash(rel))
		if goFiles, _ := filepath.Glob(filepath.Join(dir, "*.go")); len(goFiles) == 0 {
			t.Errorf("configuration %q: %s has no Go files", c.Name, rel)
		}
		if rel == "cmd/surfmonkey" && len(c.Args) > 0 && !commands[c.Args[0]] {
			t.Errorf("configuration %q starts the command %q, which is not in cmd/surfmonkey/commands_table.go", c.Name, c.Args[0])
		}
	}
}

func TestDevContainerFollowsTheRepository(t *testing.T) {
	var dc struct {
		PostCreateCommand string `json:"postCreateCommand"`
		Features          map[string]struct {
			Version string `json:"version"`
		} `json:"features"`
		ForwardPorts   []int             `json:"forwardPorts"`
		ContainerEnv   map[string]string `json:"containerEnv"`
		Customizations struct {
			VSCode struct {
				Extensions []string `json:"extensions"`
			} `json:"vscode"`
		} `json:"customizations"`
	}
	decode(t, ".devcontainer/devcontainer.json", &dc)

	t.Run("setup runs when the container is created", func(t *testing.T) {
		if dc.PostCreateCommand != "make setup" {
			t.Errorf("postCreateCommand is %q, want make setup (the one command that prepares a checkout)", dc.PostCreateCommand)
		}
		if !makeTargets(t)["setup"] {
			t.Error("the Makefile has no setup target")
		}
	})

	t.Run("the extensions are the recommended ones", func(t *testing.T) {
		var rec struct {
			Recommendations []string `json:"recommendations"`
		}
		decode(t, ".vscode/extensions.json", &rec)
		a, b := append([]string(nil), dc.Customizations.VSCode.Extensions...), append([]string(nil), rec.Recommendations...)
		sort.Strings(a)
		sort.Strings(b)
		if strings.Join(a, ",") != strings.Join(b, ",") {
			t.Errorf("the dev container installs %v, .vscode/extensions.json recommends %v: keep the two lists the same", a, b)
		}
		if len(a) == 0 {
			t.Error("no extensions")
		}
	})

	t.Run("Go is the version of go.mod", func(t *testing.T) {
		mod := regexp.MustCompile(`(?m)^go (\d+\.\d+)`).FindStringSubmatch(read(t, "go.mod"))
		image := regexp.MustCompile(`(?m)^ARG GO_VARIANT=(\d+\.\d+)-`).FindStringSubmatch(read(t, ".devcontainer/Dockerfile"))
		if mod == nil || image == nil {
			t.Fatalf("could not read the Go version of go.mod (%v) or of the Dockerfile (%v)", mod, image)
		}
		if mod[1] != image[1] {
			t.Errorf("go.mod needs Go %s and .devcontainer/Dockerfile (GO_VARIANT) installs %s: the container must build what CI builds", mod[1], image[1])
		}
		if !strings.Contains(read(t, ".devcontainer/Dockerfile"), "FROM mcr.microsoft.com/devcontainers/go:${GO_VARIANT}") {
			t.Error("the Dockerfile does not start from the Go image of GO_VARIANT")
		}
	})

	t.Run("Node.js is the version of the workflows", func(t *testing.T) {
		feature, ok := dc.Features["ghcr.io/devcontainers/features/node:1"]
		if !ok || feature.Version == "" {
			t.Fatalf("the Node.js feature is missing: %v", dc.Features)
		}
		files, _ := filepath.Glob(filepath.Join(repo(t), ".github", "workflows", "*.yml"))
		pattern := regexp.MustCompile(`(?m)^\s*node-version:\s*"?(\d+)"?\s*$`)
		seen := 0
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range pattern.FindAllStringSubmatch(string(b), -1) {
				seen++
				if m[1] != feature.Version {
					t.Errorf("%s uses Node.js %s, the dev container %s", filepath.Base(f), m[1], feature.Version)
				}
			}
		}
		if seen == 0 {
			t.Error("no workflow sets node-version, so this test reads them wrong")
		}
	})

	t.Run("the server port is forwarded", func(t *testing.T) {
		port := config.Default().Server.Port
		for _, p := range dc.ForwardPorts {
			if p == port {
				return
			}
		}
		t.Errorf("forwardPorts is %v and the server listens on %d by default", dc.ForwardPorts, port)
	})

	t.Run("the variables are settings that exist", func(t *testing.T) {
		env := map[string]bool{}
		for _, f := range config.Fields(config.Default()) {
			env[f.Env] = true
		}
		for name, value := range dc.ContainerEnv {
			if value == "" {
				t.Errorf("containerEnv sets %s to nothing", name)
			}
			if strings.HasPrefix(name, "SURFMONKEY_") && !env[name] {
				t.Errorf("containerEnv sets %s, which is no setting of the server (surfmonkey config env lists them)", name)
			}
		}
		if dc.ContainerEnv["SLIM"] == "" || !strings.Contains(read(t, "Makefile"), "$(if $(SLIM)") {
			t.Error("SLIM is how the container builds without the embedded browser, and the Makefile must still read it")
		}
	})
}

func TestHooksAreWired(t *testing.T) {
	var cfg struct {
		Repos []struct {
			Hooks []struct {
				ID     string   `yaml:"id"`
				Entry  string   `yaml:"entry"`
				Stages []string `yaml:"stages"`
			} `yaml:"hooks"`
		} `yaml:"repos"`
	}
	if err := yaml.Unmarshal([]byte(read(t, ".pre-commit-config.yaml")), &cfg); err != nil {
		t.Fatal(err)
	}
	script := read(t, "scripts/hooks/hooks.sh")
	covered := map[string]bool{}
	for _, repo := range cfg.Repos {
		for _, h := range repo.Hooks {
			rest, ok := strings.CutPrefix(h.Entry, "scripts/hooks/hooks.sh ")
			if !ok {
				t.Errorf("hook %s runs %q, not scripts/hooks/hooks.sh", h.ID, h.Entry)
				continue
			}
			sub := strings.Fields(rest)[0]
			covered[sub] = true
			if !strings.Contains(script, "  "+sub+") ") {
				t.Errorf("hook %s runs hooks.sh %s, which the script does not handle", h.ID, sub)
			}
			if len(h.Stages) != 1 || h.Stages[0] != sub {
				t.Errorf("hook %s runs %s in the stages %v, want just %s", h.ID, sub, h.Stages, sub)
			}
		}
	}
	for _, sub := range []string{"pre-commit", "commit-msg", "pre-push"} {
		if !covered[sub] {
			t.Errorf(".pre-commit-config.yaml has no hook for %s", sub)
		}
		shim := read(t, "scripts/hooks/"+sub)
		if !strings.Contains(shim, "hooks.sh\" "+sub) {
			t.Errorf("the git hook scripts/hooks/%s does not hand over to hooks.sh %s", sub, sub)
		}
	}
	if runtime.GOOS == "windows" {
		return // there are no file modes to check
	}
	for _, rel := range []string{
		"scripts/hooks/hooks.sh", "scripts/hooks/install.sh", "scripts/hooks/test.sh",
		"scripts/hooks/pre-commit", "scripts/hooks/commit-msg", "scripts/hooks/pre-push",
	} {
		info, err := os.Stat(filepath.Join(repo(t), filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("%s is not executable (git runs hooks directly)", rel)
		}
	}
}

// The hook has to refuse what the commitlint workflow refuses, or it only gives a false comfort.
func TestHookAndCommitlintAgree(t *testing.T) {
	hook := read(t, "scripts/hooks/hooks.sh")
	lint := read(t, ".github/workflows/commitlint.yml")

	hookPattern := regexp.MustCompile(`(?m)^subject_pattern='([^']+)'`).FindStringSubmatch(hook)
	lintPattern := regexp.MustCompile(`grep -Eq '([^']+)'`).FindStringSubmatch(lint)
	if hookPattern == nil || lintPattern == nil {
		t.Fatalf("could not find the subject pattern in hooks.sh (%v) or in commitlint.yml (%v)", hookPattern, lintPattern)
	}
	if hookPattern[1] != lintPattern[1] {
		t.Errorf("the hook checks subjects against\n  %s\nand the commitlint workflow against\n  %s", hookPattern[1], lintPattern[1])
	}

	longest := regexp.MustCompile(`-gt (\d+) \]`)
	h, l := longest.FindStringSubmatch(hook), longest.FindStringSubmatch(lint)
	if h == nil || l == nil || h[1] != l[1] {
		t.Errorf("the longest subject is %v in hooks.sh and %v in commitlint.yml", h, l)
	}

	// The pattern itself: what CONTRIBUTING.md promises.
	re := regexp.MustCompile(hookPattern[1])
	for _, ok := range []string{"feat: add tap input endpoint", "fix(api): honour timeout", "ci!: drop the old runner"} {
		if !re.MatchString(ok) {
			t.Errorf("%q should be accepted", ok)
		}
	}
	for _, bad := range []string{"Add tap input", "feat:missing space", "feat: Capital", "wip: something", "feat(API): upper scope"} {
		if re.MatchString(bad) {
			t.Errorf("%q should be refused", bad)
		}
	}
}

// A workflow that runs `make something` runs nothing at all when something is renamed, and the
// job only fails when somebody notices.
func TestWorkflowsNameExistingMakeTargets(t *testing.T) {
	targets := makeTargets(t)
	files, err := filepath.Glob(filepath.Join(repo(t), ".github", "workflows", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	checked := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range strings.Split(string(b), "\n") {
			text := strings.TrimSpace(line)
			text = strings.TrimPrefix(text, "- ")
			text = strings.TrimPrefix(text, "run: ")
			if !strings.HasPrefix(text, "make ") {
				continue
			}
			for _, w := range strings.Fields(text)[1:] {
				if !targetWord.MatchString(w) {
					break // a variable, an option or a shell operator: the targets are done
				}
				checked++
				if !targets[w] {
					t.Errorf("%s:%d runs make %s, and the Makefile has no target %q", filepath.Base(f), n+1, w, w)
				}
			}
		}
	}
	if checked < 10 {
		t.Errorf("only %d make targets were found in the workflows, so this test reads them wrong", checked)
	}
}
