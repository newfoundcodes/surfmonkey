package main

import (
	_ "embed"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// hotpathsText is hotpaths.txt, which says which benchmarks a pull request is held to.
//
//go:embed hotpaths.txt
var hotpathsText string

// Row is one benchmark in one unit, as benchstat compares the two sides.
type Row struct {
	Package string  `json:"package"`           // import path, as benchstat prints it as pkg
	Name    string  `json:"name"`              // "CounterInc", or "Render/small" for a sub-benchmark; without the -N of GOMAXPROCS
	Unit    string  `json:"unit"`              // sec/op, B/op or allocs/op
	Base    float64 `json:"base"`              // the median of the base, in the unit (seconds, bytes, allocations)
	Head    float64 `json:"head"`              // the median of the change
	Change  string  `json:"change"`            // what benchstat says: "+34.99%", "-3.20%", "~" (noise) or "?" (the base is 0)
	P       float64 `json:"p"`                 // the p-value of the difference, -1 when benchstat gives none
	Samples string  `json:"samples,omitempty"` // "10", or "10+9" when the two sides have not the same number
	Only    string  `json:"only,omitempty"`    // "base" or "head" when the other side has no such benchmark
}

// lowerIsBetter holds the units whose growth is a regression; benchstat compares others (MB/s) too, and they are shown but
// never called slower.
var lowerIsBetter = map[string]bool{"sec/op": true, "B/op": true, "allocs/op": true}

// Rules say what counts as slower.
type Rules struct {
	Threshold float64 // percent: slower by more than this is a regression
	Alpha     float64 // a difference with a p-value above this is noise
}

// percent is the change that benchstat printed; ok is false for "~" and "?".
func (r Row) percent() (float64, bool) {
	s := strings.TrimSuffix(r.Change, "%")
	if s == r.Change {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// Differs reports whether the two sides differ beyond noise, for better or for worse.
func (r Row) Differs() bool {
	return r.Only == "" && r.Change != "~" && r.Change != ""
}

// Slower reports whether the benchmark got slower, or allocates more, by more than the rules allow, and not by chance.
func (r Row) Slower(rules Rules) bool {
	if r.Only != "" || !lowerIsBetter[r.Unit] {
		return false
	}
	if r.P >= 0 && r.P > rules.Alpha {
		return false
	}
	if r.Change == "?" {
		// benchstat cannot say how many percent from nothing: a path that did not allocate and now does.
		return r.Base == 0 && r.Head > 0 && r.P >= 0
	}
	pct, ok := r.percent()
	return ok && pct > rules.Threshold
}

var (
	procsSuffix = regexp.MustCompile(`-\d+$`)
	unsafeText  = regexp.MustCompile(`[^A-Za-z0-9_./=:+,()-]`)
)

// safeText keeps what a benchmark or package name that came from the code of a pull request may say wherever it is printed:
// a comment, a table, a workflow command.
func safeText(s string) string {
	s = unsafeText.ReplaceAllString(s, "_")
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160])
	}
	return s
}

var (
	configLine = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_.-]*): ?(.*)$`)
	pValue     = regexp.MustCompile(`^p=([0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?) n=(\S+)$`)
)

// parseBenchstatCSV reads what `benchstat -format csv BASE HEAD` prints: tables separated by blank lines, each with the
// configuration lines (goos, goarch, pkg, cpu) that changed, two header rows, and a row per benchmark.
func parseBenchstatCSV(out string) ([]Row, error) {
	var rows []Row
	pkg, unit, header := "", "", 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case line == "":
			unit, header = "", 0
			continue
		case header == 0 && configLine.MatchString(line): // goos: linux, pkg: example.com/a, ...
			if m := configLine.FindStringSubmatch(line); m[1] == "pkg" {
				pkg = m[2]
			}
			continue
		}
		fields := strings.Split(line, ",")
		if fields[0] == "" { // the two header rows: the names of the files, then the units
			if header == 1 && len(fields) > 1 {
				unit = fields[1]
			}
			header++
			continue
		}
		if header < 2 {
			return nil, fmt.Errorf("benchstat: %q comes before the header of its table", line)
		}
		if fields[0] == "geomean" {
			continue
		}
		row := Row{Package: safeText(pkg), Name: safeText(procsSuffix.ReplaceAllString(fields[0], "")), Unit: unit, P: -1}
		var err error
		switch len(fields) {
		case 3: // only the base has it
			row.Only = "base"
			row.Base, err = strconv.ParseFloat(fields[1], 64)
		case 5: // only the change has it
			row.Only = "head"
			row.Head, err = strconv.ParseFloat(fields[3], 64)
		case 7:
			row.Change = fields[5]
			if row.Base, err = strconv.ParseFloat(fields[1], 64); err == nil {
				row.Head, err = strconv.ParseFloat(fields[3], 64)
			}
			if m := pValue.FindStringSubmatch(fields[6]); m != nil {
				row.P, _ = strconv.ParseFloat(m[1], 64)
				row.Samples = m[2]
			}
		default:
			return nil, fmt.Errorf("benchstat: cannot read the row %q", line)
		}
		if err != nil {
			return nil, fmt.Errorf("benchstat: cannot read the numbers of %q: %w", line, err)
		}
		if math.IsNaN(row.Base) || math.IsNaN(row.Head) {
			return nil, fmt.Errorf("benchstat: %q has a value that is not a number", line)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// ---------------------------------------------------------------------------
// hot and cold

type hotEntry struct {
	pkg, name string
	hot       bool
}

// HotPaths says which benchmarks are hot paths.
type HotPaths []hotEntry

func parseHotPaths(text string) (HotPaths, error) {
	var out HotPaths
	seen := map[[2]string]bool{}
	for n, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 3 || (f[2] != "hot" && f[2] != "cold") {
			return nil, fmt.Errorf("hotpaths.txt line %d: want \"<package> <Benchmark without the word Benchmark> hot|cold\", not %q", n+1, strings.TrimSpace(line))
		}
		key := [2]string{f[0], f[1]}
		if seen[key] {
			return nil, fmt.Errorf("hotpaths.txt line %d: %s %s is listed twice", n+1, f[0], f[1])
		}
		seen[key] = true
		out = append(out, hotEntry{pkg: f[0], name: f[1], hot: f[2] == "hot"})
	}
	return out, nil
}

// Hot reports whether a benchmark is a hot path. pkg is an import path or a path below the repository. A benchmark that is
// not listed is hot, so that a new one is held to the rule until someone says it is not.
func (h HotPaths) Hot(pkg, name string) bool {
	top, _, _ := strings.Cut(name, "/")
	for _, e := range h {
		if e.name == top && (pkg == e.pkg || strings.HasSuffix(pkg, "/"+e.pkg)) {
			return e.hot
		}
	}
	return true
}

// slowerHot picks the rows of hot paths that got slower, in the order of the rows.
func slowerHot(rows []Row, hot HotPaths, rules Rules) []Row {
	var out []Row
	for _, r := range rows {
		if r.Slower(rules) && hot.Hot(r.Package, r.Name) {
			out = append(out, r)
		}
	}
	return out
}
