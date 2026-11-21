package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// Shell completion scripts, generated from the command table (commands.go)
// and the configuration fields (internal/config), so they offer exactly the
// commands, subcommands, flags and values the binary accepts.

// compFlag is one flag as the completion scripts see it.
type compFlag struct {
	Name   string // "json", "o", "server.port"
	Arg    string // what the value is, for the menu
	Doc    string // one short sentence
	Valued bool
	Kind   argKind
	Values []string
	Repeat bool
}

// long is the flag as typed: --json, -o.
func (f compFlag) long() string {
	if len(f.Name) == 1 {
		return "-" + f.Name
	}
	return "--" + f.Name
}

// compNode is a command or a subcommand.
type compNode struct {
	Name     string
	Aliases  []string
	Summary  string
	Flags    []compFlag // everything the node accepts apart from the --<section>.<key> overrides
	Config   bool       // accepts the --<section>.<key> overrides
	SubWord  string
	Subs     []*compNode
	Operands string
}

// completionShells lists the shells a script exists for.
var completionShells = []string{"bash", "zsh", "fish"}

// completionModel flattens the command table.
func completionModel() []*compNode {
	nodes := make([]*compNode, 0, len(cli))
	for _, c := range cli {
		n := &compNode{
			Name:     c.Name,
			Aliases:  dashless(c.Aliases),
			Summary:  c.Summary,
			Flags:    compFlags(c.everyFlag(nil)),
			Config:   c.configOf(nil),
			SubWord:  c.subWord(),
			Operands: c.Operands,
		}
		for _, s := range c.Subs {
			n.Subs = append(n.Subs, &compNode{
				Name:    s.Name,
				Aliases: s.Aliases,
				Summary: s.Summary,
				Flags:   compFlags(c.everyFlag(s)),
				Config:  c.configOf(s),
			})
		}
		nodes = append(nodes, n)
	}
	return nodes
}

