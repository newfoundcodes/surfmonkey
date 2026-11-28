package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// shortPackage turns the import path of a package into the path below the repository: internal/metrics.
func shortPackage(importPath string) string {
	for _, dir := range []string{"/internal/", "/cmd/", "/tools/"} {
		if i := strings.Index(importPath, dir); i >= 0 {
			return importPath[i+1:]
		}
	}
	if i := strings.LastIndex(importPath, "/"); i >= 0 {
		return importPath[i+1:]
	}
	return importPath
}

// metricName says what a unit measures.
func metricName(unit string) string {
	switch unit {
	case "sec/op":
		return "time"
	case "B/op":
		return "memory"
	case "allocs/op":
		return "allocations"
	}
	return unit
}

// formatValue writes a median in the unit that suits it: 381 ns, 80.3 KiB, 7.
func formatValue(unit string, v float64) string {
	switch unit {
	case "sec/op":
		for _, u := range []struct {
			name string
			size float64
		}{{"s", 1}, {"ms", 1e-3}, {"µs", 1e-6}} {
			if v >= u.size {
				return significant(v/u.size) + " " + u.name
			}
		}
		return significant(v*1e9) + " ns"
	case "B/op":
		for _, u := range []struct {
			name string
			size float64
		}{{"MiB", 1 << 20}, {"KiB", 1 << 10}} {
			if v >= u.size {
				return significant(v/u.size) + " " + u.name
			}
		}
		return significant(v) + " B"
	}
	if v == math.Trunc(v) { // allocations and other counts
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return significant(v)
}

// significant writes v with three significant digits and no zeros that say nothing.
func significant(v float64) string {
	if v == 0 {
		return "0"
	}
	digits := 3 - 1 - int(math.Floor(math.Log10(math.Abs(v))))
	if digits < 0 {
		digits = 0
	}
	return strconv.FormatFloat(v, 'f', digits, 64)
}

// changeText is what the Change column says: benchstat's percentage, or what it means when benchstat has none.
func changeText(r Row) string {
	switch r.Change {
	case "?":
		return "from 0"
	case "~":
		return "noise"
	}
	return r.Change
}

func tableOf(rows []Row, bold bool) string {
	var b strings.Builder
	b.WriteString("| Benchmark | Metric | Base | This change | Change |\n|---|---|---:|---:|---:|\n")
	for _, r := range rows {
		change := changeText(r)
		if bold {
			change = "**" + change + "**"
		}
		fmt.Fprintf(&b, "| `%s` `%s` | %s | %s | %s | %s |\n", shortPackage(r.Package), r.Name, metricName(r.Unit), formatValue(r.Unit, r.Base), formatValue(r.Unit, r.Head), change)
	}
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func percentText(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) + " %" }

// sortRows orders rows by package, benchmark and metric, so that two reports of the same data are the same text.
func sortRows(rows []Row) []Row {
	out := append([]Row(nil), rows...)
	order := map[string]int{"sec/op": 0, "B/op": 1, "allocs/op": 2}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Package != b.Package {
			return a.Package < b.Package
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return order[a.Unit] < order[b.Unit]
	})
	return out
}

type reportMeta struct {
	BaseLabel, HeadLabel string
	Count                int
	Rules                Rules
	Remeasured           []string
	Dismissed            []string
}

// renderReport is the page of a run: the summary of the job, and what a person reads to see all that was measured.
func renderReport(rows []Row, benchstatText string, hot HotPaths, meta reportMeta) string {
	var b strings.Builder
	rows = sortRows(rows)
	slower := slowerHot(rows, hot, meta.Rules)
	compared, differ := 0, 0
	for _, r := range rows {
		if r.Only == "" && lowerIsBetter[r.Unit] {
			compared++
			if r.Differs() {
				differ++
			}
		}
	}
	base := "its base commit"
	if meta.BaseLabel != "" {
		base = "`" + safeText(meta.BaseLabel) + "`"
	}

	b.WriteString("## Benchmarks\n\n")
	switch {
	case len(slower) == 0:
		fmt.Fprintf(&b, "No hot path is more than %s slower than %s.", percentText(meta.Rules.Threshold), base)
	default:
		fmt.Fprintf(&b, "**%s got more than %s slower than %s**, in a way that is not noise:", plural(len(slower), "measurement of a hot path", "measurements of hot paths"), percentText(meta.Rules.Threshold), base)
	}
	b.WriteString("\n\n")
	if len(slower) > 0 {
		b.WriteString(tableOf(slower, true))
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "%s compared (a benchmark in one of its units, time, memory or allocations, is one), %d of them differing by more than noise. ", plural(compared, "measurement", "measurements"), differ)
	fmt.Fprintf(&b, "Both sides ran on the same machine, %d runs each, taking turns; benchstat calls a difference noise when its p-value is above %g.\n\n", meta.Count, meta.Rules.Alpha)
	if n := len(meta.Remeasured); n > 0 {
		fmt.Fprintf(&b, "%s looked slower after the first runs, so %s measured again with as many runs; the numbers are of all the runs.", plural(n, "hot path", "hot paths"), map[bool]string{true: "it was", false: "they were"}[n == 1])
		if len(meta.Dismissed) > 0 {
			fmt.Fprintf(&b, " Not slower the second time, so not counted: %s.", strings.Join(quoteAll(meta.Dismissed), ", "))
		}
		b.WriteString("\n\n")
	}

	var other []Row
	for _, r := range rows {
		isSlowerHot := r.Slower(meta.Rules) && hot.Hot(r.Package, r.Name)
		if r.Differs() && lowerIsBetter[r.Unit] && !isSlowerHot {
			other = append(other, r)
		}
	}
	if len(other) > 0 {
		fmt.Fprintf(&b, "<details><summary>%s that differ without being a hot path that got slower by more than %s</summary>\n\n", plural(len(other), "other measurement", "other measurements"), percentText(meta.Rules.Threshold))
		b.WriteString(tableOf(other, false))
		b.WriteString("\n</details>\n\n")
	}
	if strings.TrimSpace(benchstatText) != "" {
		b.WriteString("<details><summary>benchstat</summary>\n\n```text\n")
		b.WriteString(strings.TrimSpace(strings.ReplaceAll(benchstatText, "```", "'''")))
		b.WriteString("\n```\n\n</details>\n")
	}
	return b.String()
}

