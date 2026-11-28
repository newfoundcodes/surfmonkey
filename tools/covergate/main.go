// Command covergate holds a Go coverage profile to the floors in a JSON file.
//
// A single percentage hides where the tests stopped. This program reads the profile that
// "go test -coverprofile" wrote, groups the statements by package and compares them with
//
//   - a floor for every package that has one ("packages"),
//   - a floor for each of the two groups, the packages that run without a browser ("core") and the ones
//     whose tests need Chromium ("browser"), because a run on a machine without a browser measures the
//     second group at a fraction of what a run with one does, and
//   - a floor for everything together ("total").
//
// It exits with status 1 when something is below its floor. With -summary it also writes the table as
// Markdown (the file named by GITHUB_STEP_SUMMARY, for instance), with -split it writes one profile per
// group so that each can be uploaded with its own flag, and with -ratchet it raises the floors in the
// file to what the profile reached, never lowering one.
//
//	go test -coverprofile=coverage.out ./...
//	go run ./tools/covergate -profile coverage.out -config tools/covergate/floors.json
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Config is the floors file.
type Config struct {
	// Module is the module path that the profile's file names start with. It is read from go.mod when
	// left empty.
	Module string `json:"module,omitempty"`
	// Exclude lists packages that are not measured: generated code, helpers for tests.
	Exclude []string `json:"exclude,omitempty"`
	// Browser lists the packages whose tests need a browser. Every other package is "core".
	Browser []string `json:"browser,omitempty"`
	// Total is the floor of all measured packages together, in percent.
	Total float64 `json:"total"`
	// Groups holds the floors of the "core" and "browser" groups, in percent.
	Groups map[string]float64 `json:"groups"`
	// Packages holds the floor of single packages, in percent.
	Packages map[string]float64 `json:"packages"`
}

// A package pattern is a package path, or a path followed by /... for the package and everything below it.
func matches(patterns []string, pkg string) bool {
	for _, p := range patterns {
		if rest, ok := strings.CutSuffix(p, "/..."); ok {
			if pkg == rest || strings.HasPrefix(pkg, rest+"/") {
				return true
			}
			continue
		}
		if p == pkg {
			return true
		}
	}
	return false
}

type block struct {
	file    string
	stmts   int
	covered bool
}

// Profile is a parsed coverage profile.
type Profile struct {
	Mode   string
	blocks map[string]*block // keyed by file and range: the same block listed twice counts once
	order  []string
}

