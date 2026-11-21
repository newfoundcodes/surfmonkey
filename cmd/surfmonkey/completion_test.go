package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// shellPath returns the path of a shell, or skips the test when the machine
// has none (the scripts are only checked against shells that are installed).
func shellPath(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the completion scripts are for Unix shells")
	}
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed", name)
	}
	return p
}

// writeScript writes the completion script of a shell into a new directory
// and returns its path.
func writeScript(t *testing.T, shell string) string {
	t.Helper()
	script, err := completionScript(shell)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "surfmonkey."+shell)
	if err := os.WriteFile(path, script, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// runShell runs a command in dir and returns its standard output.
func runShell(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("%s printed on standard error: %s", name, stderr.String())
	}
	return stdout.String()
}

func TestCompletionScriptsAreDeterministic(t *testing.T) {
	for _, shell := range completionShells {
		a, err := completionScript(shell)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := completionScript(shell)
		if !bytes.Equal(a, b) {
			t.Errorf("%s: two renderings differ", shell)
		}
		if len(a) == 0 || !bytes.HasSuffix(a, []byte("\n")) {
			t.Errorf("%s: the script is empty or does not end with a newline", shell)
		}
	}
}

func TestCompletionScriptRejectsUnknownShell(t *testing.T) {
	if _, err := completionScript("powershell"); err == nil || !strings.Contains(err.Error(), "bash, zsh or fish") {
		t.Fatalf("want an error naming the shells, got %v", err)
	}
}

// TestCompletionScriptsMentionTheTable checks the scripts carry what the table
// declares, without a shell: every command, subcommand, alias and enum value.
func TestCompletionScriptsMentionTheTable(t *testing.T) {
	for _, shell := range completionShells {
		script, err := completionScript(shell)
		if err != nil {
			t.Fatal(err)
		}
		text := string(script)
		for _, c := range cli {
			for _, name := range append([]string{c.Name}, dashless(c.Aliases)...) {
				if !strings.Contains(text, name) {
					t.Errorf("%s: %q is missing", shell, name)
				}
			}
			for _, s := range c.Subs {
				for _, name := range append([]string{s.Name}, s.Aliases...) {
					if !strings.Contains(text, name) {
						t.Errorf("%s: %s %q is missing", shell, c.Name, name)
					}
				}
			}
			for _, f := range c.everyFlag(nil) {
				if !strings.Contains(text, f.Name) {
					t.Errorf("%s: flag %q of %s is missing", shell, f.Name, c.Name)
				}
				for _, v := range f.Values {
					if !strings.Contains(text, v) {
						t.Errorf("%s: value %q of --%s is missing", shell, v, f.Name)
					}
				}
			}
		}
		for _, f := range configCompFlags() {
			if !strings.Contains(text, f.Name) {
				t.Errorf("%s: setting flag --%s is missing", shell, f.Name)
			}
		}
		if strings.Contains(text, "powershell") {
			t.Errorf("%s: the script mentions a shell it does not support", shell)
		}
	}
}

func TestCompletionScriptsParse(t *testing.T) {
	cases := []struct {
		shell string
		args  []string
	}{
		{"bash", []string{"-n"}},
		{"zsh", []string{"-n"}},
		{"fish", []string{"--no-execute"}},
	}
	for _, tc := range cases {
		t.Run(tc.shell, func(t *testing.T) {
			path := shellPath(t, tc.shell)
			script := writeScript(t, tc.shell)
			out, err := exec.Command(path, append(tc.args, script)...).CombinedOutput()
			if err != nil {
				t.Fatalf("%s rejects its script: %v\n%s", tc.shell, err, out)
			}
		})
	}
}

func TestZshScriptShape(t *testing.T) {
	script, err := completionScript("zsh")
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	if !strings.HasPrefix(text, "#compdef surfmonkey\n") {
		t.Fatalf("the first line must be the #compdef header, got %q", strings.SplitN(text, "\n", 2)[0])
	}
	for _, want := range []string{"_arguments", "_describe"} {
		if !strings.Contains(text, want) {
			t.Errorf("the zsh script does not use %s", want)
		}
	}
}

