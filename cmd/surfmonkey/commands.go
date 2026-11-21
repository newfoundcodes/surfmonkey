package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// This file holds the command table: every command, subcommand and flag of
// the binary is declared once in commands_table.go. The table drives
//
//   - dispatch (run), including aliases,
//   - the text of "surfmonkey help", of "surfmonkey <command> -h" and of every
//     usage error,
//   - the flags each command registers (a command binds its flags through
//     the table, so a flag that is not declared cannot exist),
//   - the shell completions ("surfmonkey completion") and
//   - the man pages ("surfmonkey man"),
//
// so the four can never disagree with the code.

// argKind says what completion offers for the value of a flag.
type argKind int

const (
	argAny  argKind = iota // free text: nothing to offer
	argFile                // a file
	argDir                 // a directory
	argEnum                // one of Values
)

// flagDef describes one flag.
type flagDef struct {
	Name    string   // without dashes: "json", "o"
	Arg     string   // placeholder of the value ("FILE"); empty for a switch
	Doc     string   // one sentence
	Default string   // the default, as text; empty when there is none
	Kind    argKind  // what completion offers for the value
	Values  []string // the accepted values of an argEnum flag
	Repeat  bool     // may be given more than once
}

func sw(name, doc string) flagDef       { return flagDef{Name: name, Doc: doc} }
func opt(name, arg, doc string) flagDef { return flagDef{Name: name, Arg: arg, Doc: doc} }
func (f flagDef) def(v string) flagDef  { f.Default = v; return f }
func (f flagDef) file() flagDef         { f.Kind = argFile; return f }
func (f flagDef) dir() flagDef          { f.Kind = argDir; return f }
func (f flagDef) many() flagDef         { f.Repeat = true; return f }
func (f flagDef) oneOf(v ...string) flagDef {
	f.Kind, f.Values = argEnum, v
	return f
}

// takesValue reports whether the flag is followed by a value.
func (f flagDef) takesValue() bool { return f.Arg != "" }

// label is the flag as written in a synopsis: -o FILE or --url URL.
func (f flagDef) label() string {
	n := "--" + f.Name
	if len(f.Name) == 1 {
		n = "-" + f.Name
	}
	if f.Arg != "" {
		n += " " + f.Arg
	}
	return n
}

// remoteKind says whether a command talks to a running server and so
// accepts the connection flags.
type remoteKind int

const (
	remoteNone  remoteKind = iota
	remotePlain            // the connection flags only
	remoteTable            // the connection flags and --json
)

// remoteFlagDefs are the connection flags of every command that talks to a
// running server.
var remoteFlagDefs = []flagDef{
	opt("url", "URL", "Server base URL (default SURFMONKEY_URL, then the configured listen address)"),
	opt("key", "KEY", "Admin API key (default SURFMONKEY_ADMIN_KEY, SURFMONKEY_API_KEY, then the configuration)"),
	opt("timeout", "DURATION", "Request timeout").def("30s"),
	sw("insecure", "Skip TLS certificate verification"),
}

// remoteJSON is the --json flag of the commands that print a table.
var remoteJSON = sw("json", "Print the server's JSON instead of a table")

// configFlagDefs are the flags every command that loads the configuration
// accepts besides the --<section>.<key> overrides.
var configFlagDefs = []flagDef{
	opt("config", "FILE", "Configuration file (YAML or JSON)").file(),
	opt("profile", "NAME", "Preset of settings, "+strings.Join(config.ProfileNames(), " or ")+", that the file, the environment and the flags override (surfmonkey config profiles lists the values)").oneOf(config.ProfileNames()...),
}

// connectionNote closes the connection flags in the help text.
const connectionNote = "On the host that runs the server no flag is needed: the address and the admin key come from the configuration file."

// overrideDoc describes the generated --<section>.<key> flags.
const overrideDoc = "Override any configuration value, e.g. --server.port 8080 (surfmonkey config env lists them all)"

// example is one command line with a note on what it does.
type example struct {
	Cmd string
	Doc string
}

// subcommand is one verb of a command: "surfmonkey sessions kill".
type subcommand struct {
	Name    string
	Aliases []string
	// Args is what follows the name in a synopsis; several forms are
	// separated by a newline ("ID...\n--all --yes").
	Args    string
	Summary string
	Long    string
	Flags   []flagDef
	Remote  remoteKind
	Config  bool
}

