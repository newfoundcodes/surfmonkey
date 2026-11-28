// Package golden keeps what the visual tests compare the output of the server with.
//
// The output that a browser makes of a page (the pixels of a screenshot, the text and the breaks of a printed
// document) is one of the things that change when the browser does. A golden is the output of one browser version
// for one fixed page, kept in the repository. A test that finds the output different from its golden fails, and a
// person looks at the picture of the difference and decides whether Chromium changed or Surfmonkey broke.
//
// The goldens of a browser are in the directory of its major version, chrome-153 for 153.0.7632.46: a new patch of
// a major version is held to the goldens of that version, within the tolerance of the screenshots, and a new major
// version starts a set of its own (written with SURFMONKEY_VISUAL=update, together with a report of how far each
// golden is from the one of the version before).
//
// The mode comes from the environment:
//
//	(unset)   Compare with the goldens of the version of the browser; skip when there are none.
//	require   As above, but a version without goldens fails.
//	update    Write the goldens of the version of the browser.
//	auto      Compare when the major version has goldens (as require does), write them when it has none. The
//	          weekly browser update uses this: a new patch is held to the goldens that there are, and a new major
//	          version gets a set that goes into the pull request, with the report of how far it is from the last.
//
// SURFMONKEY_VISUAL_OUT names the directory that receives what the browser made when it differs from a golden, and
// the picture of the difference; it defaults to _out in the directory of the goldens.
package golden

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	// The decoders of the formats that a screenshot can be in.
	_ "image/jpeg"

	_ "golang.org/x/image/webp"
)

// Mode is what a run does with the goldens.
type Mode int

const (
	// ModeCompare holds the output to the goldens of the version of the browser, and skips when it has none.
	ModeCompare Mode = iota
	// ModeRequire is ModeCompare, except that a version without goldens fails.
	ModeRequire
	// ModeUpdate writes the goldens.
	ModeUpdate
	// ModeAuto is ModeRequire for a version that has goldens and ModeUpdate for one that has none.
	ModeAuto
)

// Environment variables.
const (
	EnvMode = "SURFMONKEY_VISUAL"
	EnvOut  = "SURFMONKEY_VISUAL_OUT"
)

// ModeFromEnv reads SURFMONKEY_VISUAL.
func ModeFromEnv() Mode {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvMode))) {
	case "require", "required":
		return ModeRequire
	case "update", "write":
		return ModeUpdate
	case "auto":
		return ModeAuto
	}
	return ModeCompare
}

var majorRe = regexp.MustCompile(`(\d+)\.\d+`)

// Major returns the major version of a browser from its product string ("HeadlessChrome/153.0.7632.46") or its
// version ("153.0.7632.46").
func Major(product string) (int, bool) {
	m := majorRe.FindStringSubmatch(product)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

// Suite is the goldens of one browser version.
type Suite struct {
	Mode  Mode
	Major int
	// Dir holds the goldens, Out receives the output that differs from them.
	Dir, Out string
	// root is the directory of the sets of all versions.
	root string
}

// Open returns the goldens of the browser that the product string describes, kept in the directories under root. It
// skips the test when the goldens cannot be used: on a system other than Linux, where fonts and the smoothing of
// edges are the system's, or for a version that has none (unless the mode is require or update).
func Open(t testing.TB, root, product string) *Suite {
	t.Helper()
	mode := ModeFromEnv()
	major, ok := Major(product)
	if !ok {
		t.Fatalf("the browser did not say its version: %q", product)
	}
	if runtime.GOOS != "linux" {
		t.Skipf("the goldens are for Linux: the fonts and the smoothing of edges are the system's elsewhere (%s)", runtime.GOOS)
	}
	s := &Suite{Mode: mode, Major: major, root: root, Dir: filepath.Join(root, fmt.Sprintf("chrome-%d", major))}
	s.Out = os.Getenv(EnvOut)
	if s.Out == "" {
		s.Out = filepath.Join(root, "_out")
	}
	s.Out = filepath.Join(s.Out, fmt.Sprintf("chrome-%d", major))
	if mode == ModeAuto {
		mode = ModeRequire
		if _, err := os.Stat(s.Dir); err != nil {
			mode = ModeUpdate
		}
		s.Mode = mode
	}
	switch _, err := os.Stat(s.Dir); {
	case mode == ModeUpdate:
		if err := os.MkdirAll(s.Dir, 0o755); err != nil {
			t.Fatalf("make the directory of the goldens: %v", err)
		}
	case err != nil && mode == ModeRequire:
		t.Fatalf("there are no goldens for Chrome %d in %s: write them with SURFMONKEY_VISUAL=update (make visual-update) and commit them", major, s.Dir)
	case err != nil:
		t.Skipf("there are no goldens for Chrome %d in %s (SURFMONKEY_VISUAL=update, or make visual-update, writes them)", major, s.Dir)
	}
	return s
}

// previous is the directory of the goldens of the newest version before this one, or "".
func (s *Suite) previous() string {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return ""
	}
	var older []int
	for _, e := range entries {
		if n, ok := strings.CutPrefix(e.Name(), "chrome-"); ok && e.IsDir() {
			if v, err := strconv.Atoi(n); err == nil && v < s.Major {
				older = append(older, v)
			}
		}
	}
	if len(older) == 0 {
		return ""
	}
	sort.Ints(older)
	return filepath.Join(s.root, fmt.Sprintf("chrome-%d", older[len(older)-1]))
}

