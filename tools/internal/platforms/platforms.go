// Package platforms reads scripts/platforms, the one list of the platforms that Surfmonkey is built for, and writes from it the
// parts of the workflows that spell them, so that a platform is added in one place and the tests say what else it needs.
//
// scripts/build.sh reads the same file with awk, and the tests of tools/ciconfig hold the two readers to each other.
package platforms

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// File is where the list is kept, relative to the root of the repository.
const File = "scripts/platforms"

// Kind is what the binary of a platform carries.
type Kind string

const (
	// Embedded binaries carry the browser that internal/bundled/browsers.lock.json pins for the platform.
	Embedded Kind = "embedded"
	// Slim binaries carry none: they run the browser that the system has.
	Slim Kind = "slim"
)

// All is the name that stands for every platform of the list.
const All = "all"

// Platform is a line of the list.
type Platform struct {
	OS, Arch string
	Kind     Kind
}

// String is the platform as Go and scripts/build.sh write it: linux/amd64.
func (p Platform) String() string { return p.OS + "/" + p.Arch }

// Dash is the platform as the names of files and archives write it: linux-amd64.
func (p Platform) Dash() string { return p.OS + "-" + p.Arch }

// List is the platforms of the file, in its order.
type List []Platform

var linePattern = regexp.MustCompile(`^([a-z0-9]+)/([a-z0-9]+)\s+(\S+)$`)

// Read reads the list of the repository at root.
func Read(root string) (List, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(File)))
	if err != nil {
		return nil, err
	}
	l, err := Parse(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", File, err)
	}
	return l, nil
}

// Parse reads a list: one os/arch and its kind per line, blank lines and lines that start with # ignored. A platform that is
// named twice, a kind that is not known and a list with no embedded platform are errors, since each of them would be built
// differently by what reads the file and by what a person expects of it.
func Parse(src string) (List, error) {
	var l List
	seen := map[string]int{}
	for i, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := linePattern.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("line %d: %q is not os/arch followed by embedded or slim", i+1, line)
		}
		p := Platform{OS: m[1], Arch: m[2], Kind: Kind(m[3])}
		if p.Kind != Embedded && p.Kind != Slim {
			return nil, fmt.Errorf("line %d: %q is not a kind of build, it is embedded or slim", i+1, m[3])
		}
		if first, dup := seen[p.String()]; dup {
			return nil, fmt.Errorf("line %d: %s is already on line %d", i+1, p, first)
		}
		seen[p.String()] = i + 1
		l = append(l, p)
	}
	if len(l.Select(string(Embedded))) == 0 {
		return nil, errors.New("no platform is embedded, and a build with no platform builds those")
	}
	return l, nil
}

// Select returns the platforms that a name stands for: all of them, the platforms of a kind (embedded, slim), the platforms of
// an operating system (darwin), or one of them (darwin/arm64). It returns nothing for a name that stands for none.
func (l List) Select(name string) List {
	var out List
	for _, p := range l {
		if name == All || name == string(p.Kind) || name == p.OS || name == p.String() {
			out = append(out, p)
		}
	}
	return out
}

// Strings are the platforms as os/arch.
func (l List) Strings() []string {
	out := make([]string, len(l))
	for i, p := range l {
		out[i] = p.String()
	}
	return out
}

// OSes are the operating systems of the list, each once, in the order of their first platform.
func (l List) OSes() []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range l {
		if !seen[p.OS] {
			seen[p.OS] = true
			out = append(out, p.OS)
		}
	}
	return out
}

// Arches are the architectures of the platforms of an operating system, in the order of the list.
func (l List) Arches(os string) []string {
	chosen := l.Select(os)
	out := make([]string, 0, len(chosen))
	for _, p := range chosen {
		out = append(out, p.Arch)
	}
	return out
}

// Entry is the line that stands for a platform in the matrix of a workflow.
func Entry(p Platform) string {
	return fmt.Sprintf("- { goos: %s, goarch: %s }", p.OS, p.Arch)
}

// The matrices of the workflows that are written from the list are the lines between two comments:
//
//	# platforms:start embedded
//	- { goos: linux, goarch: amd64 }
//	# platforms:end
//
// and the name after start is what Select takes. A text after the name is for the reader.
var (
	startPattern = regexp.MustCompile(`^(\s*)#\s*platforms:start\s+(\S+)(\s.*)?$`)
	endPattern   = regexp.MustCompile(`^\s*#\s*platforms:end\s*$`)
)

