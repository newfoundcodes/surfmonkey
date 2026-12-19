package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/newfoundcodes/surfmonkey/tools/internal/platforms"
)

// Binary is one binary that a build made.
type Binary struct {
	Target string `json:"target"` // linux/amd64
	File   string `json:"file"`   // dist/surfmonkey-linux-amd64/surfmonkey
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Report is what a build made, and from what.
type Report struct {
	Version  string   `json:"version"` // what was stamped into the binaries
	Commit   string   `json:"commit"`
	Go       string   `json:"go"`      // the release of Go that built them: another one makes other bytes
	Bundled  bool     `json:"bundled"` // the browser is embedded
	Builder  string   `json:"builder"` // the machine, os/arch: told, and not compared
	Binaries []Binary `json:"binaries"`
}

var (
	versionRE = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$`)
	commitRE  = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
	goRE      = regexp.MustCompile(`^go[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:(?:rc|beta)[0-9]+)?$`)
	targetRE  = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9]+$`)
	fileRE    = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	sha256RE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// maxReport caps what is read of a report: it comes from another job.
const maxReport = 1 << 20

// nameRE is what a name of platforms is made of: all, embedded, slim, an operating system.
var nameRE = regexp.MustCompile(`^[a-z0-9]+$`)

// parseTargets reads the platforms to build, separated by commas or spaces. Each is os/arch, or a name that scripts/platforms of the
// checkout gives a meaning (all, embedded, slim, an operating system), so that what the tool builds by default is what the
// list says and not what a copy of it says.
func parseTargets(spec, repo string) ([]string, error) {
	var targets []string
	seen := map[string]bool{}
	add := func(t string) {
		if !seen[t] {
			seen[t] = true
			targets = append(targets, t)
		}
	}
	var list platforms.List
	for _, t := range strings.FieldsFunc(spec, func(r rune) bool { return r == ',' || r == ' ' }) {
		if targetRE.MatchString(t) {
			add(t)
			continue
		}
		if !nameRE.MatchString(t) {
			return nil, fmt.Errorf("%q is not a platform, os/arch", t)
		}
		if list == nil {
			l, err := platforms.Read(repo)
			if err != nil {
				return nil, fmt.Errorf("%q is not os/arch, and a name of platforms is read from %s: %w", t, platforms.File, err)
			}
			list = l
		}
		chosen := list.Select(t)
		if len(chosen) == 0 {
			return nil, fmt.Errorf("%q is not os/arch, and %s has no platform of that name (all, embedded, slim or an operating system)", t, platforms.File)
		}
		for _, p := range chosen {
			add(p.String())
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("no platform to build")
	}
	return targets, nil
}

// validate checks a report the way a file that another job wrote is checked, with a message that says which part is wrong.
func (r Report) validate() error {
	switch {
	case !versionRE.MatchString(r.Version):
		return fmt.Errorf("the version %q is not a version", r.Version)
	case !commitRE.MatchString(r.Commit):
		return fmt.Errorf("the commit %q is not a full hash", r.Commit)
	case !goRE.MatchString(r.Go):
		return fmt.Errorf("the Go release %q is not a release of Go", r.Go)
	case !targetRE.MatchString(r.Builder):
		return fmt.Errorf("the builder %q is not os/arch", r.Builder)
	case len(r.Binaries) == 0:
		return errors.New("the report has no binary")
	}
	seen := map[string]bool{}
	for _, b := range r.Binaries {
		switch {
		case !targetRE.MatchString(b.Target):
			return fmt.Errorf("the target %q is not os/arch", b.Target)
		case seen[b.Target]:
			return fmt.Errorf("the target %s is in the report twice", b.Target)
		case !fileRE.MatchString(b.File) || path.IsAbs(b.File) || strings.Contains(b.File, ".."):
			return fmt.Errorf("the file %q of %s is not a path inside the checkout", b.File, b.Target)
		case !sha256RE.MatchString(b.SHA256):
			return fmt.Errorf("the hash %q of %s is not a SHA-256", b.SHA256, b.Target)
		case b.Size <= 0:
			return fmt.Errorf("the size of %s is %d", b.Target, b.Size)
		}
		seen[b.Target] = true
	}
	return nil
}

func readReport(file string) (Report, error) {
	f, err := os.Open(file)
	if err != nil {
		return Report{}, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxReport+1))
	if err != nil {
		return Report{}, err
	}
	if len(data) > maxReport {
		return Report{}, fmt.Errorf("the report is more than %d bytes", maxReport)
	}
	var r Report
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Report{}, fmt.Errorf("not a report: %w", err)
	}
	if dec.More() {
		return Report{}, errors.New("not a report: there is more after it")
	}
	return r, r.validate()
}