// command is one command of the binary.
type command struct {
	Name    string
	Aliases []string // also the dash forms that act as a command (-v, --version)
	Summary string
	// Args is what follows the name in a synopsis when the command has no
	// subcommands.
	Args string
	Long string
	Subs []*subcommand
	// SubWord names the subcommands in the synopsis (default "command").
	SubWord string
	// Flags are accepted by the command and every subcommand.
	Flags  []flagDef
	Remote remoteKind
	Config bool
	// Operands completes the words after the command ("commands": the names
	// of commands).
	Operands string
	Examples []example
	Exit     string
	Default  bool // run when no command is given
	Run      func(args []string, stdout, stderr io.Writer) int
}

// cli is the command table, filled in by commands_table.go.
var cli []*command

// cliIndex finds a command by name or alias.
var cliIndex = map[string]*command{}

func indexCommands() {
	for _, c := range cli {
		for _, n := range append([]string{c.Name}, c.Aliases...) {
			if other, dup := cliIndex[n]; dup {
				panic(fmt.Sprintf("surfmonkey: %q names both %q and %q in the command table", n, other.Name, c.Name))
			}
			cliIndex[n] = c
		}
	}
}

// lookupCommand finds a command by name or alias.
func lookupCommand(name string) *command { return cliIndex[name] }

// lookupSub finds a subcommand by name or alias.
func (c *command) lookupSub(name string) *subcommand {
	for _, s := range c.Subs {
		if s.Name == name {
			return s
		}
		for _, a := range s.Aliases {
			if a == name {
				return s
			}
		}
	}
	return nil
}

// subWord is what the synopsis calls the subcommands.
func (c *command) subWord() string {
	if c.SubWord != "" {
		return c.SubWord
	}
	return "command"
}

// remoteOf is the connection flags a subcommand (or, without one, the
// command) accepts.
func (c *command) remoteOf(s *subcommand) remoteKind {
	if s != nil && s.Remote != remoteNone {
		return s.Remote
	}
	return c.Remote
}

// configOf reports whether the configuration flags apply to the command or
// subcommand. For the command as a whole (s == nil) it is true when any of its
// subcommands reads the configuration.
func (c *command) configOf(s *subcommand) bool {
	if c.Config || (s != nil && s.Config) {
		return true
	}
	if s == nil {
		for _, sub := range c.Subs {
			if sub.Config {
				return true
			}
		}
	}
	return false
}

// connectionFlags returns the connection flags that apply to the command or
// subcommand. For the command as a whole (s == nil) it is the union over its
// subcommands.
func (c *command) connectionFlags(s *subcommand) []flagDef {
	kind := c.remoteOf(s)
	if s == nil {
		for _, sub := range c.Subs {
			kind = max(kind, sub.Remote)
		}
	}
	switch kind {
	case remoteTable:
		return append(append([]flagDef(nil), remoteFlagDefs...), remoteJSON)
	case remotePlain:
		return remoteFlagDefs
	}
	return nil
}

// ownFlags returns the flags of the command and, when given, of the
// subcommand.
func (c *command) ownFlags(s *subcommand) []flagDef {
	flags := append([]flagDef(nil), c.Flags...)
	if s != nil {
		flags = append(flags, s.Flags...)
	}
	return flags
}

// everyFlag returns all flags that apply to the command or subcommand, the
// connection flags and --config included but not the generated overrides.
func (c *command) everyFlag(s *subcommand) []flagDef {
	flags := append(c.ownFlags(s), c.connectionFlags(s)...)
	if c.configOf(s) {
		flags = append(flags, configFlagDefs...)
	}
	return flags
}

// ---------------------------------------------------------------------------
// Binding flags through the table.

// flagSetHook is set by tests to see the flag set of every command.
var flagSetHook func(name string, fs *flag.FlagSet)

// binder registers the flags of one command through the table: a flag that
// the table does not declare for the command panics, so the code and the
// table cannot drift apart.
type binder struct {
	fs  *flag.FlagSet
	cmd *command
	sub *subcommand
}

// newFlagSet creates the flag set of "command" or "command subcommand". Its
// usage text is the table's help for that command.
func newFlagSet(name string, stderr io.Writer) (*flag.FlagSet, *binder) {
	cmdName, subName, _ := strings.Cut(name, " ")
	c := lookupCommand(cmdName)
	if c == nil {
		panic(fmt.Sprintf("surfmonkey: %q is not in the command table", cmdName))
	}
	var s *subcommand
	if subName != "" {
		s = c.lookupSub(subName)
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, helpText(c, s)) }
	if flagSetHook != nil {
		flagSetHook(name, fs)
	}
	return fs, &binder{fs: fs, cmd: c, sub: s}
}

