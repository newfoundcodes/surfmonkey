package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHowAValueIsWritten(t *testing.T) {
	for _, c := range []struct {
		unit string
		v    float64
		want string
	}{
		{"sec/op", 3.8095e-07, "381 ns"},
		{"sec/op", 5.1425e-07, "514 ns"},
		{"sec/op", 4.5e-09, "4.50 ns"},
		{"sec/op", 1.9e-4, "190 µs"},
		{"sec/op", 0.0123, "12.3 ms"},
		{"sec/op", 1.5, "1.50 s"},
		{"sec/op", 0, "0 ns"},
		{"B/op", 0, "0 B"},
		{"B/op", 120, "120 B"},
		{"B/op", 82263, "80.3 KiB"},
		{"B/op", 3.5 * (1 << 20), "3.50 MiB"},
		{"allocs/op", 7, "7"},
		{"allocs/op", 2571, "2571"},
		{"allocs/op", 0, "0"},
	} {
		if got := formatValue(c.unit, c.v); got != c.want {
			t.Errorf("formatValue(%s, %g) = %q, want %q", c.unit, c.v, got, c.want)
		}
	}
	if metricName("sec/op") != "time" || metricName("B/op") != "memory" || metricName("allocs/op") != "allocations" || metricName("MB/s") != "MB/s" {
		t.Error("the names of the metrics changed")
	}
	if changeText(Row{Change: "?"}) != "from 0" || changeText(Row{Change: "~"}) != "noise" || changeText(Row{Change: "+3.00%"}) != "+3.00%" {
		t.Error("the words for a change changed")
	}
}

func TestShortPackage(t *testing.T) {
	for in, want := range map[string]string{
		"github.com/newfoundcodes/surfmonkey/internal/metrics": "internal/metrics",
		"github.com/newfoundcodes/surfmonkey/cmd/surfmonkey":   "cmd/surfmonkey",
		"github.com/newfoundcodes/surfmonkey/tools/release":    "tools/release",
		"example.com/a": "a",
		"plain":         "plain",
	} {
		if got := shortPackage(in); got != want {
			t.Errorf("shortPackage(%q) = %q, want %q", in, got, want)
		}
	}
}