// writeReport writes DIR/report.json.
func writeReport(dir string, r Report) error {
	if err := r.validate(); err != nil {
		return fmt.Errorf("the report that was built is wrong: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "report.json"), append(data, '\n'), 0o644)
}

// text says what a build made, one binary a line.
func (r Report) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s built %s (commit %.12s, %s, %s)\n", r.Builder, r.Version, r.Commit, r.Go, flavour(r.Bundled))
	for _, bin := range r.Binaries {
		fmt.Fprintf(&b, "  %-14s %s  %d bytes\n", bin.Target, bin.SHA256, bin.Size)
	}
	return b.String()
}

func flavour(bundled bool) string {
	if bundled {
		return "with the browser"
	}
	return "slim"
}

// ---------------------------------------------------------------------------

// input is a report to compare, and what to call it.
type input struct {
	name   string
	report Report
}

// row is what the builds made for one platform: a hash each, or none when a build has no binary for it.
type row struct {
	target string
	hashes []string
	same   bool
}

// comparison is what the reports say, side by side.
type comparison struct {
	names  []string
	header Report // what they have in common
	rows   []row
}

// compare puts the reports side by side. Reports of builds that are not meant to be the same, because they are of another commit,
// version, Go release or flavour, are refused: their hashes would differ for the right reasons.
func compare(inputs []input) (comparison, error) {
	if len(inputs) < 2 {
		return comparison{}, errors.New("a comparison needs two reports")
	}
	first := inputs[0].report
	for _, in := range inputs[1:] {
		r := in.report
		var diffs []string
		if r.Commit != first.Commit {
			diffs = append(diffs, fmt.Sprintf("the commit (%.12s and %.12s)", first.Commit, r.Commit))
		}
		if r.Version != first.Version {
			diffs = append(diffs, fmt.Sprintf("the version (%s and %s)", first.Version, r.Version))
		}
		if r.Go != first.Go {
			diffs = append(diffs, fmt.Sprintf("the Go release (%s and %s)", first.Go, r.Go))
		}
		if r.Bundled != first.Bundled {
			diffs = append(diffs, "whether the browser is embedded")
		}
		if len(diffs) > 0 {
			return comparison{}, fmt.Errorf("%s and %s are not of the same build, they differ in %s: bytes are only the same for the same inputs", inputs[0].name, in.name, strings.Join(diffs, ", "))
		}
	}
	c := comparison{header: first}
	seen := map[string]bool{}
	var targets []string
	for _, in := range inputs {
		c.names = append(c.names, in.name)
		for _, b := range in.report.Binaries {
			if !seen[b.Target] {
				seen[b.Target] = true
				targets = append(targets, b.Target)
			}
		}
	}
	sort.Strings(targets)
	for _, t := range targets {
		r := row{target: t, same: true}
		for _, in := range inputs {
			hash := ""
			for _, b := range in.report.Binaries {
				if b.Target == t {
					hash = b.SHA256
				}
			}
			r.hashes = append(r.hashes, hash)
			if hash == "" || hash != r.hashes[0] {
				r.same = false
			}
		}
		c.rows = append(c.rows, r)
	}
	return c, nil
}

func (c comparison) identical() bool {
	for _, r := range c.rows {
		if !r.same {
			return false
		}
	}
	return len(c.rows) > 0
}

func (c comparison) differing() []string {
	var targets []string
	for _, r := range c.rows {
		if !r.same {
			targets = append(targets, r.target)
		}
	}
	return targets
}

func short(hash string) string {
	if hash == "" {
		return "(none)"
	}
	return hash[:16]
}

func verdict(same bool) string {
	if same {
		return "identical"
	}
	return "DIFFERENT"
}

func (c comparison) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s, commit %.12s, %s, %s\n", c.header.Version, c.header.Commit, c.header.Go, flavour(c.header.Bundled))
	for i, n := range c.names {
		fmt.Fprintf(&b, "  %c  %s\n", 'a'+i, n)
	}
	for _, r := range c.rows {
		fmt.Fprintf(&b, "%-14s", r.target)
		for _, h := range r.hashes {
			fmt.Fprintf(&b, " %-17s", short(h))
		}
		fmt.Fprintf(&b, " %s\n", verdict(r.same))
	}
	if c.identical() {
		fmt.Fprintf(&b, "all %d binaries are the same in every build\n", len(c.rows))
	} else {
		fmt.Fprintf(&b, "%d of %d binaries differ: %s\n", len(c.differing()), len(c.rows), strings.Join(c.differing(), ", "))
	}
	return b.String()
}

func (c comparison) markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "### Reproducible build\n\n`%s`, commit `%.12s`, %s, %s.\n\n", c.header.Version, c.header.Commit, c.header.Go, flavour(c.header.Bundled))
	b.WriteString("| Platform |")
	for i := range c.names {
		fmt.Fprintf(&b, " %c |", 'a'+i)
	}
	b.WriteString(" Result |\n| --- |")
	for range c.names {
		b.WriteString(" --- |")
	}
	b.WriteString(" --- |\n")
	for _, r := range c.rows {
		fmt.Fprintf(&b, "| `%s` |", r.target)
		for _, h := range r.hashes {
			fmt.Fprintf(&b, " `%s` |", short(h))
		}
		fmt.Fprintf(&b, " %s |\n", verdict(r.same))
	}
	b.WriteString("\n")
	for i, n := range c.names {
		fmt.Fprintf(&b, "- **%c**: %s\n", 'a'+i, n)
	}
	b.WriteString("\n")
	return b.String()
}
