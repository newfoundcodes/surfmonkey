package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// Manual pages in roff (man macros), generated from the command table: the
// page of the binary, surfmonkey(1), and one page per command,
// surfmonkey-<command>(1). Nothing in them depends on the build, so the pages
// committed under packaging/linux/man are reproducible.

// manPage is one generated page.
type manPage struct {
	File    string // surfmonkey-sessions.1
	Content string
}

// manPages returns every page, the page of the binary first.
func manPages() []manPage {
	pages := make([]manPage, 0, len(cli)+1)
	pages = append(pages, manPage{File: "surfmonkey.1", Content: manMain()})
	for _, c := range cli {
		pages = append(pages, manPage{File: "surfmonkey-" + c.Name + ".1", Content: manCommand(c)})
	}
	return pages
}

// cmdMan prints one manual page or writes them all.
func cmdMan(args []string, stdout, stderr io.Writer) int {
	c := lookupCommand("man")
	if len(args) > 0 && args[0] == "help" {
		fmt.Fprint(stdout, helpText(c, nil))
		return 0
	}
	fs, bind := newFlagSet("man", stderr)
	var dir string
	bind.String(&dir, "dir")
	operands, err := parseInterspersed(fs, args)
	if err != nil {
		if isHelp(err) {
			return 0
		}
		return 2
	}
	if len(operands) > 1 {
		fmt.Fprint(stderr, "man: name at most one command\n\n"+helpText(c, nil))
		return 2
	}
	pages := manPages()
	if len(operands) == 1 {
		target := lookupCommand(operands[0])
		if target == nil {
			fmt.Fprintf(stderr, "man: unknown command %q\n", operands[0])
			return 2
		}
		for _, p := range pages {
			if p.File == "surfmonkey-"+target.Name+".1" {
				pages = []manPage{p}
			}
		}
	}
	if dir == "" {
		if len(operands) == 0 {
			pages = pages[:1]
		}
		_, _ = io.WriteString(stdout, pages[0].Content)
		return 0
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { // manual pages are meant to be world readable
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	for _, p := range pages {
		if err := os.WriteFile(filepath.Join(dir, p.File), []byte(p.Content), 0o644); err != nil { // as above
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	}
	fmt.Fprintf(stdout, "wrote %d manual page(s) to %s\n", len(pages), dir)
	return 0
}

// roffWriter assembles a page.
type roffWriter struct{ b strings.Builder }

func (w *roffWriter) raw(format string, args ...any) {
	fmt.Fprintf(&w.b, format, args...)
	w.b.WriteByte('\n')
}

// roffLine makes a line of text safe: a leading dot or quote would start a
// request.
func roffLine(l string) string {
	if strings.HasPrefix(l, ".") || strings.HasPrefix(l, "'") {
		return `\&` + l
	}
	return l
}

// text writes running text, escaped and wrapped.
func (w *roffWriter) text(s string) {
	for _, l := range wrapText(roffEscape(s), 72) {
		w.raw("%s", roffLine(l))
	}
}

// literal writes lines that keep their layout.
func (w *roffWriter) literal(s string) {
	w.raw(".nf")
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		w.raw("%s", roffLine(roffEscape(l)))
	}
	w.raw(".fi")
}

// optionToken matches a word that is a flag: -o, --yaml, --server.port.
var optionToken = regexp.MustCompile(`^[(\["']*-[-A-Za-z0-9]`)

// roffEscape escapes text for roff: backslashes, and the hyphens of flags,
// which are minus signs and must survive copying from the page.
func roffEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\e`)
	words := strings.Split(s, " ")
	for i, w := range words {
		if optionToken.MatchString(w) {
			words[i] = strings.ReplaceAll(w, "-", `\-`)
		}
	}
	return strings.Join(words, " ")
}

// roffInline sets text in bold (\fB) or italic (\fI), escaping it.
func roffBold(s string) string   { return `\fB` + roffEscape(s) + `\fR` }
func roffItalic(s string) string { return `\fI` + roffEscape(s) + `\fR` }

// synopsisToken splits a synopsis word into its brackets and its core.
var synopsisToken = regexp.MustCompile(`^([\[(<]*)(.*?)([\])>.,|]*)$`)

// roffSynopsis sets a synopsis fragment such as "[--status S] [-q TEXT]":
// flags and fixed words in bold, placeholders in italic.
func roffSynopsis(s string) string {
	words := strings.Fields(s)
	out := make([]string, 0, len(words))
	for _, w := range words {
		m := synopsisToken.FindStringSubmatch(w)
		if m == nil || m[2] == "" {
			out = append(out, roffEscape(w))
			continue
		}
		open, core, closing := m[1], m[2], m[3]
		var styled string
		switch {
		case core == "flags":
			styled = roffItalic(core)
		case strings.HasPrefix(core, "-"), core == strings.ToLower(core) && !strings.ContainsAny(core, "<>"):
			styled = roffBold(core)
		default:
			styled = roffItalic(core)
		}
		out = append(out, strings.NewReplacer("<", "", ">", "").Replace(open)+styled+strings.NewReplacer("<", "", ">", "").Replace(closing))
	}
	return strings.Join(out, " ")
}

// flagLabelRoff is the bold flag followed by its italic value.
func flagLabelRoff(f flagDef) string {
	label := "--" + f.Name
	if len(f.Name) == 1 {
		label = "-" + f.Name
	}
	s := roffBold(label)
	if f.Arg != "" {
		s += " " + roffItalic(f.Arg)
	}
	return s
}

// flagList writes flags as a tagged list.
func (w *roffWriter) flagList(flags []flagDef) {
	for _, f := range flags {
		w.raw(".TP")
		w.raw("%s", flagLabelRoff(f))
		w.text(f.description() + ".")
	}
}

// manDate is the date line of every page. It is fixed so the pages do not
// change from one build to the next.
const manDate = "2026-11-22"

const manHeader = `.TH %s %d "` + manDate + `" "surfmonkey" "%s"`

// manMain is surfmonkey(1).
func manMain() string {
	w := &roffWriter{}
	w.raw(manHeader, "SURFMONKEY", 1, "User Commands")
	w.raw(".SH NAME")
	w.raw(`surfmonkey \- headless Chromium as an HTTP API`)
	w.raw(".SH SYNOPSIS")
	w.raw(".B surfmonkey")
	w.raw(`[\fBserve\fR] [\fIflags\fR]`)
	w.raw(".br")
	w.raw(".B surfmonkey")
	w.raw(`\fIcommand\fR [\fIflags\fR]`)
	w.raw(".SH DESCRIPTION")
	w.text("Surfmonkey runs a Chromium browser pool and exposes screenshots, PDF rendering, content extraction, device emulation, stateful sessions and automation as a REST API documented by an OpenAPI 3.1 document at /openapi.json.")
	w.raw(".PP")
	w.text("The binary embeds its own Chromium build (Chrome for Testing chrome-headless-shell), which is unpacked into browser.bundleDir (/var/cache/surfmonkey/browser for the packaged service) on first start; no separate browser installation is required.")
	w.raw(".PP")
	w.text("With no command, surfmonkey serve runs. Every command has its own manual page, surfmonkey-COMMAND(1), and prints its usage with -h.")
	w.raw(".SH COMMANDS")
	for _, c := range cli {
		w.raw(".TP")
		w.raw(`.BR surfmonkey\-%s (1)`, strings.ReplaceAll(c.Name, "-", `\-`))
		w.text(c.Summary + ".")
	}
	w.raw(".SH CONFIGURATION")
	w.text("Every command that reads the configuration takes the same settings from, in increasing order of precedence, the built-in defaults, the configuration file, SURFMONKEY_* environment variables and command line flags. Every setting is available as a flag and as an environment variable; surfmonkey config env lists them all, and surfmonkey config schema prints the JSON Schema editors use to validate the file.")
	w.raw(".TP")
	w.raw("%s", roffBold("--config")+" "+roffItalic("FILE"))
	w.text("Configuration file (YAML or JSON). Without it, the file named by SURFMONKEY_CONFIG, then config.yaml in the current directory and in the user and system configuration directories are tried.")
	w.raw(".TP")
	w.raw("%s", roffBold("--profile")+" "+roffItalic("NAME"))
	w.text("A preset of settings: " + strings.Join(config.ProfileNames(), " or ") + ". It sits under the file, the environment and the flags, which override what it sets; surfmonkey config profiles lists the values. SURFMONKEY_PROFILE and the profile key of the file name it too.")
	w.raw(".TP")
	w.raw(`\fB\-\-\fR\fIsection\fR\fB.\fR\fIkey\fR \fIvalue\fR`)
	w.text("Override one setting, for example --server.port 8080 or --browser.pool-size 2. A boolean setting needs no value (--browser.hardened).")
	w.raw(".SH FILES")
	for _, f := range [][2]string{
		{"/etc/surfmonkey/config.yaml", "Configuration file."},
		{"/etc/default/surfmonkey", "Environment overrides for the systemd service."},
		{"/var/cache/surfmonkey/browser", "Unpacked embedded browser (one directory per version)."},
		{"/var/lib/surfmonkey", "Data directory: downloads, the job database (jobs.db) and session snapshots (sessions.json)."},
		{"/etc/apparmor.d/surfmonkey-browser", "AppArmor profile allowing the embedded browser's sandbox to create user namespaces."},
	} {
		w.raw(".TP")
		w.raw(`.I %s`, f[0])
		w.text(f[1])
	}
	w.raw(".SH ENVIRONMENT")
	for _, e := range [][2]string{
		{"SURFMONKEY_CONFIG", "Configuration file."},
		{"SURFMONKEY_<SECTION>_<KEY>", "Any setting, for example SURFMONKEY_SERVER_PORT=8080."},
		{"SURFMONKEY_URL", "Address of the server the operator commands (sessions, jobs, keys, reload, profile) talk to."},
		{"SURFMONKEY_ADMIN_KEY", "Admin API key those commands send."},
		{"SURFMONKEY_API_KEY", "API key those commands send when no admin key is set."},
		{"SURFMONKEY_PROXY_NODES", "Comma separated node URLs of surfmonkey proxy."},
	} {
		w.raw(".TP")
		w.raw(".B %s", strings.NewReplacer("<", "", ">", "").Replace(e[0]))
		w.text(e[1])
	}
	w.raw(".SH EXIT STATUS")
	w.text("0 on success, 1 on a runtime error, 2 on a usage or configuration error. Commands that differ say so on their own page.")
	w.raw(".SH SEE ALSO")
	refs := make([]string, 0, len(cli))
	for _, c := range cli {
		refs = append(refs, fmt.Sprintf(`.BR surfmonkey\-%s (1)`, strings.ReplaceAll(c.Name, "-", `\-`)))
	}
	w.raw("%s", strings.Join(refs, ",\n")+",")
	w.raw(".br")
	w.raw("https://newfoundcodes.github.io/surfmonkey")
	return w.b.String()
}

// manCommand is surfmonkey-<command>(1).
func manCommand(c *command) string {
	w := &roffWriter{}
	title := "SURFMONKEY-" + strings.ToUpper(c.Name)
	w.raw(manHeader, strings.ReplaceAll(title, "-", `\-`), 1, "User Commands")
	w.raw(".SH NAME")
	w.raw(`surfmonkey\-%s \- %s`, strings.ReplaceAll(c.Name, "-", `\-`), roffEscape(c.Summary))

	w.raw(".SH SYNOPSIS")
	first := true
	for _, line := range manSynopsis(c) {
		if !first {
			w.raw(".br")
		}
		first = false
		w.raw(".B surfmonkey")
		w.raw("%s", line)
	}

	w.raw(".SH DESCRIPTION")
	if c.Long != "" {
		first := true
		for _, p := range splitParagraphs(c.Long) {
			if !first || p.literal {
				w.raw(".PP")
			}
			first = false
			if p.literal {
				w.raw(".RS")
				w.literal(p.text)
				w.raw(".RE")
				continue
			}
			w.text(p.text)
		}
	}
	if len(c.Aliases) > 0 {
		w.raw(".PP")
		w.text("Also known as " + strings.Join(c.Aliases, ", ") + ".")
	}

	if len(c.Subs) > 0 {
		w.raw(".SH %s", strings.ToUpper(pluralWord(c.subWord())))
		for _, s := range c.Subs {
			w.raw(".TP")
			head := roffBold(s.Name)
			if form := strings.Split(s.Args, "\n")[0]; form != "" {
				head += " " + roffSynopsis(form)
			}
			w.raw("%s", head)
			w.text(s.Summary + ".")
			if len(s.Aliases) > 0 {
				w.text("Also: " + strings.Join(s.Aliases, ", ") + ".")
			}
			if s.Long != "" {
				w.text(s.Long)
			}
		}
	}

	optionsOpen := false
	openOptions := func() {
		if !optionsOpen {
			w.raw(".SH OPTIONS")
			optionsOpen = true
		}
	}
	if len(c.Flags) > 0 {
		openOptions()
		w.flagList(c.Flags)
	}
	for _, s := range c.Subs {
		if len(s.Flags) == 0 {
			continue
		}
		openOptions()
		w.raw(".SS Options of %s", s.Name)
		w.flagList(s.Flags)
	}
	if conn := c.connectionFlags(nil); len(conn) > 0 {
		w.raw(".SH CONNECTION OPTIONS")
		w.text(connectionNote)
		w.flagList(conn)
	}
	if c.configOf(nil) {
		w.raw(".SH CONFIGURATION OPTIONS")
		w.text("Settings come from the configuration file, the environment and flags, in that order; see surfmonkey(1).")
		w.flagList(configFlagDefs)
		w.raw(".TP")
		w.raw(`\fB\-\-\fR\fIsection\fR\fB.\fR\fIkey\fR \fIvalue\fR`)
		w.text(overrideDoc + ".")
	}

	if len(c.Examples) > 0 {
		w.raw(".SH EXAMPLES")
		for i, e := range c.Examples {
			if i > 0 {
				w.raw(".PP")
			}
			if e.Doc != "" {
				w.text(e.Doc + ":")
			}
			w.raw(".RS")
			w.raw(".nf")
			w.raw("%s", roffLine(roffCode(e.Cmd)))
			w.raw(".fi")
			w.raw(".RE")
		}
	}

	w.raw(".SH EXIT STATUS")
	w.text(c.exitText())
	w.raw(".SH SEE ALSO")
	w.raw(".BR surfmonkey (1)")
	return w.b.String()
}

// roffCode escapes a command line shown literally.
func roffCode(s string) string {
	s = strings.ReplaceAll(s, `\`, `\e`)
	return strings.ReplaceAll(s, "-", `\-`)
}

// manSynopsis returns the synopsis lines of a command, after "surfmonkey".
func manSynopsis(c *command) []string {
	if len(c.Subs) == 0 {
		name := roffBold(c.Name)
		if c.Default {
			name = "[" + name + "]"
		}
		return []string{join(name, roffSynopsis(c.Args))}
	}
	var out []string
	for _, s := range c.Subs {
		for _, form := range strings.Split(s.Args, "\n") {
			out = append(out, join(roffBold(c.Name), roffBold(s.Name), roffSynopsis(form), roffSynopsis("[flags]")))
		}
	}
	return out
}

// pluralWord pluralises the word the synopsis uses for subcommands.
func pluralWord(w string) string {
	if w == "command" {
		return "commands"
	}
	return w + "s"
}