// dashless drops the aliases that are flags (-v, --version): they are
// accepted but not worth suggesting as commands.
func dashless(aliases []string) []string {
	var out []string
	for _, a := range aliases {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}

func compFlags(defs []flagDef) []compFlag {
	out := make([]compFlag, 0, len(defs))
	for _, d := range defs {
		out = append(out, compFlag{Name: d.Name, Arg: strings.ToLower(d.Arg), Doc: shortDoc(d.Doc), Valued: d.takesValue(), Kind: d.Kind, Values: d.Values, Repeat: d.Repeat})
	}
	return out
}

// configCompFlags are the --<section>.<key> overrides.
func configCompFlags() []compFlag {
	// The flags the table declares for every command (--config, --profile)
	// are offered as flags of the command, not again as overrides.
	declared := map[string]bool{}
	for _, d := range configFlagDefs {
		declared[d.Name] = true
	}
	fields := config.Fields(config.Default())
	out := make([]compFlag, 0, len(fields))
	for _, f := range fields {
		if declared[f.Flag] {
			continue
		}
		cf := compFlag{Name: f.Flag, Arg: valueWord(f.Type), Doc: shortDoc(f.Doc), Valued: f.Type != "bool", Values: f.Choices}
		switch {
		case len(f.Choices) > 0:
			cf.Kind = argEnum
		case f.FSPath == "file":
			cf.Kind = argFile
		case f.FSPath == "dir":
			cf.Kind = argDir
		}
		out = append(out, cf)
	}
	return out
}

// valueWord names the value of a setting by its type.
func valueWord(typ string) string {
	switch typ {
	case "int", "float":
		return "number"
	case "list":
		return "list"
	}
	return typ
}

// shortDoc keeps the first sentence of a description, for the one line a
// completion menu has room for.
func shortDoc(doc string) string {
	doc = strings.Join(strings.Fields(doc), " ")
	if i := strings.Index(doc, ". "); i >= 0 {
		doc = doc[:i]
	}
	doc = strings.TrimSuffix(doc, ".")
	if len(doc) > 80 {
		cut := strings.LastIndex(doc[:77], " ")
		if cut < 40 {
			cut = 77
		}
		doc = doc[:cut] + "..."
	}
	return doc
}

// checkFlagKinds checks the flags of the configuration and of every node. A
// name must mean the same thing everywhere (a switch or a flag with a value),
// which the bash script relies on; a mismatch is reported.
func checkFlagKinds(nodes []*compNode, cfg []compFlag) error {
	all := map[string]compFlag{}
	add := func(f compFlag, where string) error {
		if prev, ok := all[f.Name]; ok && prev.Valued != f.Valued {
			return fmt.Errorf("--%s is a switch in one place and takes a value in %s", f.Name, where)
		}
		all[f.Name] = f
		return nil
	}
	for _, f := range cfg {
		if err := add(f, "the configuration"); err != nil {
			return err
		}
	}
	for _, n := range nodes {
		for _, f := range n.Flags {
			if err := add(f, n.Name); err != nil {
				return err
			}
		}
		for _, s := range n.Subs {
			for _, f := range s.Flags {
				if err := add(f, n.Name+" "+s.Name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// completionScript renders the script of one shell.
func completionScript(shell string) ([]byte, error) {
	nodes := completionModel()
	cfg := configCompFlags()
	if err := checkFlagKinds(nodes, cfg); err != nil {
		return nil, err
	}
	var out string
	switch shell {
	case "bash":
		out = bashCompletion(nodes, cfg)
	case "zsh":
		out = zshCompletion(nodes, cfg)
	case "fish":
		out = fishCompletion(nodes, cfg)
	default:
		return nil, fmt.Errorf("no completion script for %q (bash, zsh or fish)", shell)
	}
	return []byte(out), nil
}

// cmdCompletion prints a completion script.
func cmdCompletion(args []string, stdout, stderr io.Writer) int {
	c := lookupCommand("completion")
	if len(args) > 0 && args[0] == "help" {
		fmt.Fprint(stdout, helpText(c, nil))
		return 0
	}
	fs, bind := newFlagSet("completion", stderr)
	var out string
	bind.String(&out, "o")
	operands, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(operands) != 1 {
		fmt.Fprint(stderr, "completion: name one shell: bash, zsh or fish\n\n"+helpText(c, nil))
		return 2
	}
	script, err := completionScript(operands[0])
	if err != nil {
		fmt.Fprintf(stderr, "completion: %v\n", err)
		return 2
	}
	if out == "" {
		_, _ = stdout.Write(script)
		return 0
	}
	if err := os.WriteFile(out, script, 0o644); err != nil { // completion scripts are meant to be world readable
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote %s\n", out)
	return 0
}

// ---------------------------------------------------------------------------
// bash

func bashCompletion(nodes []*compNode, cfg []compFlag) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	valued := map[string]bool{}
	var valuedList []string
	note := func(f compFlag) {
		if f.Valued && !valued[f.long()] {
			valued[f.long()] = true
			valuedList = append(valuedList, f.long())
		}
	}
	for _, f := range cfg {
		note(f)
	}
	for _, n := range nodes {
		for _, f := range n.Flags {
			note(f)
		}
		for _, s := range n.Subs {
			for _, f := range s.Flags {
				note(f)
			}
		}
	}
	sort.Strings(valuedList)

	names := make([]string, 0, len(nodes))
	for _, n := range nodes {
		names = append(names, n.Name)
	}

	w("# bash completion for surfmonkey.\n# Generated by \"surfmonkey completion bash\"; do not edit.\n#\n")
	w("#   source <(surfmonkey completion bash)\n\n")
	w("_surfmonkey_valued=%s\n", bashQuote(strings.Join(valuedList, " ")))
	w("_surfmonkey_config_flags=%s\n\n", bashQuote(strings.Join(flagNames(cfg), " ")))

	b.WriteString(bashHelpers)
	w("_surfmonkey() {\n")
	w("    local cur prev cmd sub subs flags i w config_ok=0\n")
	w("    COMPREPLY=()\n")
	w("    cur=\"${COMP_WORDS[COMP_CWORD]}\"\n")
	w("    prev=\"\"\n")
	w("    [[ $COMP_CWORD -gt 0 ]] && prev=\"${COMP_WORDS[COMP_CWORD-1]}\"\n")
	w("    # bash splits --flag=value at the =; complete the value on its own.\n")
	w("    [[ $cur == \"=\" ]] && cur=\"\"\n")
	w("    [[ $prev == \"=\" ]] && prev=\"${COMP_WORDS[COMP_CWORD-2]}\"\n\n")
	w("    # The command and subcommand are the first words that are neither flags nor their values.\n")
	w("    cmd=\"\"\n    sub=\"\"\n")
	w("    for ((i = 1; i < COMP_CWORD; i++)); do\n")
	w("        w=\"${COMP_WORDS[i]}\"\n")
	w("        case \"$w\" in\n")
	w("        -*)\n")
	w("            if [[ ${COMP_WORDS[i+1]} == \"=\" ]]; then\n")
	w("                i=$((i + 2))\n")
	w("            elif [[ \" $_surfmonkey_valued \" == *\" $w \"* ]]; then\n")
	w("                i=$((i + 1))\n")
	w("            fi\n")
	w("            ;;\n")
	w("        *)\n")
	w("            if [[ -z $cmd ]]; then cmd=\"$w\"; elif [[ -z $sub ]]; then sub=\"$w\"; fi\n")
	w("            ;;\n")
	w("        esac\n")
	w("    done\n\n")

	// aliases
	w("    case \"$cmd\" in\n")
	for _, n := range nodes {
		if len(n.Aliases) > 0 {
			w("    %s) cmd=%s ;;\n", strings.Join(n.Aliases, "|"), n.Name)
		}
	}
	w("    esac\n")
	w("    case \"$cmd\" in\n")
	for _, n := range nodes {
		var arms []string
		for _, s := range n.Subs {
			if len(s.Aliases) > 0 {
				arms = append(arms, fmt.Sprintf("%s) sub=%s ;;", strings.Join(s.Aliases, "|"), s.Name))
			}
		}
		if len(arms) > 0 {
			w("    %s) case \"$sub\" in %s esac ;;\n", n.Name, strings.Join(arms, " "))
		}
	}
	w("    esac\n\n")

	// subcommands, flags, configuration
	w("    case \"$cmd\" in\n")
	for _, n := range nodes {
		if len(n.Subs) > 0 {
			var subs []string
			for _, s := range n.Subs {
				subs = append(subs, s.Name)
			}
			w("    %s) subs=%s ;;\n", n.Name, bashQuote(strings.Join(subs, " ")))
		}
	}
	w("    esac\n")
	w("    case \"$cmd:$sub\" in\n")
	w("    :*) flags=\"--config --help --version\"; config_ok=1 ;;\n")
	for _, n := range nodes {
		for _, s := range n.Subs {
			w("    %s:%s) flags=%s", n.Name, s.Name, bashQuote(strings.Join(flagLongs(s.Flags), " ")))
			if s.Config {
				w("; config_ok=1")
			}
			w(" ;;\n")
		}
		w("    %s:*) flags=%s", n.Name, bashQuote(strings.Join(flagLongs(n.Flags), " ")))
		if n.Config {
			w("; config_ok=1")
		}
		w(" ;;\n")
	}
	w("    esac\n\n")

	// values of the flag before the cursor
	w("    case \"$cmd:$prev\" in\n")
	seen := map[string]bool{}
	for _, n := range nodes {
		for _, f := range nodeFlags(n) {
			if f.Kind != argEnum {
				continue
			}
			key := n.Name + ":" + f.long()
			if seen[key] {
				continue
			}
			seen[key] = true
			w("    %s) COMPREPLY=($(compgen -W %s -- \"$cur\")); return 0 ;;\n", key, bashQuote(strings.Join(f.Values, " ")))
		}
	}
	w("    esac\n")
	w("    case \"$prev\" in\n")
	for _, group := range pathAndEnumArms(nodes, cfg) {
		w("    %s) %s; return 0 ;;\n", strings.Join(group.flags, "|"), group.action)
	}
	w("    esac\n")
	w("    if [[ $prev == -* && \" $_surfmonkey_valued \" == *\" $prev \"* ]]; then\n")
	w("        return 0 # a value nothing can be suggested for\n")
	w("    fi\n\n")

	// flags, subcommands, operands
	w("    if [[ $cur == -* ]]; then\n")
	w("        local all=\"$flags\"\n")
	w("        # The configuration overrides are many; offer them once a letter is typed.\n")
	w("        [[ $config_ok == 1 && ${#cur} -gt 2 ]] && all=\"$all $_surfmonkey_config_flags\"\n")
	w("        COMPREPLY=($(compgen -W \"$all\" -- \"$cur\"))\n")
	w("        return 0\n")
	w("    fi\n")
	w("    if [[ -z $cmd ]]; then\n")
	w("        COMPREPLY=($(compgen -W %s -- \"$cur\"))\n", bashQuote(strings.Join(names, " ")))
	w("        return 0\n")
	w("    fi\n")
	w("    if [[ -z $sub && -n $subs ]]; then\n")
	w("        COMPREPLY=($(compgen -W \"$subs\" -- \"$cur\"))\n")
	w("        return 0\n")
	w("    fi\n")
	w("    case \"$cmd\" in\n")
	for _, n := range nodes {
		if n.Operands == "commands" {
			w("    %s)\n        [[ -z $sub ]] && COMPREPLY=($(compgen -W %s -- \"$cur\"))\n        ;;\n", n.Name, bashQuote(strings.Join(names, " ")))
		}
	}
	w("    esac\n")
	w("    return 0\n")
	w("}\n\n")
	w("complete -F _surfmonkey surfmonkey\n")
	return b.String()
}

// bashHelpers are the two functions the generated script uses to complete
// paths.
const bashHelpers = `_surfmonkey_files() {
    local IFS=$'\n'
    COMPREPLY=($(compgen -f -- "$cur"))
    type compopt >/dev/null 2>&1 && compopt -o filenames 2>/dev/null
}

_surfmonkey_dirs() {
    local IFS=$'\n'
    COMPREPLY=($(compgen -d -- "$cur"))
    type compopt >/dev/null 2>&1 && compopt -o filenames 2>/dev/null
}

`

// armGroup is one case arm of the bash script: the flags it matches and what
// it completes.
type armGroup struct {
	flags  []string
	action string
}

// pathAndEnumArms groups the flags whose values are paths or enumerations of
// the configuration (and the path flags of the commands), so each action is
// written once.
func pathAndEnumArms(nodes []*compNode, cfg []compFlag) []armGroup {
	files := map[string]bool{}
	dirs := map[string]bool{}
	enums := map[string][]string{} // by values
	enumFlags := map[string][]string{}
	collect := func(f compFlag) {
		switch f.Kind {
		case argFile:
			files[f.long()] = true
		case argDir:
			dirs[f.long()] = true
		}
	}
	for _, f := range cfg {
		collect(f)
		if f.Kind == argEnum {
			key := strings.Join(f.Values, " ")
			enums[key] = f.Values
			enumFlags[key] = append(enumFlags[key], f.long())
		}
	}
	for _, n := range nodes {
		for _, f := range nodeFlags(n) {
			collect(f)
		}
	}
	var groups []armGroup
	if len(files) > 0 {
		groups = append(groups, armGroup{flags: sortedKeys(files), action: "_surfmonkey_files"})
	}
	if len(dirs) > 0 {
		groups = append(groups, armGroup{flags: sortedKeys(dirs), action: "_surfmonkey_dirs"})
	}
	keys := make([]string, 0, len(enums))
	for k := range enums {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fl := enumFlags[k]
		sort.Strings(fl)
		groups = append(groups, armGroup{flags: fl, action: fmt.Sprintf("COMPREPLY=($(compgen -W %s -- \"$cur\"))", bashQuote(k))})
	}
	return groups
}

// nodeFlags is every flag of a node and of its subcommands.
func nodeFlags(n *compNode) []compFlag {
	flags := append([]compFlag(nil), n.Flags...)
	for _, s := range n.Subs {
		flags = append(flags, s.Flags...)
	}
	return flags
}

func flagNames(flags []compFlag) []string {
	out := make([]string, 0, len(flags))
	for _, f := range flags {
		out = append(out, f.long())
	}
	return out
}

func flagLongs(flags []compFlag) []string { return flagNames(flags) }

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// bashQuote quotes a word for bash.
func bashQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
