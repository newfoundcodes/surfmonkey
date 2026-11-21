package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// macroLine matches the roff requests and macros the generator writes. Any
// other line starting with a dot would be text that roff executes.
var macroLine = regexp.MustCompile(`^\.(TH|SH|SS|PP|TP|B|BR|I|RS|RE|nf|fi|br)( |$)`)

// escapeSequence matches every backslash sequence the generator writes.
var escapeSequence = regexp.MustCompile(`\\(e|&|-|f[BIR])`)

func TestManPagesCoverEveryCommand(t *testing.T) {
	pages := manPages()
	if len(pages) != len(cli)+1 {
		t.Fatalf("%d pages for %d commands", len(pages), len(cli))
	}
	if pages[0].File != "surfmonkey.1" {
		t.Fatalf("the first page is %q, want surfmonkey.1", pages[0].File)
	}
	seen := map[string]bool{}
	for i, c := range cli {
		want := "surfmonkey-" + c.Name + ".1"
		if pages[i+1].File != want {
			t.Errorf("page %d is %q, want %q", i+1, pages[i+1].File, want)
		}
		if seen[want] {
			t.Errorf("%s is generated twice", want)
		}
		seen[want] = true
	}
}

func TestManPagesAreStructured(t *testing.T) {
	for _, p := range manPages() {
		t.Run(p.File, func(t *testing.T) {
			lines := strings.Split(strings.TrimRight(p.Content, "\n"), "\n")
			if !strings.HasPrefix(lines[0], ".TH ") || !strings.Contains(lines[0], `"`+manDate+`"`) {
				t.Errorf("the first line is not a .TH header with the fixed date: %q", lines[0])
			}
			headings := map[string]int{}
			var order []string
			for _, l := range lines {
				if strings.HasPrefix(l, ".SH ") {
					h := strings.TrimPrefix(l, ".SH ")
					headings[h]++
					order = append(order, h)
				}
			}
			for h, n := range headings {
				if n > 1 {
					t.Errorf("the section %q appears %d times", h, n)
				}
			}
			for _, h := range []string{"NAME", "SYNOPSIS", "DESCRIPTION", "EXIT STATUS", "SEE ALSO"} {
				if headings[h] == 0 {
					t.Errorf("the section %s is missing", h)
				}
			}
			if len(order) < 5 || order[0] != "NAME" || order[1] != "SYNOPSIS" || order[2] != "DESCRIPTION" {
				t.Errorf("sections out of order: %v", order)
			}
			if order[len(order)-1] != "SEE ALSO" {
				t.Errorf("SEE ALSO is not last: %v", order)
			}
			if !strings.HasSuffix(p.Content, "\n") || strings.Contains(p.Content, "\r") {
				t.Error("a page ends with one newline and uses no carriage returns")
			}
		})
	}
}