func slowerRows(t *testing.T) []Row {
	t.Helper()
	rows, err := parseBenchstatCSV(fixture(t, "benchstat-slower.csv"))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestTheReportSaysWhatGotSlower(t *testing.T) {
	report := renderReport(slowerRows(t), fixture(t, "benchstat-slower.txt"), testHot(t), reportMeta{
		BaseLabel: "abc1234", Count: 6, Rules: testRules, Remeasured: []string{"internal/metrics CounterInc"},
	})
	for _, want := range []string{
		"## Benchmarks",
		"**3 measurements of hot paths got more than 10 % slower than `abc1234`**",
		"| `internal/metrics` `CounterInc` | time | 381 ns | 514 ns | **+34.99%** |",
		"| `internal/metrics` `CounterInc` | memory | 120 B | 240 B | **+100.00%** |",
		"| `internal/metrics` `CounterInc` | allocations | 7 | 10 | **+42.86%** |",
		"9 measurements compared",
		"3 of them differing by more than noise",
		"6 runs each",
		"p-value is above 0.01",
		"1 hot path looked slower after the first runs, so it was measured again",
		"<details><summary>benchstat</summary>",
		"CounterInc-2         380.9n ± 11%",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "other measurement") {
		t.Errorf("there is nothing else that differs, and the report lists it:\n%s", report)
	}
	if before, _, _ := strings.Cut(report, "<details>"); strings.Contains(before, "HistogramObserve") {
		t.Errorf("noise is in the table of what got slower:\n%s", report)
	}
}

func TestTheReportWhenNothingGotSlower(t *testing.T) {
	rows := []Row{
		{Package: "m/internal/x", Name: "Fast", Unit: "sec/op", Base: 2e-7, Head: 1e-7, Change: "-50.00%", P: 0.001, Samples: "10"},
		{Package: "m/internal/x", Name: "Same", Unit: "sec/op", Base: 2e-7, Head: 2e-7, Change: "~", P: 0.5, Samples: "10"},
		{Package: "m/internal/x", Name: "Startup", Unit: "sec/op", Base: 1e-3, Head: 2e-3, Change: "+100.00%", P: 0.001, Samples: "10"},
		{Package: "m/internal/x", Name: "Small", Unit: "sec/op", Base: 1e-7, Head: 1.05e-7, Change: "+5.00%", P: 0.001, Samples: "10"},
		{Package: "m/internal/x", Name: "Gone", Unit: "sec/op", Base: 1e-7, Only: "base"},
	}
	hot := HotPaths{{pkg: "internal/x", name: "Startup", hot: false}}
	report := renderReport(rows, "", hot, reportMeta{Count: 10, Rules: testRules, Remeasured: []string{"internal/x Y", "internal/x Z"}, Dismissed: []string{"internal/x Z"}})
	for _, want := range []string{
		"No hot path is more than 10 % slower than its base commit.",
		"2 hot paths looked slower after the first runs, so they were measured again",
		"Not slower the second time, so not counted: `internal/x Z`.",
		"4 measurements compared", // the one that is only on one side is not compared
		"3 of them differing by more than noise",
		"<summary>3 other measurements that differ without being a hot path that got slower by more than 10 %</summary>",
		"| `internal/x` `Fast` | time | 200 ns | 100 ns | -50.00% |",
		"| `internal/x` `Startup` | time | 1.00 ms | 2.00 ms | +100.00% |",
		"| `internal/x` `Small` | time | 100 ns | 105 ns | +5.00% |",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "**") || strings.Contains(report, "benchstat</summary>") {
		t.Errorf("a quiet report warns, or shows a table that is empty:\n%s", report)
	}
}

func TestTheReportIsTheSameEveryTimeAndKeepsTheBackticksOut(t *testing.T) {
	rows := slowerRows(t)
	reversed := make([]Row, len(rows))
	for i, r := range rows {
		reversed[len(rows)-1-i] = r
	}
	meta := reportMeta{Count: 6, Rules: testRules}
	if renderReport(rows, "", testHot(t), meta) != renderReport(reversed, "", testHot(t), meta) {
		t.Error("the order of the rows decides the report")
	}
	if report := renderReport(nil, "a ``` fence", testHot(t), meta); strings.Count(report, "```") != 2 {
		t.Errorf("benchstat's output closes the fence it is in:\n%s", report)
	}
}

func TestTheCommentNamesTheCommitAndTheRun(t *testing.T) {
	slower := slowerHot(slowerRows(t), testHot(t), testRules)
	body := renderComment(slower, testRules, "0123456789abcdef0123", "https://github.com/o/r/actions/runs/7")
	for _, want := range []string{
		"<!-- surfmonkey-benchmarks -->\n### Benchmarks: 3 measurements of hot paths got slower",
		"more than 10 % worse than on the base commit (commit `0123456789ab`)",
		"p ≤ 0.01",
		"| `internal/metrics` `CounterInc` | time | 381 ns | 514 ns | **+34.99%** |",
		"[summary of the run](https://github.com/o/r/actions/runs/7)",
		"run the *Benchmarks* job again",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the comment lacks %q:\n%s", want, body)
		}
	}
	if !strings.HasPrefix(body, commentMarker) {
		t.Error("the marker is not first")
	}
	clear := renderComment(nil, testRules, "0123456789abcdef", "")
	for _, want := range []string{commentMarker, "no hot path is more than 10 % slower", "no longer holds"} {
		if !strings.Contains(clear, want) {
			t.Errorf("the all-clear lacks %q:\n%s", want, clear)
		}
	}
	if strings.Contains(clear, "summary of the run") || strings.Contains(renderComment(nil, testRules, "", ""), "(commit") {
		t.Errorf("the all-clear mentions what it was not given:\n%s", clear)
	}
	if one := renderComment(slower[:1], testRules, "", ""); !strings.Contains(one, "1 measurement of a hot path got slower") {
		t.Errorf("one measurement reads:\n%s", one)
	}
}