func quoteAll(list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = "`" + s + "`"
	}
	return out
}

// Marker is what makes a comment the comment of the benchmarks, for the run that comes after to find and rewrite.
const commentMarker = "<!-- surfmonkey-benchmarks -->"

// renderComment is what the pull request is told. slower is empty for the all-clear that replaces an earlier warning.
func renderComment(slower []Row, rules Rules, sha, runURL string) string {
	var b strings.Builder
	b.WriteString(commentMarker + "\n")
	commit := ""
	if short := safeText(sha); short != "" {
		commit = " (commit `" + short[:min(len(short), 12)] + "`)"
	}
	link := ""
	if runURL != "" {
		link = fmt.Sprintf(" The whole report is in the [summary of the run](%s).", runURL)
	}
	if len(slower) == 0 {
		fmt.Fprintf(&b, "### Benchmarks: no hot path is more than %s slower\n\nThe latest run%s found none that is slower than its base commit by more than %s, so the warning that was here no longer holds.%s\n", percentText(rules.Threshold), commit, percentText(rules.Threshold), link)
		return b.String()
	}
	fmt.Fprintf(&b, "### Benchmarks: %s got slower\n\n", plural(len(slower), "measurement of a hot path", "measurements of hot paths"))
	fmt.Fprintf(&b, "These are more than %s worse than on the base commit%s, measured on the same machine in the same job, and the difference is not noise (benchstat, p ≤ %g):\n\n", percentText(rules.Threshold), commit, rules.Alpha)
	b.WriteString(tableOf(sortRows(slower), true))
	b.WriteString("\nThey are paths that a request goes through. A slowdown that is worth what it buys is fine; say so here. If it looks like noise, run the *Benchmarks* job again.")
	b.WriteString(link + "\n")
	return b.String()
}

// ---------------------------------------------------------------------------
// result.json: the rows, for the job that comments on the pull request

type resultFile struct {
	Version int   `json:"version"`
	Rows    []Row `json:"rows"`
}

const resultVersion = 1

func writeResult(path string, rows []Row) error {
	data, err := json.MarshalIndent(resultFile{Version: resultVersion, Rows: sortRows(rows)}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// changeSyntax is what benchstat prints in its column of changes.
var changeSyntax = regexp.MustCompile(`^(?:[+-][0-9]+(?:\.[0-9]+)?%|~|\?)$`)

const maxResultBytes = 4 << 20

// readResult reads result.json, which was written by a job that ran the code of a pull request, so that nothing in it is
// believed: every row is checked, and the text in it is cut down to what is safe to print.
func readResult(r io.Reader) ([]Row, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResultBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResultBytes {
		return nil, fmt.Errorf("the result is more than %d bytes", maxResultBytes)
	}
	var f resultFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("the result is not JSON of the expected kind: %w", err)
	}
	if f.Version != resultVersion {
		return nil, fmt.Errorf("the result is version %d, not %d", f.Version, resultVersion)
	}
	if len(f.Rows) > 10000 {
		return nil, fmt.Errorf("the result has %d rows", len(f.Rows))
	}
	var rows []Row
	for _, row := range f.Rows {
		if !lowerIsBetter[row.Unit] {
			continue
		}
		switch row.Only {
		case "base", "head": // there is no change to speak of
		case "":
			if !changeSyntax.MatchString(row.Change) {
				continue
			}
		default:
			continue
		}
		if row.Base < 0 || row.Head < 0 || row.P < -1 || row.P > 1 { // JSON has no NaN and no infinity to check for
			continue
		}
		row.Package, row.Name = safeText(row.Package), safeText(row.Name)
		row.Samples = safeText(row.Samples)
		if row.Package == "" || row.Name == "" {
			continue
		}
		rows = append(rows, row)
	}
	return rows, nil
}