// ParseProfile reads the text format of "go test -coverprofile".
func ParseProfile(r io.Reader) (*Profile, error) {
	p := &Profile{blocks: map[string]*block{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		if mode, ok := strings.CutPrefix(text, "mode:"); ok {
			p.Mode = strings.TrimSpace(mode)
			continue
		}
		fields := strings.Fields(text)
		if len(fields) != 3 {
			return nil, fmt.Errorf("line %d: want \"file:range statements count\", got %q", line, text)
		}
		colon := strings.LastIndex(fields[0], ":")
		if colon < 1 {
			return nil, fmt.Errorf("line %d: no file name in %q", line, fields[0])
		}
		var stmts, count int
		if _, err := fmt.Sscanf(fields[1], "%d", &stmts); err != nil {
			return nil, fmt.Errorf("line %d: statements %q: %w", line, fields[1], err)
		}
		if _, err := fmt.Sscanf(fields[2], "%d", &count); err != nil {
			return nil, fmt.Errorf("line %d: count %q: %w", line, fields[2], err)
		}
		b, seen := p.blocks[fields[0]]
		if !seen {
			b = &block{file: fields[0][:colon], stmts: stmts}
			p.blocks[fields[0]] = b
			p.order = append(p.order, fields[0])
		}
		b.covered = b.covered || count > 0
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if p.Mode == "" {
		return nil, errors.New("not a coverage profile: there is no mode line")
	}
	return p, nil
}

// Stats counts statements.
type Stats struct {
	Statements int
	Covered    int
}

// Percent is the share of statements that ran. A set without statements is fully covered.
func (s Stats) Percent() float64 {
	if s.Statements == 0 {
		return 100
	}
	return 100 * float64(s.Covered) / float64(s.Statements)
}

func (s *Stats) add(b *block) {
	s.Statements += b.stmts
	if b.covered {
		s.Covered += b.stmts
	}
}

// Row is one package of a report.
type Row struct {
	Package string
	Group   string
	Stats
	Floor float64 // 0 when the package has none
}

// Report is the result of holding a profile to a config.
type Report struct {
	Rows       []Row
	Groups     map[string]Stats
	Total      Stats
	Violations []string
}

// packageOf maps the file name of a block to its package path relative to the module.
func packageOf(file, module string) string {
	dir := path.Dir(file)
	if module != "" {
		if rest, ok := strings.CutPrefix(dir, module+"/"); ok {
			return rest
		}
		if dir == module {
			return "."
		}
	}
	return dir
}

// Evaluate holds the profile to the floors.
func Evaluate(p *Profile, cfg *Config) *Report {
	byPkg := map[string]*Stats{}
	for _, key := range p.order {
		b := p.blocks[key]
		pkg := packageOf(b.file, cfg.Module)
		if matches(cfg.Exclude, pkg) {
			continue
		}
		if byPkg[pkg] == nil {
			byPkg[pkg] = &Stats{}
		}
		byPkg[pkg].add(b)
	}
	rep := &Report{Groups: map[string]Stats{"core": {}, "browser": {}}}
	names := make([]string, 0, len(byPkg))
	for name := range byPkg {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		st := *byPkg[name]
		group := "core"
		if matches(cfg.Browser, name) {
			group = "browser"
		}
		row := Row{Package: name, Group: group, Stats: st, Floor: floorOf(cfg.Packages, name)}
		rep.Rows = append(rep.Rows, row)
		g := rep.Groups[group]
		g.Statements += st.Statements
		g.Covered += st.Covered
		rep.Groups[group] = g
		rep.Total.Statements += st.Statements
		rep.Total.Covered += st.Covered
		if row.Floor > 0 && below(st.Percent(), row.Floor) {
			rep.Violations = append(rep.Violations, fmt.Sprintf("%s is at %.1f%%, below its floor of %.1f%%", name, st.Percent(), row.Floor))
		}
	}
	for _, group := range []string{"core", "browser"} {
		if min, ok := cfg.Groups[group]; ok && rep.Groups[group].Statements > 0 && below(rep.Groups[group].Percent(), min) {
			rep.Violations = append(rep.Violations, fmt.Sprintf("the %s packages are at %.1f%%, below their floor of %.1f%%", group, rep.Groups[group].Percent(), min))
		}
	}
	if cfg.Total > 0 && below(rep.Total.Percent(), cfg.Total) {
		rep.Violations = append(rep.Violations, fmt.Sprintf("all packages together are at %.1f%%, below the floor of %.1f%%", rep.Total.Percent(), cfg.Total))
	}
	// A floor for a package that is not in the profile means the package was renamed or lost its tests.
	for name := range cfg.Packages {
		if _, ok := byPkg[name]; !ok && !matches(cfg.Exclude, name) {
			rep.Violations = append(rep.Violations, fmt.Sprintf("%s has a floor but no statements in the profile (renamed, removed, or its tests did not run)", name))
		}
	}
	sort.Strings(rep.Violations)
	return rep
}

func floorOf(floors map[string]float64, pkg string) float64 { return floors[pkg] }

// below compares at the precision the table prints, so that a package shown as 80.0% passes a floor of 80.0.
func below(got, floor float64) bool {
	return math.Round(got*10)/10 < floor
}

// Text renders the report as a table for a terminal.
func (r *Report) Text() string {
	var b strings.Builder
	width := len("package")
	for _, row := range r.Rows {
		width = max(width, len(row.Package))
	}
	fmt.Fprintf(&b, "%-*s  %-7s %7s %8s %7s %7s\n", width, "package", "group", "stmts", "covered", "cover", "floor")
	for _, row := range r.Rows {
		floor := "-"
		if row.Floor > 0 {
			floor = fmt.Sprintf("%.1f%%", row.Floor)
		}
		fmt.Fprintf(&b, "%-*s  %-7s %7d %8d %6.1f%% %7s\n", width, row.Package, row.Group, row.Statements, row.Covered, row.Percent(), floor)
	}
	return b.String()
}

// Summary renders the report as Markdown.
func (r *Report) Summary(cfg *Config) string {
	var b strings.Builder
	b.WriteString("### Coverage\n\n")
	b.WriteString("| | Statements | Covered | Cover | Floor |\n|---|---:|---:|---:|---:|\n")
	for _, group := range []string{"core", "browser"} {
		g := r.Groups[group]
		fmt.Fprintf(&b, "| %s packages | %d | %d | %.1f%% | %s |\n", group, g.Statements, g.Covered, g.Percent(), floorText(cfg.Groups[group]))
	}
	fmt.Fprintf(&b, "| **all** | %d | %d | **%.1f%%** | %s |\n\n", r.Total.Statements, r.Total.Covered, r.Total.Percent(), floorText(cfg.Total))
	if len(r.Violations) == 0 {
		b.WriteString("Every package and group is at or above its floor.\n\n")
	} else {
		b.WriteString("**Below the floor:**\n\n")
		for _, v := range r.Violations {
			fmt.Fprintf(&b, "- %s\n", v)
		}
		b.WriteString("\n")
	}
	b.WriteString("<details><summary>Packages</summary>\n\n| Package | Group | Cover | Floor |\n|---|---|---:|---:|\n")
	for _, row := range r.Rows {
		fmt.Fprintf(&b, "| `%s` | %s | %.1f%% | %s |\n", row.Package, row.Group, row.Percent(), floorText(row.Floor))
	}
	b.WriteString("\n</details>\n")
	return b.String()
}

func floorText(f float64) string {
	if f <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", f)
}

// Ratchet raises every floor to what the profile reached, less slack so that a small change does not trip
// it, rounded down to a tenth. A floor is never lowered. Packages without a floor get one when they have
// at least minStatements statements.
func Ratchet(rep *Report, cfg *Config, slack float64, minStatements int) {
	if cfg.Packages == nil {
		cfg.Packages = map[string]float64{}
	}
	if cfg.Groups == nil {
		cfg.Groups = map[string]float64{}
	}
	raise := func(old, got float64) float64 {
		next := math.Floor((got-slack)*10) / 10
		if next < 0 {
			next = 0
		}
		return math.Max(old, next)
	}
	for _, row := range rep.Rows {
		if _, has := cfg.Packages[row.Package]; !has && row.Statements < minStatements {
			continue
		}
		cfg.Packages[row.Package] = raise(cfg.Packages[row.Package], row.Percent())
	}
	for _, group := range []string{"core", "browser"} {
		if g := rep.Groups[group]; g.Statements > 0 {
			cfg.Groups[group] = raise(cfg.Groups[group], g.Percent())
		}
	}
	cfg.Total = raise(cfg.Total, rep.Total.Percent())
}

// Split writes the blocks of the profile into one file per group, in the same format, so that each can be
// uploaded on its own.
func Split(p *Profile, cfg *Config, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	type target struct {
		file *os.File
		out  *bufio.Writer
	}
	targets := map[string]*target{}
	// closeAll closes every file and reports the first failure, which is the only way to learn that a write did not
	// reach the disk.
	closeAll := func() error {
		var first error
		for _, t := range targets {
			if err := t.file.Close(); err != nil && first == nil {
				first = err
			}
		}
		return first
	}
	for _, group := range []string{"core", "browser"} {
		f, err := os.Create(filepath.Join(dir, group+".out"))
		if err != nil {
			_ = closeAll()
			return err
		}
		t := &target{file: f, out: bufio.NewWriter(f)}
		targets[group] = t
		fmt.Fprintf(t.out, "mode: %s\n", p.Mode)
	}
	for _, key := range p.order {
		b := p.blocks[key]
		pkg := packageOf(b.file, cfg.Module)
		if matches(cfg.Exclude, pkg) {
			continue
		}
		group := "core"
		if matches(cfg.Browser, pkg) {
			group = "browser"
		}
		count := 0
		if b.covered {
			count = 1
		}
		fmt.Fprintf(targets[group].out, "%s %d %d\n", key, b.stmts, count)
	}
	for _, t := range targets {
		if err := t.out.Flush(); err != nil {
			_ = closeAll()
			return err
		}
	}
	return closeAll()
}

func moduleOf(gomod string) (string, error) {
	data, err := os.ReadFile(gomod)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("%s has no module line", gomod)
}

func loadConfig(file string) (*Config, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var cfg Config
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	for group := range cfg.Groups {
		if group != "core" && group != "browser" {
			return nil, fmt.Errorf("%s: groups has %q; the groups are core and browser", file, group)
		}
	}
	return &cfg, nil
}

func saveConfig(file string, cfg *Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(file, append(data, '\n'), 0o644)
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("covergate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "coverage.out", "coverage profile written by go test -coverprofile")
	config := fs.String("config", "tools/covergate/floors.json", "floors file")
	gomod := fs.String("gomod", "go.mod", "go.mod to read the module path from when the floors file has none")
	summary := fs.String("summary", "", "append a Markdown summary to this file (GITHUB_STEP_SUMMARY, for instance)")
	split := fs.String("split", "", "write core.out and browser.out into this directory")
	ratchet := fs.Bool("ratchet", false, "raise the floors in the config to what the profile reached instead of checking them")
	slack := fs.Float64("slack", 1.0, "with -ratchet: points left between the coverage reached and the new floor")
	minStmts := fs.Int("min-statements", 50, "with -ratchet: smallest package that gets a floor of its own")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := loadConfig(*config)
	if err != nil {
		fmt.Fprintln(stderr, "covergate:", err)
		return 2
	}
	if cfg.Module == "" {
		if cfg.Module, err = moduleOf(*gomod); err != nil {
			fmt.Fprintln(stderr, "covergate:", err)
			return 2
		}
	}
	f, err := os.Open(*profile)
	if err != nil {
		fmt.Fprintln(stderr, "covergate:", err)
		return 2
	}
	prof, err := ParseProfile(f)
	_ = f.Close() // read only: there is nothing to lose
	if err != nil {
		fmt.Fprintf(stderr, "covergate: %s: %v\n", *profile, err)
		return 2
	}
	rep := Evaluate(prof, cfg)
	fmt.Fprint(stdout, rep.Text())
	fmt.Fprintf(stdout, "\ncore %.1f%%   browser %.1f%%   all %.1f%%\n", rep.Groups["core"].Percent(), rep.Groups["browser"].Percent(), rep.Total.Percent())
	if *split != "" {
		if err := Split(prof, cfg, *split); err != nil {
			fmt.Fprintln(stderr, "covergate:", err)
			return 2
		}
	}
	if *summary != "" {
		out, err := os.OpenFile(*summary, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintln(stderr, "covergate:", err)
			return 2
		}
		_, werr := io.WriteString(out, rep.Summary(cfg))
		if cerr := out.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			fmt.Fprintln(stderr, "covergate:", werr)
			return 2
		}
	}
	if *ratchet {
		Ratchet(rep, cfg, *slack, *minStmts)
		module := cfg.Module
		if cfg.Module == moduleFromFile(*gomod) {
			cfg.Module = "" // the file does not repeat what go.mod says
		}
		err := saveConfig(*config, cfg)
		cfg.Module = module
		if err != nil {
			fmt.Fprintln(stderr, "covergate:", err)
			return 2
		}
		fmt.Fprintf(stdout, "\nfloors in %s raised to what the profile reached (less %.1f points of slack)\n", *config, *slack)
		return 0
	}
	if len(rep.Violations) > 0 {
		fmt.Fprintln(stderr, "\ncovergate: coverage is below the floors:")
		for _, v := range rep.Violations {
			fmt.Fprintln(stderr, "  -", v)
		}
		fmt.Fprintf(stderr, "\nAdd tests, or, for a change that really removes tested code, lower the floor in %s and say why in the pull request.\n", *config)
		return 1
	}
	fmt.Fprintln(stdout, "covergate: every package and group is at or above its floor")
	return 0
}

func moduleFromFile(gomod string) string {
	m, _ := moduleOf(gomod)
	return m
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