// Image holds a screenshot (png, jpeg or webp) to the golden called name, or writes the golden.
func (s *Suite) Image(t testing.TB, name string, data []byte, tol Tolerance) {
	t.Helper()
	if err := s.CheckImage(name, data, tol, t.Logf); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

// CheckImage is Image with the failure returned, and the logging passed in.
func (s *Suite) CheckImage(name string, data []byte, tol Tolerance, logf func(string, ...any)) error {
	got, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("the screenshot cannot be read: %w", err)
	}
	file := filepath.Join(s.Dir, name+".png")
	if s.Mode == ModeUpdate {
		if err := writePNG(file, got); err != nil {
			return err
		}
		s.reportDrift(name, got, tol, logf)
		return nil
	}
	want, err := readPNG(file)
	if err != nil {
		return fmt.Errorf("there is no golden (%w): write it with SURFMONKEY_VISUAL=update", err)
	}
	diff := Compare(want, got, tol)
	if diff.Within(tol) {
		return nil
	}
	out := filepath.Join(s.Out, name)
	var saved []string
	if err := writePNG(out+".got.png", got); err == nil {
		saved = append(saved, out+".got.png")
	}
	if diff.SameSize() {
		if err := writePNG(out+".diff.png", DiffImage(want, got, tol)); err == nil {
			saved = append(saved, out+".diff.png")
		}
	}
	return fmt.Errorf("differs from %s: %s (tolerance: %d of 255 in a channel, %.2f%% of the pixels); see %s",
		relative(file), diff, tol.Channel, tol.Pixels*100, strings.Join(saved, ", "))
}

// reportDrift says how far a golden that was just written is from the one of the version before.
func (s *Suite) reportDrift(name string, got image.Image, tol Tolerance, logf func(string, ...any)) {
	prev := s.previous()
	if prev == "" || logf == nil {
		return
	}
	old, err := readPNG(filepath.Join(prev, name+".png"))
	if err != nil {
		logf("%s: new golden (%s has none)", name, filepath.Base(prev))
		return
	}
	logf("%s: against %s: %s", name, filepath.Base(prev), Compare(old, got, tol))
}

// Keep saves a file next to the output that differs from its golden (the document that a text was read from, say),
// and returns where it went.
func (s *Suite) Keep(file string, data []byte) string {
	path := filepath.Join(s.Out, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil || os.WriteFile(path, data, 0o644) != nil {
		return ""
	}
	return path
}

// Text holds text (the text of a printed document, say) to the golden called name, or writes the golden.
func (s *Suite) Text(t testing.TB, name, text string) {
	t.Helper()
	if err := s.CheckText(name, text, t.Logf); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

// CheckText is Text with the failure returned, and the logging passed in.
func (s *Suite) CheckText(name, text string, logf func(string, ...any)) error {
	file := filepath.Join(s.Dir, name+".txt")
	if s.Mode == ModeUpdate {
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			return err
		}
		if prev := s.previous(); prev != "" && logf != nil {
			if old, err := os.ReadFile(filepath.Join(prev, name+".txt")); err != nil {
				logf("%s: new golden (%s has none)", name, filepath.Base(prev))
			} else if d := lineDiff(string(old), text); d != "" {
				logf("%s: against %s:\n%s", name, filepath.Base(prev), d)
			} else {
				logf("%s: the same as in %s", name, filepath.Base(prev))
			}
		}
		return nil
	}
	want, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("there is no golden (%w): write it with SURFMONKEY_VISUAL=update", err)
	}
	d := lineDiff(string(want), text)
	if d == "" {
		return nil
	}
	out := filepath.Join(s.Out, name+".got.txt")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err == nil && os.WriteFile(out, []byte(text), 0o644) == nil {
		d += "\nwhat the browser made is in " + out
	}
	return fmt.Errorf("differs from %s (- the golden, + the output):\n%s", relative(file), d)
}

func relative(p string) string {
	if wd, err := os.Getwd(); err == nil {
		if r, err := filepath.Rel(wd, p); err == nil {
			return r
		}
	}
	return p
}

func writePNG(file string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, img); err != nil {
		return err
	}
	return os.WriteFile(file, b.Bytes(), 0o644)
}

func readPNG(file string) (image.Image, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(b))
}

// lineDiff lists the lines that differ, the ones of want with a minus and the ones of got with a plus, and the line
// before each change for its place; it is empty for texts that are equal. It is built from the longest common
// subsequence of the lines, so a line that moved is one removed and one added.
func lineDiff(want, got string) string {
	if want == got {
		return ""
	}
	a, b := strings.Split(strings.TrimRight(want, "\n"), "\n"), strings.Split(strings.TrimRight(got, "\n"), "\n")
	// lcs[i][j] is the length of the longest common subsequence of a[i:] and b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	type edit struct {
		kind byte
		line string
	}
	var edits []edit
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			edits = append(edits, edit{' ', a[i]})
			i++
			j++
		case j >= len(b) || i < len(a) && lcs[i+1][j] >= lcs[i][j+1]:
			edits = append(edits, edit{'-', a[i]})
			i++
		default:
			edits = append(edits, edit{'+', b[j]})
			j++
		}
	}
	const limit = 60
	var res []string
	for k, e := range edits {
		if e.kind == ' ' {
			continue
		}
		if len(res) >= limit {
			res = append(res, fmt.Sprintf("  ... and more (%d lines in the golden, %d in the output)", len(a), len(b)))
			break
		}
		if k > 0 && edits[k-1].kind == ' ' {
			res = append(res, "  "+edits[k-1].line)
		}
		res = append(res, string(e.kind)+" "+e.line)
	}
	return strings.Join(res, "\n")
}