// def finds the declaration of a flag, or panics.
func (b *binder) def(name string, valued bool) flagDef {
	for _, f := range b.cmd.everyFlag(b.sub) {
		if f.Name != name {
			continue
		}
		if f.takesValue() != valued {
			panic(fmt.Sprintf("surfmonkey: --%s is declared in the command table %s but bound %s", name, withValue(f.takesValue()), withValue(valued)))
		}
		return f
	}
	where := b.cmd.Name
	if b.sub != nil {
		where += " " + b.sub.Name
	}
	panic(fmt.Sprintf("surfmonkey: --%s is not declared for %q in the command table", name, where))
}

func withValue(valued bool) string {
	if valued {
		return "with a value"
	}
	return "as a switch"
}

func (b *binder) String(p *string, name string) {
	d := b.def(name, true)
	b.fs.StringVar(p, name, d.Default, d.Doc)
}

func (b *binder) Bool(p *bool, name string) {
	d := b.def(name, false)
	b.fs.BoolVar(p, name, d.Default == "true", d.Doc)
}

func (b *binder) Int(p *int, name string) {
	d := b.def(name, true)
	n, err := strconv.Atoi(orZero(d.Default))
	if err != nil {
		panic(fmt.Sprintf("surfmonkey: default of --%s is not a number: %v", name, err))
	}
	b.fs.IntVar(p, name, n, d.Doc)
}

func (b *binder) Int64(p *int64, name string) {
	d := b.def(name, true)
	n, err := strconv.ParseInt(orZero(d.Default), 10, 64)
	if err != nil {
		panic(fmt.Sprintf("surfmonkey: default of --%s is not a number: %v", name, err))
	}
	b.fs.Int64Var(p, name, n, d.Doc)
}

func (b *binder) Duration(p *time.Duration, name string) {
	d := b.def(name, true)
	v, err := time.ParseDuration(strings.TrimSpace(orZeroDuration(d.Default)))
	if err != nil {
		panic(fmt.Sprintf("surfmonkey: default of --%s is not a duration: %v", name, err))
	}
	b.fs.DurationVar(p, name, v, d.Doc)
}

// Func registers a flag whose value is handled by fn (repeatable flags).
func (b *binder) Func(name string, fn func(string) error) {
	b.fs.Func(name, b.def(name, true).Doc, fn)
}