// completionCase is one completion request: the command line up to the word
// under the cursor (the last word, possibly empty).
type completionCase struct {
	name  string
	words []string
	exact []string // when set, the offers are exactly these
	has   []string // offered
	lacks []string // not offered

	// fish completes --flag=value as one word, so it offers the whole word.
	fishExact []string
}

// offerSet turns the lines a shell printed into a set.
func offerSet(out string) map[string]bool {
	set := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if line, _, _ = strings.Cut(line, "\t"); line != "" {
			set[line] = true
		}
	}
	return set
}

func sortedSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (tc completionCase) check(t *testing.T, got map[string]bool) {
	t.Helper()
	if tc.exact != nil {
		want := append([]string(nil), tc.exact...)
		sort.Strings(want)
		if g := sortedSet(got); strings.Join(g, " ") != strings.Join(want, " ") {
			t.Errorf("offered %v, want exactly %v", g, want)
		}
	}
	for _, w := range tc.has {
		if !got[w] {
			t.Errorf("%q is not offered; got %v", w, sortedSet(got))
		}
	}
	for _, w := range tc.lacks {
		if got[w] {
			t.Errorf("%q must not be offered", w)
		}
	}
}

func commandNameList() []string {
	names := make([]string, 0, len(cli))
	for _, c := range cli {
		names = append(names, c.Name)
	}
	return names
}

// completionCases are the requests every shell must answer the same way.
func completionCases() []completionCase {
	return []completionCase{
		{name: "commands", words: []string{"surfmonkey", ""}, exact: commandNameList()},
		{name: "command prefix", words: []string{"surfmonkey", "ses"}, exact: []string{"sessions"}},
		{name: "subcommands", words: []string{"surfmonkey", "sessions", ""}, exact: []string{"list", "kill"}},
		{name: "config subcommands", words: []string{"surfmonkey", "config", ""}, exact: []string{"init", "show", "validate", "env", "profiles", "schema"}},
		{name: "profiles", words: []string{"surfmonkey", "serve", "--profile", ""}, exact: []string{"development", "production"}},
		{name: "profile prefix after an equals sign", words: []string{"surfmonkey", "config", "show", "--profile", "=", "pro"}, exact: []string{"production"}, fishExact: []string{"--profile=production"}},
		{name: "profile flag is offered with the command's own", words: []string{"surfmonkey", "doctor", "--pro"}, has: []string{"--profile"}},
		{name: "alias reaches the subcommands of the command", words: []string{"surfmonkey", "pprof", ""}, has: []string{"cpu", "heap", "goroutine"}},
		{name: "flags of a subcommand", words: []string{"surfmonkey", "sessions", "kill", "--"}, has: []string{"--all", "--yes", "--url", "--key", "--timeout", "--insecure", "--json"}, lacks: []string{"--wait", "--status"}},
		{name: "alias of a subcommand", words: []string{"surfmonkey", "sessions", "rm", "--"}, has: []string{"--all", "--yes", "--url"}},
		{name: "flag prefix", words: []string{"surfmonkey", "sessions", "kill", "--al"}, exact: []string{"--all"}},
		{name: "flags of another command", words: []string{"surfmonkey", "jobs", "ls", "--st"}, exact: []string{"--status"}},
		{name: "key creation flags", words: []string{"surfmonkey", "keys", "create", "reporting", "--"}, has: []string{"--scopes", "--hosts", "--tenant", "--expires-in", "--quiet"}, lacks: []string{"--no-expiry"}},
		{name: "key update flags", words: []string{"surfmonkey", "keys", "update", "abc", "--"}, has: []string{"--no-expiry", "--scopes"}, lacks: []string{"--tenant"}},
		{name: "enum after a flag", words: []string{"surfmonkey", "shot", "https://example.com", "--format", ""}, exact: []string{"png", "jpeg", "webp"}},
		{name: "enum after a flag in a pdf", words: []string{"surfmonkey", "pdf", "https://example.com", "--wait", ""}, exact: []string{"load", "domcontentloaded", "networkidle"}},
		{name: "enum with an equals sign", words: []string{"surfmonkey", "shot", "https://example.com", "--wait", "=", "lo"}, exact: []string{"load"}, fishExact: []string{"--wait=load"}},
		{name: "enum of a setting", words: []string{"surfmonkey", "--logging.level", ""}, exact: []string{"debug", "info", "warn", "error"}},
		{name: "enum of a proxy flag", words: []string{"surfmonkey", "proxy", "--log-level", ""}, exact: []string{"debug", "info", "warn", "error"}},
		{name: "shells", words: []string{"surfmonkey", "completion", ""}, exact: []string{"bash", "zsh", "fish"}},
		{name: "top level flags", words: []string{"surfmonkey", "--"}, has: []string{"--config", "--help", "--version"}},
		{name: "settings are offered once typed", words: []string{"surfmonkey", "--lo"}, has: []string{"--logging.level", "--logging.format"}, lacks: []string{"--server.port"}},
		{name: "settings of a command that reads the configuration", words: []string{"surfmonkey", "serve", "--server.po"}, has: []string{"--server.port"}},
		{name: "no settings for a command that does not read the configuration", words: []string{"surfmonkey", "proxy", "--server.po"}, lacks: []string{"--server.port"}},
		{name: "a command that reads no configuration has its own flags", words: []string{"surfmonkey", "proxy", "--"}, has: []string{"--listen", "--node", "--health-interval"}, lacks: []string{"--config", "--server.port"}},
	}
}

