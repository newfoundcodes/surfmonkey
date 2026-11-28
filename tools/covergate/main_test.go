package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mod = "example.com/app"

// profileText builds a profile: each row is a file, a range, the statements in it and its count.
func profileText(rows ...string) string {
	return "mode: set\n" + strings.Join(rows, "\n") + "\n"
}

func parse(t *testing.T, text string) *Profile {
	t.Helper()
	p, err := ParseProfile(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseProfileCountsABlockOnceWhateverTheTestBinaries(t *testing.T) {
	// go test lists a block once per test binary when several packages are measured; it is covered if any ran it.
	p := parse(t, profileText(
		mod+"/a/a.go:1.1,2.2 4 0",
		mod+"/a/a.go:1.1,2.2 4 3",
		mod+"/a/a.go:3.1,4.2 6 0",
	))
	rep := Evaluate(p, &Config{Module: mod})
	if len(rep.Rows) != 1 {
		t.Fatalf("one package, got %+v", rep.Rows)
	}
	got := rep.Rows[0]
	if got.Statements != 10 || got.Covered != 4 {
		t.Fatalf("a block listed twice counts once and is covered when any copy ran: %+v", got.Stats)
	}
	if got.Percent() != 40 {
		t.Fatalf("percent: %v", got.Percent())
	}
}

func TestParseProfileRefusesWhatIsNotAProfile(t *testing.T) {
	for name, text := range map[string]string{
		"no mode":          mod + "/a/a.go:1.1,2.2 4 1\n",
		"a short line":     "mode: set\n" + mod + "/a/a.go:1.1,2.2 4\n",
		"no file":          "mode: set\n:1.1,2.2 4 1\n",
		"statements":       "mode: set\n" + mod + "/a/a.go:1.1,2.2 four 1\n",
		"count":            "mode: set\n" + mod + "/a/a.go:1.1,2.2 4 one\n",
		"an empty profile": "",
	} {
		if _, err := ParseProfile(strings.NewReader(text)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestPackageOf(t *testing.T) {
	for file, want := range map[string]string{
		mod + "/internal/api/x.go": "internal/api",
		mod + "/main.go":           ".",
		mod + "/cmd/app/main.go":   "cmd/app",
		"other.org/lib/y.go":       "other.org/lib",
	} {
		if got := packageOf(file, mod); got != want {
			t.Errorf("packageOf(%s) = %s, want %s", file, got, want)
		}
	}
}

func TestPatterns(t *testing.T) {
	for _, tc := range []struct {
		patterns []string
		pkg      string
		want     bool
	}{
		{[]string{"internal/api"}, "internal/api", true},
		{[]string{"internal/api"}, "internal/api/sub", false},
		{[]string{"internal/api/..."}, "internal/api/sub", true},
		{[]string{"internal/api/..."}, "internal/api", true},
		{[]string{"internal/api/..."}, "internal/apix", false},
		{nil, "internal/api", false},
	} {
		if got := matches(tc.patterns, tc.pkg); got != tc.want {
			t.Errorf("matches(%v, %s) = %v", tc.patterns, tc.pkg, got)
		}
	}
}

func sampleProfile(t *testing.T) *Profile {
	return parse(t, profileText(
		mod+"/internal/policy/p.go:1.1,2.2 90 1",
		mod+"/internal/policy/p.go:3.1,4.2 10 0",
		mod+"/internal/browser/b.go:1.1,2.2 30 1",
		mod+"/internal/browser/b.go:3.1,4.2 70 0",
		mod+"/internal/gen/g.go:1.1,2.2 100 0",
	))
}

func TestEvaluateGroupsAndFloors(t *testing.T) {
	cfg := &Config{
		Module:   mod,
		Exclude:  []string{"internal/gen/..."},
		Browser:  []string{"internal/browser"},
		Total:    60,
		Groups:   map[string]float64{"core": 85, "browser": 25},
		Packages: map[string]float64{"internal/policy": 90, "internal/browser": 30},
	}
	rep := Evaluate(sampleProfile(t), cfg)
	if len(rep.Violations) != 0 {
		t.Fatalf("at the floors, nothing is below: %v", rep.Violations)
	}
	if got := rep.Groups["core"].Percent(); got != 90 {
		t.Errorf("core: %v", got)
	}
	if got := rep.Groups["browser"].Percent(); got != 30 {
		t.Errorf("browser: %v", got)
	}
	if got := rep.Total.Percent(); got != 60 {
		t.Errorf("an excluded package is not measured; total %v", got)
	}
	for _, row := range rep.Rows {
		if row.Package == "internal/gen" {
			t.Errorf("an excluded package is not in the report")
		}
	}

	cfg.Packages["internal/policy"] = 91
	cfg.Groups["browser"] = 31
	cfg.Total = 61
	rep = Evaluate(sampleProfile(t), cfg)
	want := []string{
		"all packages together are at 60.0%, below the floor of 61.0%",
		"internal/policy is at 90.0%, below its floor of 91.0%",
		"the browser packages are at 30.0%, below their floor of 31.0%",
	}
	if strings.Join(rep.Violations, "\n") != strings.Join(want, "\n") {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(rep.Violations, "\n"), strings.Join(want, "\n"))
	}
}

func TestAFloorOnAPackageThatIsNotThereIsAViolation(t *testing.T) {
	cfg := &Config{Module: mod, Packages: map[string]float64{"internal/renamed": 80}}
	rep := Evaluate(sampleProfile(t), cfg)
	if len(rep.Violations) != 1 || !strings.Contains(rep.Violations[0], "internal/renamed has a floor but no statements") {
		t.Fatalf("a floor for a package that vanished has to be noticed: %v", rep.Violations)
	}
}

func TestBelowComparesAtThePrintedPrecision(t *testing.T) {
	if below(79.96, 80) {
		t.Error("79.96 prints as 80.0 and meets a floor of 80")
	}
	if !below(79.94, 80) {
		t.Error("79.94 prints as 79.9 and does not meet a floor of 80")
	}
}

func TestAnEmptyPackageIsFullyCovered(t *testing.T) {
	if (Stats{}).Percent() != 100 {
		t.Fatal("no statements, nothing to cover")
	}
}

func TestRatchetOnlyRaises(t *testing.T) {
	cfg := &Config{
		Module:   mod,
		Exclude:  []string{"internal/gen"},
		Browser:  []string{"internal/browser"},
		Total:    90, // above what the profile reached: stays
		Groups:   map[string]float64{"core": 10},
		Packages: map[string]float64{"internal/policy": 95},
	}
	rep := Evaluate(sampleProfile(t), cfg)
	Ratchet(rep, cfg, 1, 50)
	if got := cfg.Packages["internal/policy"]; got != 95 {
		t.Errorf("a floor is never lowered, got %v", got)
	}
	if got := cfg.Packages["internal/browser"]; got != 29 {
		t.Errorf("a package without a floor gets what it reached less the slack, got %v", got)
	}
	if got := cfg.Groups["core"]; got != 89 {
		t.Errorf("core floor %v", got)
	}
	if got := cfg.Total; got != 90 {
		t.Errorf("total floor %v", got)
	}
	// a small package does not get a floor of its own
	small := parse(t, profileText(mod+"/tiny/t.go:1.1,2.2 5 1"))
	cfg = &Config{Module: mod}
	Ratchet(Evaluate(small, cfg), cfg, 1, 50)
	if _, ok := cfg.Packages["tiny"]; ok {
		t.Errorf("a package under the minimum has no floor: %v", cfg.Packages)
	}
}

func TestSplitWritesOneProfilePerGroup(t *testing.T) {
	cfg := &Config{Module: mod, Exclude: []string{"internal/gen"}, Browser: []string{"internal/browser"}}
	dir := t.TempDir()
	if err := Split(sampleProfile(t), cfg, dir); err != nil {
		t.Fatal(err)
	}
	core, _ := os.ReadFile(filepath.Join(dir, "core.out"))
	browser, _ := os.ReadFile(filepath.Join(dir, "browser.out"))
	if !strings.HasPrefix(string(core), "mode: set\n") || !strings.HasPrefix(string(browser), "mode: set\n") {
		t.Fatalf("each file starts with the mode line:\n%s\n%s", core, browser)
	}
	if !strings.Contains(string(core), "internal/policy/p.go:1.1,2.2 90 1") || strings.Contains(string(core), "browser") {
		t.Errorf("core.out:\n%s", core)
	}
	if !strings.Contains(string(browser), "internal/browser/b.go:3.1,4.2 70 0") || strings.Contains(string(browser), "policy") {
		t.Errorf("browser.out:\n%s", browser)
	}
	if strings.Contains(string(core)+string(browser), "gen") {
		t.Errorf("an excluded package is in neither file")
	}
	// the two files read back as the same statements
	again := Evaluate(parse(t, string(core)), cfg).Total.Statements + Evaluate(parse(t, string(browser)), cfg).Total.Statements
	if again != 200 {
		t.Errorf("the parts add up to the measured statements, got %d", again)
	}
}

func writeFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunExitCodesAndOutputs(t *testing.T) {
	dir := t.TempDir()
	gomod := writeFile(t, dir, "go.mod", "module "+mod+"\n\ngo 1.22\n")
	prof := writeFile(t, dir, "coverage.out", profileText(
		mod+"/internal/policy/p.go:1.1,2.2 90 1",
		mod+"/internal/policy/p.go:3.1,4.2 10 0",
	))
	passing := writeFile(t, dir, "pass.json", `{"total": 80, "groups": {"core": 85}, "packages": {"internal/policy": 90}}`)
	failing := writeFile(t, dir, "fail.json", `{"total": 80, "groups": {"core": 85}, "packages": {"internal/policy": 95}}`)
	summary := filepath.Join(dir, "summary.md")

	var out, errOut bytes.Buffer
	if code := run([]string{"-profile", prof, "-config", passing, "-gomod", gomod, "-summary", summary}, &out, &errOut); code != 0 {
		t.Fatalf("passing run exited %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "internal/policy") || !strings.Contains(out.String(), "every package and group is at or above its floor") {
		t.Errorf("output:\n%s", out.String())
	}
	md, _ := os.ReadFile(summary)
	if !strings.Contains(string(md), "### Coverage") || !strings.Contains(string(md), "Every package and group is at or above its floor.") {
		t.Errorf("summary:\n%s", md)
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"-profile", prof, "-config", failing, "-gomod", gomod}, &out, &errOut); code != 1 {
		t.Fatalf("a package below its floor exits 1, got %d", code)
	}
	if !strings.Contains(errOut.String(), "internal/policy is at 90.0%, below its floor of 95.0%") {
		t.Errorf("stderr:\n%s", errOut.String())
	}

	for name, args := range map[string][]string{
		"no profile": {"-profile", filepath.Join(dir, "missing.out"), "-config", passing, "-gomod", gomod},
		"no config":  {"-profile", prof, "-config", filepath.Join(dir, "missing.json"), "-gomod", gomod},
		"bad flag":   {"-nonsense"},
	} {
		out.Reset()
		errOut.Reset()
		if code := run(args, &out, &errOut); code != 2 {
			t.Errorf("%s: a run that cannot be made exits 2, got %d", name, code)
		}
	}
	unknown := writeFile(t, dir, "unknown.json", `{"total": 1, "groups": {"slow": 5}}`)
	if code := run([]string{"-profile", prof, "-config", unknown, "-gomod", gomod}, &out, &errOut); code != 2 {
		t.Errorf("a group that does not exist is refused, got %d", code)
	}
	typo := writeFile(t, dir, "typo.json", `{"totl": 1}`)
	if code := run([]string{"-profile", prof, "-config", typo, "-gomod", gomod}, &out, &errOut); code != 2 {
		t.Errorf("a misspelled key is refused, got %d", code)
	}
}

func TestRunRatchetRewritesTheFloorsAndDoesNotRepeatTheModule(t *testing.T) {
	dir := t.TempDir()
	gomod := writeFile(t, dir, "go.mod", "module "+mod+"\n")
	prof := writeFile(t, dir, "coverage.out", profileText(
		mod+"/internal/policy/p.go:1.1,2.2 90 1",
		mod+"/internal/policy/p.go:3.1,4.2 10 0",
	))
	cfgFile := writeFile(t, dir, "floors.json", `{"total": 10, "groups": {}, "packages": {}}`)
	var out, errOut bytes.Buffer
	if code := run([]string{"-profile", prof, "-config", cfgFile, "-gomod", gomod, "-ratchet", "-min-statements", "10"}, &out, &errOut); code != 0 {
		t.Fatalf("ratchet exited %d: %s", code, errOut.String())
	}
	data, _ := os.ReadFile(cfgFile)
	var got Config
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Module != "" {
		t.Errorf("the module is in go.mod and not repeated: %q", got.Module)
	}
	if got.Packages["internal/policy"] != 89 || got.Groups["core"] != 89 || got.Total != 89 {
		t.Errorf("floors after the ratchet: %+v", got)
	}
	if !strings.HasSuffix(string(data), "}\n") {
		t.Errorf("the file ends with a newline")
	}
	// and the profile now passes its own floors
	out.Reset()
	if code := run([]string{"-profile", prof, "-config", cfgFile, "-gomod", gomod}, &out, &errOut); code != 0 {
		t.Fatalf("the ratcheted floors hold the profile that made them: %d %s", code, errOut.String())
	}
}