// Var registers a flag backed by a flag.Value.
func (b *binder) Var(v flag.Value, name string) {
	b.fs.Var(v, name, b.def(name, true).Doc)
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

func orZeroDuration(s string) string {
	if s == "" {
		return "0s"
	}
	return s
}

// ---------------------------------------------------------------------------
// Dispatch.

func run(args []string, stdout, stderr io.Writer) int {
	var c *command
	for _, d := range cli {
		if d.Default {
			c = d
		}
	}
	if len(args) > 0 {
		if found := lookupCommand(args[0]); found != nil {
			c, args = found, args[1:]
		} else if !strings.HasPrefix(args[0], "-") {
			return unknownCommand(args[0], stderr)
		}
	}
	return c.Run(args, stdout, stderr)
}

// unknownCommand reports a command that does not exist and suggests the
// nearest one.
func unknownCommand(name string, stderr io.Writer) int {
	fmt.Fprintf(stderr, "surfmonkey: unknown command %q\n", name)
	if near := nearest(name, commandNames()); near != "" {
		fmt.Fprintf(stderr, "\nDid you mean %q?\n", near)
	}
	fmt.Fprintln(stderr, "\nRun \"surfmonkey help\" for the list of commands.")
	return 2
}

// commandNames lists every name and alias a command goes by, without the
// dash forms: the names first, in table order, then the aliases, so a tie
// between a name and an alias goes to the name.
func commandNames() []string {
	names := make([]string, 0, len(cli))
	aliases := make([]string, 0, len(cli))
	for _, c := range cli {
		names = append(names, c.Name)
		aliases = append(aliases, dashless(c.Aliases)...)
	}
	sort.Strings(aliases)
	return append(names, aliases...)
}

// nearest returns the candidate closest to word, or "" when none is close.
func nearest(word string, candidates []string) string {
	best, bestDist := "", 3
	for _, c := range candidates {
		if strings.HasPrefix(c, word) && len(word) >= 2 {
			return c
		}
		if d := editDistance(word, c); d < bestDist {
			best, bestDist = c, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// unknownSub reports a subcommand that does not exist, with the command's help.
func unknownSub(stderr io.Writer, c *command, name string) int {
	fmt.Fprintf(stderr, "%s: unknown %s %q\n\n%s", c.Name, c.subWord(), name, helpText(c, nil))
	return 2
}

// cmdHelp prints the help of the binary, of a command or of a subcommand.
func cmdHelp(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, topHelp())
		return 0
	}
	c := lookupCommand(args[0])
	if c == nil {
		fmt.Fprintf(stderr, "surfmonkey: no help for %q\n", args[0])
		if near := nearest(args[0], commandNames()); near != "" {
			fmt.Fprintf(stderr, "\nDid you mean %q?\n", near)
		}
		return 2
	}
	var s *subcommand
	if len(args) > 1 {
		if s = c.lookupSub(args[1]); s == nil {
			fmt.Fprintf(stderr, "surfmonkey: %s has no subcommand %q\n", c.Name, args[1])
			return 2
		}
	}
	fmt.Fprint(stdout, helpText(c, s))
	return 0
}

// ---------------------------------------------------------------------------
// Help text.

const helpWidth = 78

// topHelp is the text of "surfmonkey help".
func topHelp() string {
	var h helpWriter
	h.line("Surfmonkey - headless Chromium as an HTTP API")
	h.blank()
	h.line("Usage: surfmonkey [serve] [flags]")
	h.line("       surfmonkey <command> [flags]")
	h.blank()
	h.line("Commands:")
	rows := make([][2]string, 0, len(cli))
	for _, c := range cli {
		rows = append(rows, [2]string{c.Name, c.Summary})
	}
	h.rows(rows)
	h.blank()
	h.line("Run \"surfmonkey help <command>\" for the subcommands and flags of one command.")
	h.blank()
	h.line("Configuration flags (serve and every command that reads the configuration):")
	h.rows([][2]string{
		{"--config FILE", "Configuration file (YAML or JSON)"},
		{"--profile NAME", "Preset of settings: " + strings.Join(config.ProfileNames(), " or ")},
		{"--<section>.<key> VALUE", "Override any configuration value, e.g. --server.port 8080"},
	})
	h.blank()
	h.line("Environment:")
	h.rows([][2]string{
		{"SURFMONKEY_CONFIG", "Configuration file path"},
		{"SURFMONKEY_<SECTION>_<KEY>", "Override any configuration value, e.g. SURFMONKEY_SERVER_PORT=8080"},
	})
	h.blank()
	h.line("Run \"surfmonkey config env\" to list every setting.")
	return h.String()
}

// helpText is the help of a command or, when s is not nil, of one of its
// subcommands.
func helpText(c *command, s *subcommand) string {
	var h helpWriter
	forms := c.synopsis(s)
	for i, f := range forms {
		prefix := "Usage: "
		if i > 0 {
			prefix = "       "
		}
		h.line("%ssurfmonkey %s", prefix, f)
	}
	if s != nil {
		h.blank()
		h.para(s.Summary + ".")
		if s.Long != "" {
			h.paragraphs(s.Long)
		}
	} else if c.Long != "" {
		h.blank()
		h.paragraphs(c.Long)
	} else {
		h.blank()
		h.para(c.Summary + ".")
	}
	if s == nil && len(c.Subs) > 0 {
		h.blank()
		h.line("Commands:")
		var rows [][2]string
		for _, sub := range c.Subs {
			for i, form := range strings.Split(sub.Args, "\n") {
				summary := ""
				if i == 0 {
					summary = sub.Summary
				}
				rows = append(rows, [2]string{join(sub.Name, form), summary})
			}
		}
		h.rows(rows)
	}
	if flags := c.Flags; len(flags) > 0 {
		h.blank()
		h.line("Flags:")
		h.rows(flagRows(flags))
	}
	for _, sub := range c.Subs {
		if len(sub.Flags) == 0 || (s != nil && s != sub) {
			continue
		}
		h.blank()
		h.line("Flags of %s %s:", c.Name, sub.Name)
		h.rows(flagRows(sub.Flags))
	}
	if conn := c.connectionFlags(s); len(conn) > 0 {
		h.blank()
		h.line("Connection flags:")
		h.rows(flagRows(conn))
		h.blank()
		h.para(connectionNote)
	}
	if c.configOf(s) {
		h.blank()
		h.line("Configuration flags:")
		h.rows(append(flagRows(configFlagDefs), [2]string{"--<section>.<key> VALUE", overrideDoc}))
	}
	if len(c.Examples) > 0 {
		h.blank()
		h.line("Examples:")
		for _, e := range c.Examples {
			if e.Doc != "" {
				h.line("  # %s", e.Doc)
			}
			h.line("  %s", e.Cmd)
		}
	}
	h.blank()
	h.para("Exit status: " + c.exitText())
	return h.String()
}

// exitText describes the exit status.
func (c *command) exitText() string {
	if c.Exit != "" {
		return c.Exit
	}
	return "0 on success, 1 on a runtime error, 2 on a usage or configuration error."
}

// synopsis returns the usage lines (after "surfmonkey ") of the command or
// subcommand.
func (c *command) synopsis(s *subcommand) []string {
	if s != nil {
		forms := strings.Split(s.Args, "\n")
		out := make([]string, 0, len(forms))
		for _, args := range forms {
			out = append(out, join(c.Name, s.Name, args, "[flags]"))
		}
		return out
	}
	if len(c.Subs) == 0 {
		name := c.Name
		if c.Default {
			name = "[" + name + "]"
		}
		return []string{join(name, c.Args)}
	}
	return []string{join(c.Name, "<"+c.subWord()+">", "[flags]")}
}

// join concatenates the non-empty words with spaces.
func join(words ...string) string {
	var out []string
	for _, w := range words {
		if w != "" {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// flagRows turns flags into label and description rows.
func flagRows(flags []flagDef) [][2]string {
	rows := make([][2]string, 0, len(flags))
	for _, f := range flags {
		rows = append(rows, [2]string{f.label(), f.description()})
	}
	return rows
}

// description is the documentation with its default appended.
func (f flagDef) description() string {
	doc := f.Doc
	if f.Default != "" && f.Default != "false" && !strings.Contains(strings.ToLower(doc), "default") {
		doc += " (default " + f.Default + ")"
	}
	return doc
}

// helpWriter assembles help text.
type helpWriter struct{ b strings.Builder }

func (h *helpWriter) String() string { return h.b.String() }
func (h *helpWriter) blank()         { h.b.WriteByte('\n') }

func (h *helpWriter) line(format string, args ...any) {
	fmt.Fprintf(&h.b, format, args...)
	h.b.WriteByte('\n')
}

// para writes wrapped text.
func (h *helpWriter) para(text string) {
	for _, l := range wrapText(text, helpWidth) {
		h.b.WriteString(l + "\n")
	}
}

// paragraphs writes paragraphs separated by blank lines; indented ones are
// kept as they are.
func (h *helpWriter) paragraphs(long string) {
	for i, p := range splitParagraphs(long) {
		if i > 0 {
			h.blank()
		}
		if p.literal {
			h.b.WriteString(p.text + "\n")
			continue
		}
		h.para(p.text)
	}
}

// rowIndent is how far the tables of a help text are indented.
const rowIndent = 2

// rows writes a two column table: a label and a wrapped description.
func (h *helpWriter) rows(rows [][2]string) {
	const indent = rowIndent
	width := 0
	for _, r := range rows {
		if n := len(r[0]); n > width && n <= 30 {
			width = n
		}
	}
	pad := strings.Repeat(" ", indent)
	for _, r := range rows {
		lines := wrapText(r[1], helpWidth-indent-width-2)
		if len(lines) == 0 {
			lines = []string{""}
		}
		if len(r[0]) > width {
			h.b.WriteString(pad + r[0] + "\n")
			for _, l := range lines {
				h.b.WriteString(pad + strings.Repeat(" ", width+2) + l + "\n")
			}
			continue
		}
		h.b.WriteString(strings.TrimRight(pad+fmt.Sprintf("%-*s  %s", width, r[0], lines[0]), " ") + "\n")
		for _, l := range lines[1:] {
			h.b.WriteString(pad + strings.Repeat(" ", width+2) + l + "\n")
		}
	}
}

// wrapText breaks text into lines of at most width characters.
func wrapText(text string, width int) []string {
	var lines []string
	line := ""
	for _, w := range strings.Fields(text) {
		switch {
		case line == "":
			line = w
		case len(line)+1+len(w) > width:
			lines = append(lines, line)
			line = w
		default:
			line += " " + w
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// paragraph is a block of a long description: running text, or a literal
// block (indented lines such as a table or a command).
type paragraph struct {
	text    string
	literal bool
}

// splitParagraphs cuts a description at blank lines.
func splitParagraphs(long string) []paragraph {
	var out []paragraph
	for _, block := range strings.Split(strings.Trim(long, "\n"), "\n\n") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		if strings.HasPrefix(block, " ") || strings.HasPrefix(block, "\t") {
			out = append(out, paragraph{text: block, literal: true})
			continue
		}
		out = append(out, paragraph{text: strings.Join(strings.Fields(block), " ")})
	}
	return out
}

// isHelp reports whether err is the flag package's answer to -h.
func isHelp(err error) bool { return errors.Is(err, flag.ErrHelp) }
