package main

import (
	"bytes"
	"flag"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// unknownSubRe matches the message of a subcommand the code does not handle.
var unknownSubRe = regexp.MustCompile(`: unknown (command|kind|shell) "`)

// configFlagNames are the flags the configuration generates, plus --config.
func configFlagNames() map[string]bool {
	names := map[string]bool{"config": true}
	for _, f := range config.Fields(config.Default()) {
		names[f.Flag] = true
	}
	return names
}

// resolve finds the command and subcommand a flag set is named after.
func resolve(name string) (*command, *subcommand) {
	cmdName, subName, _ := strings.Cut(name, " ")
	c := lookupCommand(cmdName)
	if c == nil || subName == "" {
		return c, nil
	}
	return c, c.lookupSub(subName)
}

func TestCommandTableIsConsistent(t *testing.T) {
	cfgFlags := configFlagNames()
	defaults := 0
	for _, c := range cli {
		if c.Default {
			defaults++
		}
		if c.Run == nil {
			t.Errorf("%s: no Run", c.Name)
		}
		if c.Summary == "" || strings.HasSuffix(c.Summary, ".") || strings.Contains(c.Summary, "\n") {
			t.Errorf("%s: the summary is one line without a final period: %q", c.Name, c.Summary)
		}
		subNames := map[string]string{}
		for _, s := range c.Subs {
			if s.Summary == "" || strings.HasSuffix(s.Summary, ".") || strings.Contains(s.Summary, "\n") {
				t.Errorf("%s %s: the summary is one line without a final period: %q", c.Name, s.Name, s.Summary)
			}
			for _, n := range append([]string{s.Name}, s.Aliases...) {
				if other, dup := subNames[n]; dup {
					t.Errorf("%s: %q names both %s and %s", c.Name, n, other, s.Name)
				}
				subNames[n] = s.Name
			}
		}
		// --config and --profile are declared for every command that reads
		// the configuration; any other configuration flag is a collision.
		shared := map[string]bool{}
		for _, d := range configFlagDefs {
			shared[d.Name] = true
		}
		nodes := []*subcommand{nil}
		nodes = append(nodes, c.Subs...)
		for _, s := range nodes {
			seen := map[string]bool{}
			for _, f := range c.everyFlag(s) {
				where := c.Name
				if s != nil {
					where += " " + s.Name
				}
				switch {
				case f.Name == "" || f.Doc == "":
					t.Errorf("%s: a flag without a name or documentation: %+v", where, f)
				case seen[f.Name]:
					t.Errorf("%s: --%s is declared twice", where, f.Name)
				case cfgFlags[f.Name] && !shared[f.Name]:
					t.Errorf("%s: --%s collides with a configuration flag", where, f.Name)
				case f.Kind == argEnum && len(f.Values) == 0:
					t.Errorf("%s: --%s lists no values", where, f.Name)
				case !f.takesValue() && (f.Kind != argAny || f.Default != "" || f.Repeat):
					t.Errorf("%s: --%s is a switch with a value's properties", where, f.Name)
				}
				seen[f.Name] = true
			}
		}
	}
	if defaults != 1 {
		t.Errorf("%d default commands, want 1", defaults)
	}
	// The bash script keeps one list of the flags that take a value, so a name
	// cannot be a switch in one place and take a value in another.
	if err := checkFlagKinds(completionModel(), configCompFlags()); err != nil {
		t.Error(err)
	}
}

// TestEveryCommandRegistersTheFlagsTheTableDeclares runs every command and
// subcommand with -h and compares the flags its flag set holds with the
// table: the code and the documentation cannot drift apart.
func TestEveryCommandRegistersTheFlagsTheTableDeclares(t *testing.T) {
	cfgFlags := configFlagNames()
	type captured struct {
		name string
		fs   *flag.FlagSet
	}
	var got []captured
	flagSetHook = func(name string, fs *flag.FlagSet) { got = append(got, captured{name, fs}) }
	t.Cleanup(func() { flagSetHook = nil })

	var probes [][]string
	for _, c := range cli {
		var operand []string
		if strings.HasPrefix(c.Args, "<url>") {
			operand = []string{"about:blank"}
		}
		// profile and completion take their subcommand as an operand.
		if c.Name == "profile" || c.Name == "completion" {
			probes = append(probes, []string{c.Name, c.Subs[0].Name, "-h"})
			continue
		}
		if len(c.Subs) == 0 {
			probes = append(probes, append(append([]string{c.Name}, operand...), "-h"))
		}
		for _, s := range c.Subs {
			probes = append(probes, []string{c.Name, s.Name, "-h"})
		}
	}
	for _, args := range probes {
		got = nil
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 {
			t.Errorf("%v: exit %d\n%s%s", args, code, stdout.String(), stderr.String())
			continue
		}
		if out := stdout.String() + stderr.String(); unknownSubRe.MatchString(out) {
			t.Errorf("%v: the table lists a subcommand the code does not handle:\n%s", args, out)
			continue
		}
		// A command that declares flags must have created a flag set.
		c := lookupCommand(args[0])
		var s *subcommand
		if len(args) == 3 && c.Name != "profile" && c.Name != "completion" {
			s = c.lookupSub(args[1])
		}
		declared := 0
		for _, f := range c.ownFlags(s) {
			if f.Name != "" {
				declared++
			}
		}
		if len(got) == 0 && declared > 0 {
			t.Errorf("%v: declares %d flags but created no flag set", args, declared)
		}
		for _, g := range got {
			c, s := resolve(g.name)
			want := map[string]bool{}
			for _, f := range c.everyFlag(s) {
				if !cfgFlags[f.Name] {
					want[f.Name] = true
				}
			}
			have := map[string]bool{}
			g.fs.VisitAll(func(f *flag.Flag) {
				if !cfgFlags[f.Name] {
					have[f.Name] = true
				}
			})
			if missing, extra := diffSets(want, have); len(missing)+len(extra) > 0 {
				t.Errorf("%q: declared but not registered %v; registered but not declared %v", g.name, missing, extra)
			}
			for _, name := range []string{"config", "profile"} {
				if has := g.fs.Lookup(name) != nil; has != c.configOf(s) {
					t.Errorf("%q: --%s registered = %v, declared = %v", g.name, name, has, c.configOf(s))
				}
			}
		}
	}
}

func diffSets(want, have map[string]bool) (missing, extra []string) {
	for n := range want {
		if !have[n] {
			missing = append(missing, n)
		}
	}
	for n := range have {
		if !want[n] {
			extra = append(extra, n)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

func TestBinderRejectsUndeclaredFlags(t *testing.T) {
	var stderr bytes.Buffer
	_, bind := newFlagSet("doctor", &stderr)
	for name, f := range map[string]func(){
		"no such flag":      func() { var v bool; bind.Bool(&v, "nonsense") },
		"switch with value": func() { var v string; bind.String(&v, "json") },
		"value as switch":   func() { var v bool; bind.Bool(&v, "config") },
		"flag of another":   func() { var v string; bind.String(&v, "node") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

func TestDispatchAndAliases(t *testing.T) {
	for _, c := range cli {
		for _, a := range append([]string{c.Name}, c.Aliases...) {
			if lookupCommand(a) != c {
				t.Errorf("%q does not find %s", a, c.Name)
			}
		}
	}
	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "embedded browser:") {
			t.Errorf("%v: exit %d %s%s", args, code, stdout.String(), stderr.String())
		}
	}
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Commands:") {
			t.Errorf("%v: exit %d %s%s", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestUnknownCommandsAreSuggested(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"sesions"}, &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), `unknown command "sesions"`) || !strings.Contains(stderr.String(), `Did you mean "sessions"?`) {
		t.Errorf("exit %d\n%s", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"xyzzy"}, &stdout, &stderr); code != 2 || strings.Contains(stderr.String(), "Did you mean") {
		t.Errorf("exit %d\n%s", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"help", "jbos"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), `Did you mean "jobs"?`) {
		t.Errorf("help of a typo: exit %d\n%s", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"help", "sessions", "nope"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "no subcommand") {
		t.Errorf("help of an unknown subcommand: exit %d\n%s", code, stderr.String())
	}
}

func TestHelpIsGeneratedFromTheTable(t *testing.T) {
	var top, errOut bytes.Buffer
	if code := run([]string{"help"}, &top, &errOut); code != 0 {
		t.Fatalf("help: exit %d", code)
	}
	for _, c := range cli {
		if !strings.Contains(top.String(), c.Name) || !strings.Contains(top.String(), c.Summary[:min(len(c.Summary), 12)]) {
			t.Errorf("the top level help does not list %s", c.Name)
		}
	}
	var out bytes.Buffer
	if code := run([]string{"help", "sessions", "kill"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	for _, want := range []string{
		"Usage: surfmonkey sessions kill ID... [flags]",
		"       surfmonkey sessions kill --all --yes [flags]",
		"--yes  Confirm --all",
		"--insecure",
		"Exit status:",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help of sessions kill lacks %q:\n%s", want, out.String())
		}
	}
	// A subcommand through its alias.
	out.Reset()
	if code := run([]string{"help", "jobs", "ls"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "surfmonkey jobs list") {
		t.Errorf("help of an alias: exit %d\n%s", code, out.String())
	}
	// Commands without flags do not print an empty section.
	out.Reset()
	_ = run([]string{"help", "version"}, &out, &errOut)
	if strings.Contains(out.String(), "Flags:") {
		t.Errorf("version has no flags:\n%s", out.String())
	}
}

func TestNearestAndEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"", "", 0}, {"abc", "abc", 0}, {"abc", "abd", 1}, {"sesions", "sessions", 1}, {"kitten", "sitting", 3}} {
		if got := editDistance(c.a, c.b); got != c.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
	if got := nearest("conf", []string{"config", "serve"}); got != "config" {
		t.Errorf("a prefix finds %q", got)
	}
	if got := nearest("zzzzzz", []string{"config", "serve"}); got != "" {
		t.Errorf("nothing is near, got %q", got)
	}
}

func TestWrapText(t *testing.T) {
	got := wrapText("one two three four five six", 10)
	want := []string{"one two", "three four", "five six"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("wrap = %q, want %q", got, want)
	}
	if got := wrapText("", 10); len(got) != 0 {
		t.Errorf("empty text wraps to %q", got)
	}
	if got := wrapText("unbreakable", 3); len(got) != 1 || got[0] != "unbreakable" {
		t.Errorf("a long word stays whole: %q", got)
	}
}
