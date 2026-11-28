package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func testHot(t *testing.T) HotPaths {
	t.Helper()
	hot, err := parseHotPaths(hotpathsText)
	if err != nil {
		t.Fatal(err)
	}
	return hot
}

var testRules = Rules{Threshold: 10, Alpha: 0.01}

func find(t *testing.T, rows []Row, name, unit string) Row {
	t.Helper()
	for _, r := range rows {
		if r.Name == name && r.Unit == unit {
			return r
		}
	}
	t.Fatalf("no row for %s in %s among %d rows", name, unit, len(rows))
	return Row{}
}

func TestParsesWhatBenchstatPrints(t *testing.T) {
	rows, err := parseBenchstatCSV(fixture(t, "benchstat-slower.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 9 {
		t.Fatalf("got %d rows, want 3 benchmarks in 3 units: %+v", len(rows), rows)
	}
	r := find(t, rows, "CounterInc", "sec/op")
	want := Row{Package: "github.com/newfoundcodes/surfmonkey/internal/metrics", Name: "CounterInc", Unit: "sec/op", Base: 3.8095000000000003e-07, Head: 5.1425e-07, Change: "+34.99%", P: 0.002, Samples: "6"}
	if r != want {
		t.Errorf("got %+v\nwant %+v", r, want)
	}
	if h := find(t, rows, "HistogramObserve", "B/op"); h.Change != "~" || h.P != 1 {
		t.Errorf("a difference that is noise reads %+v", h)
	}
	for _, r := range rows {
		if r.Name == "geomean" || strings.HasSuffix(r.Name, "-2") {
			t.Errorf("row %+v is not a benchmark as it is named", r)
		}
	}
}

func TestParsesWhatIsOnlyOnOneSideAndWhatStartsFromNothing(t *testing.T) {
	rows, err := parseBenchstatCSV(fixture(t, "benchstat-edges.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if g := find(t, rows, "Gone", "sec/op"); g.Only != "base" || g.Base != 1e-08 || g.Head != 0 {
		t.Errorf("a benchmark that the change lost reads %+v", g)
	}
	if n := find(t, rows, "New", "sec/op"); n.Only != "head" || n.Head != 1e-08 || n.Base != 0 {
		t.Errorf("a benchmark that the change added reads %+v", n)
	}
	if z := find(t, rows, "Zero", "B/op"); z.Change != "?" || z.Base != 0 || z.Head != 16 || z.P != 0.008 {
		t.Errorf("a path that began to allocate reads %+v", z)
	}
	if s := find(t, rows, "Sub/a=1", "sec/op"); s.Samples != "5+4" || s.Change != "~" {
		t.Errorf("a sub-benchmark with uneven runs reads %+v", s)
	}
	pkgs := map[string]bool{}
	for _, r := range rows {
		pkgs[r.Package] = true
	}
	if len(pkgs) != 2 || !pkgs["example.com/a"] || !pkgs["example.com/b"] {
		t.Errorf("the packages of the tables are %v", pkgs)
	}
}

func TestDoesNotReadWhatItDoesNotUnderstand(t *testing.T) {
	for name, in := range map[string]string{
		"a row before its header": "Foo-2,1,2%,3,4%,+5.00%,p=0.001 n=6\n",
		"a row of four fields":    ",a,,b,,,\n,sec/op,CI,sec/op,CI,vs base,P\nFoo-2,1,2%,3\n",
		"a number that is not":    ",a,,b,,,\n,sec/op,CI,sec/op,CI,vs base,P\nFoo-2,x,2%,3,4%,+5.00%,p=0.001 n=6\n",
		"a value that is NaN":     ",a,,b,,,\n,sec/op,CI,sec/op,CI,vs base,P\nFoo-2,NaN,2%,3,4%,+5.00%,p=0.001 n=6\n",
	} {
		if rows, err := parseBenchstatCSV(in); err == nil {
			t.Errorf("%s was read as %+v", name, rows)
		}
	}
	if rows, err := parseBenchstatCSV(""); err != nil || len(rows) != 0 {
		t.Errorf("nothing reads as %v, %v", rows, err)
	}
}

func TestWhatCountsAsSlower(t *testing.T) {
	row := func(unit, change string, base, head, p float64) Row {
		return Row{Package: "m/internal/x", Name: "Y", Unit: unit, Base: base, Head: head, Change: change, P: p}
	}
	for _, c := range []struct {
		name string
		row  Row
		want bool
	}{
		{"a clear regression in time", row("sec/op", "+34.99%", 1, 1.35, 0.002), true},
		{"in memory", row("B/op", "+100.00%", 120, 240, 0.002), true},
		{"in allocations", row("allocs/op", "+42.86%", 7, 10, 0.002), true},
		{"just over the threshold", row("sec/op", "+10.01%", 1, 1.1, 0.002), true},
		{"exactly the threshold is not more than it", row("sec/op", "+10.00%", 1, 1.1, 0.002), false},
		{"under the threshold", row("sec/op", "+9.99%", 1, 1.0999, 0.002), false},
		{"noise", row("sec/op", "~", 1, 1.5, 0.3), false},
		{"faster", row("sec/op", "-49.50%", 2, 1, 0.002), false},
		{"from nothing to something", row("allocs/op", "?", 0, 1, 0.008), true},
		{"from nothing, by chance", row("allocs/op", "?", 0, 1, 0.4), false},
		{"from nothing, with no p-value to say", row("allocs/op", "?", 0, 1, -1), false},
		{"a percentage that is not significant after all", row("sec/op", "+50.00%", 1, 1.5, 0.5), false},
		{"a unit where more is better", row("MB/s", "+50.00%", 1, 1.5, 0.002), false},
		{"a benchmark that is only in the change", Row{Unit: "sec/op", Only: "head", Head: 1}, false},
		{"infinitely worse", row("sec/op", "+Inf%", 1, math.MaxFloat64, 0.002), true},
	} {
		if got := c.row.Slower(testRules); got != c.want {
			t.Errorf("%s: Slower = %v, want %v", c.name, got, c.want)
		}
	}
	if (Row{Change: "~"}).Differs() || (Row{Only: "base", Change: "-3.00%"}).Differs() || !(Row{Change: "-3.00%"}).Differs() {
		t.Error("Differs should be true for a change that is not noise, on both sides")
	}
}

func TestWhatACodeOfAPullRequestMaySayWhereItIsPrinted(t *testing.T) {
	got := safeText("Render/a b|`x`\n<script>@someone [l](http://x)")
	if strings.ContainsAny(got, " |`\n<>@[]") {
		t.Errorf("safeText left markup or a mention in %q", got)
	}
	if got := safeText("Render/small-size=10_x.y:z+(1),a"); got != "Render/small-size=10_x.y:z+(1),a" {
		t.Errorf("safeText changed a name that is fine: %q", got)
	}
	if got := safeText(strings.Repeat("a", 500)); len(got) != 160 {
		t.Errorf("a long name was cut to %d", len(got))
	}
}

func TestHotPaths(t *testing.T) {
	hot := testHot(t)
	for _, c := range []struct {
		pkg, name string
		want      bool
	}{
		{"github.com/newfoundcodes/surfmonkey/internal/metrics", "CounterInc", true},
		{"github.com/newfoundcodes/surfmonkey/internal/api", "ServerConstruction", false},
		{"internal/openapi", "SpecJSON", false},
		{"github.com/newfoundcodes/surfmonkey/internal/openapi", "SpecJSON/large", false},
		{"github.com/newfoundcodes/surfmonkey/internal/metrics", "SomethingNew", true},
		{"example.com/elsewhere/metrics", "CounterInc", true},
		{"github.com/newfoundcodes/surfmonkey/internal/otheropenapi", "SpecJSON", true},
	} {
		if got := hot.Hot(c.pkg, c.name); got != c.want {
			t.Errorf("Hot(%q, %q) = %v, want %v", c.pkg, c.name, got, c.want)
		}
	}
}

func TestHotPathsFileReading(t *testing.T) {
	h, err := parseHotPaths("# comment\n\ninternal/a  X  hot # why\ninternal/a Y cold\n")
	if err != nil || len(h) != 2 || !h[0].hot || h[1].hot {
		t.Fatalf("got %+v, %v", h, err)
	}
	for _, bad := range []string{"internal/a X\n", "internal/a X warm\n", "internal/a X hot extra\n", "internal/a X hot\ninternal/a X cold\n"} {
		if _, err := parseHotPaths(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// A benchmark that is added without being called hot or cold would be held to the rule by default; the list is how the
// person who adds it says what it is, and a name that stays after its benchmark is gone is a mistake to find.
func TestEveryBenchmarkOfTheRepositoryIsClassified(t *testing.T) {
	found, err := findBenchmarks("../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(found) == 0 {
		t.Fatal("no benchmarks found; the walk does not reach the packages")
	}
	hot := testHot(t)
	listed := map[[2]string]bool{}
	for _, e := range hot {
		listed[[2]string{e.pkg, e.name}] = true
	}
	for pkg, names := range found {
		for _, name := range names {
			if !listed[[2]string{pkg, name}] {
				t.Errorf("Benchmark%s in %s is not in tools/benchgate/hotpaths.txt: say whether it is hot or cold", name, pkg)
			}
			delete(listed, [2]string{pkg, name})
		}
	}
	for key := range listed {
		t.Errorf("hotpaths.txt lists %s %s, which is not a benchmark any more", key[0], key[1])
	}
}
