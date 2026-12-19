package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	hashA = "a371e46400000000000000000000000000000000000000000000000000000001"
	hashB = "b2cd0c0a00000000000000000000000000000000000000000000000000000002"
	hashC = "c0ffee0000000000000000000000000000000000000000000000000000000003"
)

func sampleReport() Report {
	return Report{
		Version: "0.0.0-repro+0123456789ab",
		Commit:  "0123456789abcdef0123456789abcdef01234567",
		Go:      "go1.26.0",
		Builder: "linux/amd64",
		Binaries: []Binary{
			{Target: "linux/amd64", File: "dist/surfmonkey-linux-amd64/surfmonkey", SHA256: hashA, Size: 1234},
			{Target: "windows/amd64", File: "dist/surfmonkey-windows-amd64/surfmonkey.exe", SHA256: hashB, Size: 2345},
		},
	}
}

func TestParseTargets(t *testing.T) {
	repo := t.TempDir() // no list of platforms: only os/arch is understood
	got, err := parseTargets("linux/amd64, windows/arm64 darwin/arm64,linux/amd64", repo)
	if err != nil || strings.Join(got, "|") != "linux/amd64|windows/arm64|darwin/arm64" {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{"", " , ", "linux", "Linux/amd64", "linux/amd64;rm", "linux//amd64", "../x/y", "linux/amd64/v2"} {
		if got, err := parseTargets(bad, repo); err == nil {
			t.Errorf("%q accepted as %v", bad, got)
		}
	}
}

func TestParseTargetsTakesTheNamesOfTheListOfTheCheckout(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	list := "linux/amd64 embedded\nlinux/arm64 embedded\ndarwin/arm64 embedded\nfreebsd/amd64 slim\n"
	if err := os.WriteFile(filepath.Join(repo, "scripts", "platforms"), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	for spec, want := range map[string]string{
		"embedded":                  "linux/amd64|linux/arm64|darwin/arm64",
		"slim":                      "freebsd/amd64",
		"all":                       "linux/amd64|linux/arm64|darwin/arm64|freebsd/amd64",
		"linux":                     "linux/amd64|linux/arm64",
		"linux/arm64,embedded,slim": "linux/arm64|linux/amd64|darwin/arm64|freebsd/amd64",
		"windows/arm64 freebsd":     "windows/arm64|freebsd/amd64", // an os/arch is taken as it is, the list is for names
	} {
		got, err := parseTargets(spec, repo)
		if err != nil || strings.Join(got, "|") != want {
			t.Errorf("%q: got %v, %v, want %s", spec, got, err, want)
		}
	}
	for _, bad := range []string{"windows", "Embedded", "embedded;rm", "all/"} {
		if got, err := parseTargets(bad, repo); err == nil {
			t.Errorf("%q accepted as %v", bad, got)
		}
	}
}

func TestAReportThatIsRightIsAccepted(t *testing.T) {
	if err := sampleReport().validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAReportThatIsWrongIsNot(t *testing.T) {
	cases := map[string]func(r *Report){
		"no version":               func(r *Report) { r.Version = "" },
		"a version with a space":   func(r *Report) { r.Version = "1.0 beta" },
		"a version with a newline": func(r *Report) { r.Version = "1.0\nx=1" },
		"a short commit":           func(r *Report) { r.Commit = "0123456" },
		"an upper case commit":     func(r *Report) { r.Commit = strings.ToUpper(r.Commit) },
		"a development Go":         func(r *Report) { r.Go = "devel go1.27-abc" },
		"no Go":                    func(r *Report) { r.Go = "" },
		"a builder":                func(r *Report) { r.Builder = "my laptop" },
		"no binary":                func(r *Report) { r.Binaries = nil },
		"a target":                 func(r *Report) { r.Binaries[0].Target = "linux" },
		"a target twice":           func(r *Report) { r.Binaries[1].Target = r.Binaries[0].Target },
		"a file that is absolute":  func(r *Report) { r.Binaries[0].File = "/etc/passwd" },
		"a file that climbs":       func(r *Report) { r.Binaries[0].File = "dist/../../x" },
		"a file with a space":      func(r *Report) { r.Binaries[0].File = "dist/a b" },
		"a hash that is short":     func(r *Report) { r.Binaries[0].SHA256 = "abc" },
		"a hash in capitals":       func(r *Report) { r.Binaries[0].SHA256 = strings.ToUpper(hashA) },
		"a size of zero":           func(r *Report) { r.Binaries[0].Size = 0 },
	}
	for name, mutate := range cases {
		r := sampleReport()
		r.Binaries = append([]Binary(nil), r.Binaries...)
		mutate(&r)
		if err := r.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAReportIsWrittenAndReadBack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out", "deeper")
	want := sampleReport()
	if err := writeReport(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := readReport(filepath.Join(dir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != want.Version || got.Commit != want.Commit || len(got.Binaries) != 2 || got.Binaries[1] != want.Binaries[1] {
		t.Errorf("got %+v", got)
	}
	if err := writeReport(dir, Report{}); err == nil {
		t.Error("a report that is not right was written")
	}
	if err := writeReport(filepath.Join(dir, "report.json", "x"), want); err == nil {
		t.Error("a folder that cannot be made was accepted")
	}
}

func TestAReportThatCameFromAnotherJobIsReadWithCare(t *testing.T) {
	dir := t.TempDir()
	good, _ := json.Marshal(sampleReport())
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for name, content := range map[string]string{
		"not JSON":              "<html>",
		"an unknown field":      strings.Replace(string(good), `"version"`, `"extra":1,"version"`, 1),
		"data after the report": string(good) + string(good),
		"a wrong value":         strings.Replace(string(good), `"go1.26.0"`, `"go one"`, 1),
		"empty":                 "",
		"too big":               string(good) + strings.Repeat(" ", maxReport),
	} {
		if r, err := readReport(write("r.json", content)); err == nil {
			t.Errorf("%s: accepted, as %+v", name, r)
		}
	}
	if _, err := readReport(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("a report that is not there was read")
	}
	if _, err := readReport(write("ok.json", string(good))); err != nil {
		t.Errorf("a good report: %v", err)
	}
}

func named(name string, r Report) input { return input{name: name, report: r} }

func TestCompareSaysWhichBinariesAreTheSame(t *testing.T) {
	a, b := sampleReport(), sampleReport()
	cmp, err := compare([]input{named("one", a), named("two", b)})
	if err != nil {
		t.Fatal(err)
	}
	if !cmp.identical() || len(cmp.differing()) != 0 || len(cmp.rows) != 2 {
		t.Fatalf("%+v", cmp)
	}
	text, md := cmp.text(), cmp.markdown()
	for _, want := range []string{"all 2 binaries are the same in every build", "linux/amd64", "windows/amd64", "identical", "one", "two", "go1.26.0", "0123456789ab"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text lacks %q:\n%s", want, text)
		}
	}
	for _, want := range []string{"### Reproducible build", "| Platform | a | b | Result |", "| `linux/amd64` | `a371e46400000000` | `a371e46400000000` | identical |"} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown lacks %q:\n%s", want, md)
		}
	}

	b.Binaries = append([]Binary(nil), b.Binaries...)
	b.Binaries[1].SHA256 = hashC
	cmp, err = compare([]input{named("one", a), named("two", b)})
	if err != nil {
		t.Fatal(err)
	}
	if cmp.identical() || strings.Join(cmp.differing(), ",") != "windows/amd64" {
		t.Errorf("differing: %v", cmp.differing())
	}
	if text := cmp.text(); !strings.Contains(text, "1 of 2 binaries differ: windows/amd64") || !strings.Contains(text, "DIFFERENT") {
		t.Errorf("the text:\n%s", text)
	}
	if md := cmp.markdown(); !strings.Contains(md, "DIFFERENT") {
		t.Errorf("the Markdown:\n%s", md)
	}
}

func TestACompareOfThreeAndOfPlatformsOneBuildLacks(t *testing.T) {
	a, b, c := sampleReport(), sampleReport(), sampleReport()
	c.Binaries = c.Binaries[:1]
	b.Builder = "darwin/arm64"
	cmp, err := compare([]input{named("linux", a), named("macos", b), named("windows", c)})
	if err != nil {
		t.Fatal(err)
	}
	// A build that made no binary for a platform has not made the same one.
	if cmp.identical() || strings.Join(cmp.differing(), ",") != "windows/amd64" {
		t.Errorf("differing: %v", cmp.differing())
	}
	if text := cmp.text(); !strings.Contains(text, "(none)") {
		t.Errorf("no sign of the missing binary:\n%s", text)
	}
}

func TestReportsOfBuildsThatAreNotMeantToBeTheSameAreRefused(t *testing.T) {
	base := sampleReport()
	for name, mutate := range map[string]func(r *Report){
		"commit":  func(r *Report) { r.Commit = strings.Repeat("f", 40) },
		"version": func(r *Report) { r.Version = "9.9.9" },
		"go":      func(r *Report) { r.Go = "go1.27.1" },
		"bundled": func(r *Report) { r.Bundled = true },
	} {
		other := sampleReport()
		mutate(&other)
		if _, err := compare([]input{named("one", base), named("two", other)}); err == nil || !strings.Contains(err.Error(), "not of the same build") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := compare([]input{named("one", base)}); err == nil {
		t.Error("one report was compared with nothing")
	}
	if (comparison{}).identical() {
		t.Error("a comparison of nothing is not a pass")
	}
}