func TestManPagesAreEscaped(t *testing.T) {
	for _, p := range manPages() {
		t.Run(p.File, func(t *testing.T) {
			for n, l := range strings.Split(p.Content, "\n") {
				if strings.HasPrefix(l, ".") && !macroLine.MatchString(l) {
					t.Errorf("line %d starts a request the generator does not write: %q", n+1, l)
				}
				if strings.HasPrefix(l, "'") {
					t.Errorf("line %d starts with a quote, which roff reads as a request: %q", n+1, l)
				}
				if rest := escapeSequence.ReplaceAllString(l, ""); strings.Contains(rest, `\`) {
					t.Errorf("line %d has an escape the generator does not write: %q", n+1, l)
				}
				if strings.HasSuffix(l, " ") {
					t.Errorf("line %d ends with a space: %q", n+1, l)
				}
			}
			// A flag is a run of minus signs, not hyphens: the text a reader
			// copies from the page must work in a shell.
			if m := regexp.MustCompile(`(^|[ (])--[a-z]`).FindString(strings.Join(nonMacroLines(p.Content), "\n")); m != "" {
				t.Errorf("a flag is written with a plain hyphen near %q", m)
			}
		})
	}
}

// nonMacroLines returns the lines of running text and literal blocks.
func nonMacroLines(page string) []string {
	var out []string
	for _, l := range strings.Split(page, "\n") {
		if !strings.HasPrefix(l, ".") {
			out = append(out, l)
		}
	}
	return out
}

// escapedFlag is how a flag appears in a page.
func escapedFlag(name string) string {
	label := "--" + name
	if len(name) == 1 {
		label = "-" + name
	}
	return strings.ReplaceAll(label, "-", `\-`)
}

func TestManPagesDocumentEveryFlagAndSubcommand(t *testing.T) {
	pages := manPages()
	for i, c := range cli {
		page := pages[i+1].Content
		for _, f := range c.everyFlag(nil) {
			if !strings.Contains(page, escapedFlag(f.Name)) {
				t.Errorf("%s: the flag --%s is not on the page", c.Name, f.Name)
			}
		}
		for _, s := range c.Subs {
			if !strings.Contains(page, "\n"+roffBold(s.Name)) {
				t.Errorf("%s: the subcommand %s is not listed", c.Name, s.Name)
			}
			for _, a := range s.Aliases {
				if !strings.Contains(page, a) {
					t.Errorf("%s %s: the alias %s is not on the page", c.Name, s.Name, a)
				}
			}
		}
		for _, a := range dashless(c.Aliases) {
			if !strings.Contains(page, a) {
				t.Errorf("%s: the alias %s is not on the page", c.Name, a)
			}
		}
		for _, e := range c.Examples {
			if !strings.Contains(page, roffCode(e.Cmd)) {
				t.Errorf("%s: the example %q is not on the page", c.Name, e.Cmd)
			}
		}
		wantConfig := strings.Contains(page, ".SH CONFIGURATION OPTIONS")
		if wantConfig != c.configOf(nil) {
			t.Errorf("%s: the configuration options section is %v, the command reads the configuration: %v", c.Name, wantConfig, c.configOf(nil))
		}
		wantConn := strings.Contains(page, ".SH CONNECTION OPTIONS")
		if wantConn != (len(c.connectionFlags(nil)) > 0) {
			t.Errorf("%s: the connection options section is %v, but the command has %d connection flags", c.Name, wantConn, len(c.connectionFlags(nil)))
		}
	}
}

func TestMainManPageListsEveryCommand(t *testing.T) {
	main := manPages()[0].Content
	for _, c := range cli {
		ref := `surfmonkey\-` + strings.ReplaceAll(c.Name, "-", `\-`) + " (1)"
		if strings.Count(main, ref) != 2 {
			t.Errorf("surfmonkey(1) names %s %d times, want twice (COMMANDS and SEE ALSO)", c.Name, strings.Count(main, ref))
		}
	}
	for _, env := range []string{"SURFMONKEY_CONFIG", "SURFMONKEY_URL", "SURFMONKEY_ADMIN_KEY", "SURFMONKEY_API_KEY", "SURFMONKEY_PROXY_NODES"} {
		if !strings.Contains(main, env) {
			t.Errorf("surfmonkey(1) does not document %s", env)
		}
	}
}

// writePages writes the generated pages into a directory.
func writePages(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, p := range manPages() {
		if err := os.WriteFile(filepath.Join(dir, p.File), []byte(p.Content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestManPagesLint runs mandoc over every page when it is installed.
func TestManPagesLint(t *testing.T) {
	mandoc, err := exec.LookPath("mandoc")
	if err != nil {
		t.Skip("mandoc is not installed")
	}
	dir := writePages(t)
	for _, p := range manPages() {
		out, err := exec.Command(mandoc, "-T", "lint", "-W", "warning", filepath.Join(dir, p.File)).CombinedOutput()
		if err != nil || len(bytes.TrimSpace(out)) > 0 {
			t.Errorf("%s: %v\n%s", p.File, err, out)
		}
	}
}

// TestManPagesRender renders the pages as text and checks what a reader sees:
// flags with plain minus signs and no stray escapes.
func TestManPagesRender(t *testing.T) {
	mandoc, err := exec.LookPath("mandoc")
	if err != nil {
		t.Skip("mandoc is not installed")
	}
	dir := writePages(t)
	render := func(file string) string {
		out, err := exec.Command(mandoc, "-T", "ascii", "-O", "width=80", filepath.Join(dir, file)).Output()
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		// mandoc underlines with backspaces; drop them.
		return regexp.MustCompile(`.\x08`).ReplaceAllString(string(out), "")
	}
	text := render("surfmonkey-sessions.1")
	for _, want := range []string{"SURFMONKEY-SESSIONS(1)", "NAME", "SYNOPSIS", "--all", "--yes", "--url URL", "sessions list", "sessions kill"} {
		if !strings.Contains(text, want) {
			t.Errorf("the rendered sessions page lacks %q:\n%s", want, text)
		}
	}
	for _, p := range manPages() {
		out := render(p.File)
		// A backslash can be text (a shell example writes $'\t'); an escape
		// of the generator that reaches the reader is a bug.
		if m := escapeSequence.FindString(out); m != "" {
			t.Errorf("%s: the escape %q reaches the reader as text", p.File, m)
		}
	}
}

// readCommitted reads a generated file committed under packaging/linux.
func readCommitted(t *testing.T, rel ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{"..", "..", "packaging", "linux"}, rel...)...))
	if err != nil {
		t.Fatal(err)
	}
	// A checkout may convert line endings; the content is what matters.
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

// TestCommittedCLIDocsAreFresh fails when the man pages or completion scripts
// committed for the packages differ from what the command table generates.
func TestCommittedCLIDocsAreFresh(t *testing.T) {
	const fix = "; run make cli-docs and commit the result"
	for _, p := range manPages() {
		if got := readCommitted(t, "man", p.File); got != p.Content {
			t.Errorf("packaging/linux/man/%s is stale%s", p.File, fix)
		}
	}
	entries, err := os.ReadDir(filepath.Join("..", "..", "packaging", "linux", "man"))
	if err != nil {
		t.Fatal(err)
	}
	committed := make([]string, 0, len(entries))
	for _, e := range entries {
		committed = append(committed, e.Name())
	}
	generated := make([]string, 0, len(cli)+1)
	for _, p := range manPages() {
		generated = append(generated, p.File)
	}
	sort.Strings(committed)
	sort.Strings(generated)
	if strings.Join(committed, " ") != strings.Join(generated, " ") {
		t.Errorf("packaging/linux/man holds %v, the command table generates %v%s", committed, generated, fix)
	}
	files := map[string]string{"bash": "surfmonkey.bash", "zsh": "_surfmonkey", "fish": "surfmonkey.fish"}
	for _, shell := range completionShells {
		script, err := completionScript(shell)
		if err != nil {
			t.Fatal(err)
		}
		if got := readCommitted(t, "completions", files[shell]); got != string(script) {
			t.Errorf("packaging/linux/completions/%s is stale%s", files[shell], fix)
		}
	}
	if entries, err := os.ReadDir(filepath.Join("..", "..", "packaging", "linux", "completions")); err != nil {
		t.Fatal(err)
	} else if len(entries) != len(completionShells) {
		t.Errorf("packaging/linux/completions holds %d files, want %d", len(entries), len(completionShells))
	}
}

// TestPackagingShipsTheGeneratedDocs checks the package definitions name the
// directories the generated files are committed in.
func TestPackagingShipsTheGeneratedDocs(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	nfpm := read("packaging/nfpm.yaml")
	for _, want := range []string{
		"./packaging/linux/man/*.1",
		"/usr/share/man/man1/",
		"/usr/share/bash-completion/completions/surfmonkey",
		"/usr/share/zsh/vendor-completions/_surfmonkey",
		"/usr/share/zsh/site-functions/_surfmonkey",
		"/usr/share/fish/vendor_completions.d/surfmonkey.fish",
	} {
		if !strings.Contains(nfpm, want) {
			t.Errorf("packaging/nfpm.yaml does not install %s", want)
		}
	}
	if strings.Contains(nfpm, "linux/surfmonkey.1") {
		t.Error("packaging/nfpm.yaml still installs the hand-written page")
	}
	if _, err := os.Stat(filepath.Join(root, "packaging", "linux", "surfmonkey.1")); err == nil {
		t.Error("the hand-written packaging/linux/surfmonkey.1 is still there; the generated page replaces it")
	}
	for _, rel := range []string{"packaging/homebrew/surfmonkey.rb", "packaging/macos/build-pkg.sh", ".github/workflows/build.yml"} {
		if !strings.Contains(read(rel), "completions") {
			t.Errorf("%s does not ship the completions", rel)
		}
	}
}

func TestManCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := cmdMan(nil, &out, &errBuf); code != 0 || out.String() != manPages()[0].Content {
		t.Fatalf("man: exit %d, stderr %q", code, errBuf.String())
	}
	for name, file := range map[string]string{"sessions": "surfmonkey-sessions.1", "session": "surfmonkey-sessions.1", "pprof": "surfmonkey-profile.1"} {
		out.Reset()
		if code := cmdMan([]string{name}, &out, &errBuf); code != 0 {
			t.Fatalf("man %s: exit %d", name, code)
		}
		var want string
		for _, p := range manPages() {
			if p.File == file {
				want = p.Content
			}
		}
		if out.String() != want {
			t.Errorf("man %s did not print %s", name, file)
		}
	}
	for _, args := range [][]string{{"nonsense"}, {"sessions", "jobs"}} {
		out.Reset()
		errBuf.Reset()
		if code := cmdMan(args, &out, &errBuf); code != 2 || errBuf.Len() == 0 {
			t.Errorf("man %v: exit %d, stderr %q; want 2 and a message", args, code, errBuf.String())
		}
	}
	dir := filepath.Join(t.TempDir(), "nested", "man1")
	out.Reset()
	if code := cmdMan([]string{"--dir", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("man --dir: exit %d, stderr %q", code, errBuf.String())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(cli)+1 {
		t.Fatalf("man --dir wrote %d files (%v), want %d", len(entries), err, len(cli)+1)
	}
	if want := fmt.Sprintf("wrote %d manual page(s) to %s", len(cli)+1, dir); !strings.Contains(out.String(), want) {
		t.Errorf("man --dir says %q, want %q", out.String(), want)
	}
	out.Reset()
	if code := cmdMan([]string{"sessions", "--dir", dir}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "wrote 1 manual page(s)") {
		t.Errorf("man sessions --dir: exit %d, %q", code, out.String())
	}
	out.Reset()
	if code := cmdMan([]string{"-h"}, &out, &errBuf); code != 0 {
		t.Errorf("man -h: exit %d, want 0", code)
	}
}