// Block is a part of a file that is written from the list.
type Block struct {
	Name       string // what Select takes
	Start, End int    // the lines of the two comments, counted from zero
	Indent     string // the indentation of the first, which the entries get
}

// Blocks finds the parts of a text that are written from the list.
func Blocks(text string) ([]Block, error) {
	var blocks []Block
	var open *Block
	for i, line := range strings.Split(text, "\n") {
		switch {
		case startPattern.MatchString(line):
			if open != nil {
				return nil, fmt.Errorf("line %d: platforms:start inside the block that starts on line %d", i+1, open.Start+1)
			}
			m := startPattern.FindStringSubmatch(line)
			open = &Block{Name: m[2], Start: i, Indent: m[1]}
		case endPattern.MatchString(line):
			if open == nil {
				return nil, fmt.Errorf("line %d: platforms:end with no platforms:start", i+1)
			}
			open.End = i
			blocks = append(blocks, *open)
			open = nil
		}
	}
	if open != nil {
		return nil, fmt.Errorf("line %d: platforms:start is never closed by platforms:end", open.Start+1)
	}
	return blocks, nil
}

// Rewrite writes the blocks of a text from the list: it returns the text with every block as it should be. A block that
// names nothing that the list has is an error, since it would write an empty matrix, which a workflow reads as no jobs.
func Rewrite(text string, l List) (string, error) {
	blocks, err := Blocks(text)
	if err != nil {
		return "", err
	}
	lines := strings.Split(text, "\n")
	// Back to front, so that the numbers of the lines of the blocks that are left stay what they are.
	for i := len(blocks) - 1; i >= 0; i-- {
		b := blocks[i]
		chosen := l.Select(b.Name)
		if len(chosen) == 0 {
			return "", fmt.Errorf("line %d: %q names no platform of %s", b.Start+1, b.Name, File)
		}
		entries := make([]string, 0, len(chosen))
		for _, p := range chosen {
			entries = append(entries, b.Indent+Entry(p))
		}
		rewritten := append(append(append([]string{}, lines[:b.Start+1]...), entries...), lines[b.End:]...)
		lines = rewritten
	}
	return strings.Join(lines, "\n"), nil
}

// Mismatch is a file whose blocks are not what the list says.
type Mismatch struct {
	Path string // relative to the root, with slashes
	Want string // the first line that differs, as it should be
	Got  string // and as it is
	Line int    // its number, from one
}

func (m Mismatch) String() string {
	return fmt.Sprintf("%s:%d is %q and the list says %q", m.Path, m.Line, strings.TrimSpace(m.Got), strings.TrimSpace(m.Want))
}

// Workflows is the folder of the files that have blocks, relative to the root of the repository.
const Workflows = ".github/workflows"

// Sync writes the blocks of the workflows of the repository at root, or only looks when write is false. It returns the files
// that were not what the list says and, with write, are now.
func Sync(root string, write bool) ([]Mismatch, int, error) {
	l, err := Read(root)
	if err != nil {
		return nil, 0, err
	}
	files, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(Workflows), "*.yml"))
	if err != nil {
		return nil, 0, err
	}
	var out []Mismatch
	blocks := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, 0, err
		}
		rel := Workflows + "/" + filepath.Base(f)
		found, err := Blocks(string(b))
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", rel, err)
		}
		blocks += len(found)
		if len(found) == 0 {
			continue
		}
		next, err := Rewrite(string(b), l)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", rel, err)
		}
		if next == string(b) {
			continue
		}
		out = append(out, firstDifference(rel, string(b), next))
		if write {
			info, err := os.Stat(f)
			if err != nil {
				return nil, 0, err
			}
			if err := os.WriteFile(f, []byte(next), info.Mode().Perm()); err != nil {
				return nil, 0, err
			}
		}
	}
	return out, blocks, nil
}

// firstDifference describes where two texts first differ.
func firstDifference(path, got, want string) Mismatch {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return Mismatch{Path: path, Line: i + 1, Got: gl, Want: wl}
		}
	}
	return Mismatch{Path: path, Line: 1}
}