func TestTheResultFileSurvivesTheJourney(t *testing.T) {
	rows := slowerRows(t)
	path := filepath.Join(t.TempDir(), "result.json")
	if err := writeResult(path, rows); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := readResult(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(rows) {
		t.Fatalf("%d rows came back of %d", len(got), len(rows))
	}
	if slowerHot(got, testHot(t), testRules)[0] != slowerHot(rows, testHot(t), testRules)[0] {
		t.Error("what got slower is not what it was")
	}
}

func TestTheResultIsNotBelieved(t *testing.T) {
	good := `{"package": "m/internal/x", "name": "Y", "unit": "sec/op", "base": 1, "head": 2, "change": "+100.00%", "p": 0.001}`
	read := func(body string) ([]Row, error) { return readResult(strings.NewReader(body)) }

	rows, err := read(`{"version": 1, "rows": [` + good + `,
		{"package": "m/internal/x\n<script>", "name": "Evil|` + "`" + `[x](http://e) @team\nmore", "unit": "sec/op", "base": 1, "head": 2, "change": "+100.00%", "p": 0.001},
		{"package": "m", "name": "BadUnit", "unit": "furlongs", "base": 1, "head": 2, "change": "+100.00%", "p": 0.001},
		{"package": "m", "name": "BadChange", "unit": "sec/op", "base": 1, "head": 2, "change": "**bold**", "p": 0.001},
		{"package": "m", "name": "Negative", "unit": "sec/op", "base": -1, "head": 2, "change": "+1.00%", "p": 0.001},
		{"package": "m", "name": "BadP", "unit": "sec/op", "base": 1, "head": 2, "change": "+1.00%", "p": 7},
		{"package": "m", "name": "BadOnly", "unit": "sec/op", "base": 1, "only": "elsewhere"},
		{"package": "", "name": "NoPackage", "unit": "sec/op", "base": 1, "head": 2, "change": "~", "p": 1},
		{"package": "m", "name": "OnlyHead", "unit": "B/op", "head": 2, "only": "head"},
		{"package": "m", "name": "Unknown", "unit": "sec/op", "base": 1, "head": 2, "change": "+1.00%", "p": 0.5, "regression": true}
	], "note": "ignored"}`)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, r := range rows {
		names[r.Name] = true
		if strings.ContainsAny(r.Name+r.Package, " |`\n<>@[]") {
			t.Errorf("the row %+v carries what a comment should not repeat", r)
		}
	}
	for _, name := range []string{"Y", "OnlyHead", "Unknown"} {
		if !names[name] {
			t.Errorf("the row %s was dropped", name)
		}
	}
	for _, name := range []string{"BadUnit", "BadChange", "Negative", "BadP", "BadOnly", "NoPackage"} {
		if names[name] {
			t.Errorf("the row %s was kept", name)
		}
	}
	if len(rows) != 4 { // Y, the evil one under its safe name, OnlyHead and Unknown
		t.Errorf("%d rows were kept: %+v", len(rows), rows)
	}

	// Nothing in the file says what is slower: the rules do, and the hot paths of this repository.
	forged, err := read(`{"version": 1, "rows": [{"package": "m/internal/x", "name": "Y", "unit": "sec/op", "base": 1, "head": 9, "change": "+800.00%", "p": 0.9, "regression": true, "hot": true}]}`)
	if err != nil || len(slowerHot(forged, testHot(t), testRules)) != 0 {
		t.Errorf("a p-value of 0.9 was believed: %+v, %v", forged, err)
	}

	for name, body := range map[string]string{
		"version":   `{"version": 2, "rows": []}`,
		"no JSON":   `rows`,
		"too large": `{"version": 1, "rows": [` + strings.Repeat(good+",", 10001) + good + `]}`,
		"too long":  `{"version": 1, "note": "` + strings.Repeat("x", maxResultBytes) + `"}`,
	} {
		if rows, err := read(body); err == nil {
			t.Errorf("%s was accepted: %d rows", name, len(rows))
		}
	}
}

func TestEscapingForAWorkflowCommand(t *testing.T) {
	if got := escapeCommand("50%\nnext\r::error::x"); got != "50%25%0Anext%0D::error::x" {
		t.Errorf("escapeCommand = %q", got)
	}
}

func TestModeSamples(t *testing.T) {
	rows := []Row{{Samples: "10"}, {Samples: "10+9"}, {Samples: "20"}, {Samples: ""}, {Samples: "x"}}
	if got := modeSamples(rows); got != 10 {
		t.Errorf("modeSamples = %d, want 10", got)
	}
	if modeSamples(nil) != 0 {
		t.Error("no rows have no runs")
	}
}

func TestTheSummaryLine(t *testing.T) {
	meta := reportMeta{Rules: testRules}
	if got := summaryLine(nil, meta); got != "No hot path is more than 10 % slower than the base." {
		t.Errorf("summaryLine = %q", got)
	}
	slower := slowerHot(slowerRows(t), testHot(t), testRules)
	got := summaryLine(slower[:2], meta)
	want := "2 measurements of hot paths are more than 10 % slower than the base: internal/metrics CounterInc (time, +34.99%), internal/metrics CounterInc (memory, +100.00%)."
	if got != want {
		t.Errorf("summaryLine = %q\nwant %q", got, want)
	}
}