func TestBashCompletion(t *testing.T) {
	bash := shellPath(t, "bash")
	script := writeScript(t, "bash")
	// The harness fills the variables bash fills when a completion runs,
	// calls the function and prints what it offers.
	const harness = `source "$1"; shift
COMP_WORDS=("$@"); COMP_CWORD=$(( $# - 1 )); COMPREPLY=()
_surfmonkey
printf '%s\n' "${COMPREPLY[@]}"`
	for _, tc := range completionCases() {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--norc", "--noprofile", "-c", harness, "harness", script}, tc.words...)
			tc.check(t, offerSet(runShell(t, t.TempDir(), bash, args...)))
		})
	}
}

func TestBashCompletionOfPaths(t *testing.T) {
	bash := shellPath(t, "bash")
	script := writeScript(t, "bash")
	dir := t.TempDir()
	for _, d := range []string{"alpha", "beta"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	const harness = `source "$1"; shift
COMP_WORDS=("$@"); COMP_CWORD=$(( $# - 1 )); COMPREPLY=()
_surfmonkey
printf '%s\n' "${COMPREPLY[@]}"`
	run := func(words ...string) map[string]bool {
		args := append([]string{"--norc", "--noprofile", "-c", harness, "harness", script, "surfmonkey"}, words...)
		return offerSet(runShell(t, dir, bash, args...))
	}
	cases := []completionCase{
		{name: "a file flag offers files", has: []string{"settings.yaml"}},
		{name: "a directory setting offers only directories", has: []string{"alpha", "beta"}, lacks: []string{"settings.yaml"}},
		{name: "a directory prefix", exact: []string{"alpha"}},
	}
	cases[0].check(t, run("--config", "set"))
	cases[1].check(t, run("config", "show", "--browser.bundle-dir", ""))
	cases[2].check(t, run("config", "show", "--browser.bundle-dir", "al"))
}

func TestFishCompletion(t *testing.T) {
	fish := shellPath(t, "fish")
	script := writeScript(t, "fish")
	for _, tc := range completionCases() {
		t.Run(tc.name, func(t *testing.T) {
			// fish completes the command line as one string: a trailing
			// space starts a new word.
			line := strings.Join(tc.words, " ")
			if tc.words[len(tc.words)-1] == "" {
				line = strings.Join(tc.words[:len(tc.words)-1], " ") + " "
			}
			// The bash words array writes "--wait = lo" for "--wait=lo".
			line = strings.Replace(line, " = ", "=", 1)
			args := []string{"--no-config", "-c", `source $argv[1]; complete -C $argv[2]`, script, line}
			if tc.fishExact != nil {
				tc.exact = tc.fishExact
			}
			tc.check(t, offerSet(runShell(t, t.TempDir(), fish, args...)))
		})
	}
}

func TestFishCompletionDescribes(t *testing.T) {
	fish := shellPath(t, "fish")
	script := writeScript(t, "fish")
	out := runShell(t, t.TempDir(), fish, "--no-config", "-c", `source $argv[1]; complete -C $argv[2]`, script, "surfmonkey sessions ")
	for _, want := range []string{"list\tList open sessions", "kill\tClose sessions"} {
		if !strings.Contains(out, want) {
			t.Errorf("fish output lacks %q:\n%s", want, out)
		}
	}
}

func TestCheckFlagKindsRejectsAFlagThatIsBothASwitchAndValued(t *testing.T) {
	nodes := []*compNode{
		{Name: "one", Flags: []compFlag{{Name: "x"}}},
		{Name: "two", Subs: []*compNode{{Name: "sub", Flags: []compFlag{{Name: "x", Valued: true}}}}},
	}
	if err := checkFlagKinds(nodes, nil); err == nil || !strings.Contains(err.Error(), "--x") {
		t.Fatalf("want an error naming --x, got %v", err)
	}
	if err := checkFlagKinds(completionModel(), configCompFlags()); err != nil {
		t.Fatalf("the real table has a flag that is a switch and valued: %v", err)
	}
}

func TestShortDoc(t *testing.T) {
	cases := map[string]string{
		"One sentence.":                          "One sentence",
		"First sentence. Second sentence.":       "First sentence",
		"  spaced\n  across   lines. And more. ": "spaced across lines",
		"":                                       "",
		"No period at all":                       "No period at all",
		"Keeps a decimal like 1.5 inside. Cuts the rest.": "Keeps a decimal like 1.5 inside",
	}
	for in, want := range cases {
		if got := shortDoc(in); got != want {
			t.Errorf("shortDoc(%q) = %q, want %q", in, got, want)
		}
	}
	long := shortDoc(strings.Repeat("word ", 30))
	if len(long) > 80 || !strings.HasSuffix(long, "...") {
		t.Errorf("a long description is cut at a word and ends with an ellipsis, got %q", long)
	}
}

func TestCompletionCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := cmdCompletion([]string{"bash"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "_surfmonkey") {
		t.Fatalf("completion bash: exit %d, stderr %q", code, errBuf.String())
	}
	for _, args := range [][]string{nil, {"powershell"}, {"bash", "zsh"}} {
		out.Reset()
		errBuf.Reset()
		if code := cmdCompletion(args, &out, &errBuf); code != 2 {
			t.Errorf("completion %v: exit %d, want 2", args, code)
		}
		if !strings.Contains(errBuf.String(), "completion") {
			t.Errorf("completion %v: the error does not say what to do: %q", args, errBuf.String())
		}
	}
	target := filepath.Join(t.TempDir(), "out.fish")
	out.Reset()
	if code := cmdCompletion([]string{"fish", "-o", target}, &out, &errBuf); code != 0 {
		t.Fatalf("completion fish -o: exit %d", code)
	}
	written, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := completionScript("fish")
	if !bytes.Equal(written, want) {
		t.Error("the file written by -o differs from the script")
	}
	out.Reset()
	if code := cmdCompletion([]string{"-h"}, &out, &errBuf); code != 0 {
		t.Errorf("completion -h: exit %d, want 0", code)
	}
}
