package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	testVersion = "1.2.3"
	testDate    = "2026-11-22"
	templates   = "../../packaging"
)

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// releaseSums is the SHA256SUMS of a complete release in which the checksum of
// every asset is the checksum of its name, so a manifest that pairs a URL with
// the wrong checksum is visible.
func releaseSums(t *testing.T) map[string]string {
	t.Helper()
	sums := map[string]string{}
	for _, pattern := range assets {
		name := strings.ReplaceAll(pattern, "%s", testVersion)
		sums[name] = sum(name)
	}
	for _, other := range []string{"surfmonkey_1.2.3-1_amd64.deb", "SHA256SUMS.sigstore.json"} {
		sums[other] = sum(other)
	}
	return sums
}

func render1(t *testing.T, sums map[string]string) string {
	t.Helper()
	out := t.TempDir()
	if _, err := generate(templates, out, testVersion, testDate, sums); err != nil {
		t.Fatal(err)
	}
	return out
}

func read(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func asset(pattern string) string { return strings.ReplaceAll(pattern, "%s", testVersion) }

func TestParseSums(t *testing.T) {
	a, b := sum("a"), sum("b")
	got, err := parseSums(strings.NewReader("# comment\n" + a + "  one.tar.gz\n\n" + b + " *two.zip\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["one.tar.gz"] != a || got["two.zip"] != b {
		t.Fatalf("parsed %v", got)
	}
	for name, in := range map[string]string{
		"short hash": "abc  file\n",
		"upper case": strings.ToUpper(a) + "  file\n",
		"no name":    a + "\n",
		"duplicate":  a + "  f\n" + b + "  f\n",
	} {
		if _, err := parseSums(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestHomebrewFormula(t *testing.T) {
	out := render1(t, releaseSums(t))
	formula := read(t, out, "homebrew", "surfmonkey.rb")
	if !strings.Contains(formula, `version "`+testVersion+`"`) {
		t.Error("version not filled in")
	}
	// Every url line is followed by the checksum of the archive it names.
	re := regexp.MustCompile(`url ".*/(surfmonkey-#\{version\}-[a-z]+-[a-z0-9]+\.tar\.gz)"\n\s+sha256 "([0-9a-f]{64})"`)
	matches := re.FindAllStringSubmatch(formula, -1)
	if len(matches) != 4 {
		t.Fatalf("found %d url/sha256 pairs, want 4", len(matches))
	}
	for _, m := range matches {
		name := strings.ReplaceAll(m[1], "#{version}", testVersion)
		if m[2] != sum(name) {
			t.Errorf("%s has checksum %s, want %s", name, m[2], sum(name))
		}
	}
	if strings.Contains(formula, "@") {
		t.Error("a placeholder was left in the formula")
	}
}

func TestScoopManifest(t *testing.T) {
	out := render1(t, releaseSums(t))
	var m struct {
		Version      string `json:"version"`
		Bin          string `json:"bin"`
		Architecture map[string]struct {
			URL  string `json:"url"`
			Hash string `json:"hash"`
		} `json:"architecture"`
		Autoupdate struct {
			Architecture map[string]struct {
				URL string `json:"url"`
			} `json:"architecture"`
		} `json:"autoupdate"`
	}
	if err := json.Unmarshal([]byte(read(t, out, "scoop", "surfmonkey.json")), &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != testVersion || m.Bin != "surfmonkey.exe" {
		t.Errorf("version %q, bin %q", m.Version, m.Bin)
	}
	for arch, pattern := range map[string]string{"64bit": assets["SHA256_WINDOWS_AMD64_ZIP"], "arm64": assets["SHA256_WINDOWS_ARM64_ZIP"]} {
		name := asset(pattern)
		got := m.Architecture[arch]
		if got.Hash != sum(name) || got.URL != releaseURL+"v"+testVersion+"/"+name {
			t.Errorf("%s: %+v", arch, got)
		}
		// Scoop's own substitution of the autoupdate URL gives the same URL.
		auto := strings.ReplaceAll(m.Autoupdate.Architecture[arch].URL, "$version", testVersion)
		if auto != got.URL {
			t.Errorf("%s: autoupdate URL %q does not produce %q", arch, auto, got.URL)
		}
	}
}

func TestWingetManifests(t *testing.T) {
	out := render1(t, releaseSums(t))
	dir := filepath.Join(out, "winget", "manifests", "n", "NewFoundCodes", "Surfmonkey", testVersion)
	type common struct {
		PackageIdentifier string `yaml:"PackageIdentifier"`
		PackageVersion    string `yaml:"PackageVersion"`
		ManifestType      string `yaml:"ManifestType"`
		ManifestVersion   string `yaml:"ManifestVersion"`
	}
	var installer struct {
		common      `yaml:",inline"`
		ReleaseDate string `yaml:"ReleaseDate"`
		Installers  []struct {
			Architecture    string `yaml:"Architecture"`
			InstallerURL    string `yaml:"InstallerUrl"`
			InstallerSha256 string `yaml:"InstallerSha256"`
		} `yaml:"Installers"`
	}
	var version, locale struct {
		common `yaml:",inline"`
	}
	for file, into := range map[string]any{
		"NewFoundCodes.Surfmonkey.yaml":              &version,
		"NewFoundCodes.Surfmonkey.installer.yaml":    &installer,
		"NewFoundCodes.Surfmonkey.locale.en-US.yaml": &locale,
	} {
		if err := yaml.Unmarshal([]byte(read(t, dir, file)), into); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	for name, c := range map[string]common{"version": version.common, "installer": installer.common, "locale": locale.common} {
		if c.PackageIdentifier != "NewFoundCodes.Surfmonkey" || c.PackageVersion != testVersion || c.ManifestVersion != "1.10.0" {
			t.Errorf("%s manifest: %+v", name, c)
		}
	}
	if version.ManifestType != "version" || installer.ManifestType != "installer" || locale.ManifestType != "defaultLocale" {
		t.Errorf("manifest types %q %q %q", version.ManifestType, installer.ManifestType, locale.ManifestType)
	}
	if installer.ReleaseDate != testDate {
		t.Errorf("release date %q", installer.ReleaseDate)
	}
	want := map[string]string{"x64": asset(assets["SHA256_WINDOWS_AMD64_MSI"]), "arm64": asset(assets["SHA256_WINDOWS_ARM64_MSI"])}
	if len(installer.Installers) != len(want) {
		t.Fatalf("%d installers", len(installer.Installers))
	}
	for _, in := range installer.Installers {
		name := want[in.Architecture]
		if in.InstallerSha256 != sum(name) || in.InstallerURL != releaseURL+"v"+testVersion+"/"+name {
			t.Errorf("%s: %+v", in.Architecture, in)
		}
	}
}

// quoted returns the quoted strings inside the first `name=( ... )` array.
func quoted(t *testing.T, pkgbuild, name string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?s)\n` + regexp.QuoteMeta(name) + `=\((.*?)\)\n`).FindStringSubmatch(pkgbuild)
	if m == nil {
		t.Fatalf("no %s array", name)
	}
	quoted := regexp.MustCompile(`"([^"]*)"|'([^']*)'`).FindAllStringSubmatch(m[1], -1)
	out := make([]string, 0, len(quoted))
	for _, q := range quoted {
		out = append(out, q[1]+q[2])
	}
	return out
}

func TestPKGBUILDCarriesTheChecksumsOfItsSources(t *testing.T) {
	out := render1(t, releaseSums(t))
	pkgbuild := read(t, out, "aur", "PKGBUILD")
	if !strings.Contains(pkgbuild, "\npkgver="+testVersion+"\n") {
		t.Error("pkgver not filled in")
	}
	sources := quoted(t, pkgbuild, "source")
	sums := quoted(t, pkgbuild, "sha256sums")
	if len(sources) == 0 || len(sources) != len(sums) {
		t.Fatalf("%d sources, %d checksums", len(sources), len(sums))
	}
	for i, s := range sources {
		file := strings.ReplaceAll(s, "${_name}", "surfmonkey")
		b, err := os.ReadFile(filepath.Join(out, "aur", file))
		if err != nil {
			t.Fatalf("source %s was not written next to the PKGBUILD: %v", file, err)
		}
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != sums[i] {
			t.Errorf("source %d (%s): checksum %s does not match the file", i, file, sums[i])
		}
	}
	for arch, pattern := range map[string]string{"x86_64": assets["SHA256_LINUX_AMD64"], "aarch64": assets["SHA256_LINUX_ARM64"]} {
		src := quoted(t, pkgbuild, "source_"+arch)
		got := quoted(t, pkgbuild, "sha256sums_"+arch)
		name := asset(pattern)
		if len(src) != 1 || len(got) != 1 {
			t.Fatalf("%s: %v %v", arch, src, got)
		}
		url := strings.NewReplacer("${pkgver}", testVersion, "${_name}", "surfmonkey").Replace(src[0])
		if got[0] != sum(name) || !strings.HasSuffix(url, releaseURL+"v"+testVersion+"/"+name) {
			t.Errorf("%s: %v %v", arch, url, got)
		}
	}
	if install := regexp.MustCompile(`\ninstall="?\$\{_name\}\.install"?\n`); !install.MatchString(pkgbuild) {
		t.Error("the install script is not referenced")
	}
	if _, err := os.Stat(filepath.Join(out, "aur", "surfmonkey.install")); err != nil {
		t.Error("the install script was not written next to the PKGBUILD")
	}
}

func TestRenderedScriptsAreSyntacticallyValid(t *testing.T) {
	out := render1(t, releaseSums(t))
	for _, c := range []struct {
		tool string
		args []string
	}{
		{"bash", []string{"-n", filepath.Join(out, "aur", "PKGBUILD")}},
		{"bash", []string{"-n", filepath.Join(out, "aur", "surfmonkey.install")}},
		{"ruby", []string{"-c", filepath.Join(out, "homebrew", "surfmonkey.rb")}},
	} {
		path, err := exec.LookPath(c.tool)
		if err != nil {
			t.Logf("%s is not installed: skipping %v", c.tool, c.args)
			continue
		}
		if b, err := exec.Command(path, c.args...).CombinedOutput(); err != nil {
			t.Errorf("%s %v: %v\n%s", c.tool, c.args, err, b)
		}
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	sums := releaseSums(t)
	a, b := render1(t, sums), render1(t, sums)
	var files []string
	_ = filepath.Walk(a, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(a, p)
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(files)
	if len(files) != 12 {
		t.Fatalf("wrote %d files: %v", len(files), files)
	}
	for _, f := range files {
		if !bytes.Equal([]byte(read(t, a, f)), []byte(read(t, b, f))) {
			t.Errorf("%s differs between runs", f)
		}
	}
}

func TestEveryAssetMustBeListed(t *testing.T) {
	for placeholder, pattern := range assets {
		sums := releaseSums(t)
		delete(sums, asset(pattern))
		_, err := generate(templates, t.TempDir(), testVersion, testDate, sums)
		if err == nil || !strings.Contains(err.Error(), asset(pattern)) {
			t.Errorf("%s: without %s the error is %v", placeholder, asset(pattern), err)
		}
	}
}

func TestOnlyStableReleasesAndDates(t *testing.T) {
	sums := releaseSums(t)
	for _, v := range []string{"1.2.3-rc.1", "1.2", "v1.2.3", "1.2.3+build", ""} {
		if _, err := generate(templates, t.TempDir(), v, testDate, sums); err == nil {
			t.Errorf("version %q accepted", v)
		}
	}
	for _, d := range []string{"22/11/2026", "2026-11-2", ""} {
		if _, err := generate(templates, t.TempDir(), testVersion, d, sums); err == nil {
			t.Errorf("date %q accepted", d)
		}
	}
}

func TestRunStripsTheLeadingV(t *testing.T) {
	dir := t.TempDir()
	sums := releaseSums(t)
	lines := make([]string, 0, len(sums))
	for name, h := range sums {
		lines = append(lines, h+"  "+name)
	}
	sumsFile := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sumsFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	args := []string{"-version", "v" + testVersion, "-sums", sumsFile, "-templates", templates, "-out", filepath.Join(dir, "out"), "-date", testDate}
	if err := run(args, &stdout); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), filepath.Join("Surfmonkey", testVersion, "NewFoundCodes.Surfmonkey.installer.yaml")) {
		t.Errorf("did not list the winget installer manifest:\n%s", stdout.String())
	}
	if err := run([]string{"-version", testVersion}, &stdout); err == nil {
		t.Error("ran without -sums")
	}
}

// tree reads every file under dir, keyed by its path relative to dir.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		files[filepath.ToSlash(rel)] = read(t, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestExampleModeRendersWithMadeUpChecksums(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	var stdout bytes.Buffer
	args := []string{"-version", "v" + testVersion, "-example", "-templates", templates, "-out", out, "-date", testDate}
	if err := run(args, &stdout); err != nil {
		t.Fatal(err)
	}
	got, want := tree(t, out), tree(t, render1(t, releaseSums(t)))
	if len(got) != 12 {
		t.Errorf("wrote %d files", len(got))
	}
	for name, content := range want {
		if got[name] != content {
			t.Errorf("%s differs from the rendering with the sums of a release in which every checksum is the checksum of its name", name)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s was not expected", name)
		}
	}
}

func TestExampleSumsListTheAssetsOfTheTable(t *testing.T) {
	sums := exampleSums(testVersion)
	if len(sums) != len(assets) {
		t.Fatalf("%d checksums for %d assets", len(sums), len(assets))
	}
	for _, pattern := range assets {
		name := asset(pattern)
		if sums[name] != sum(name) {
			t.Errorf("%s: %q, want the checksum of its name", name, sums[name])
		}
	}
}

func TestSumsAndExampleAreExclusive(t *testing.T) {
	dir := t.TempDir()
	sumsFile := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sumsFile, []byte(sum("x")+"  x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	common := []string{"-version", testVersion, "-templates", templates, "-out", filepath.Join(dir, "out"), "-date", testDate}
	for name, extra := range map[string][]string{
		"both":    {"-example", "-sums", sumsFile},
		"neither": {},
	} {
		if err := run(append(append([]string{}, common...), extra...), &stdout); err == nil || !strings.Contains(err.Error(), "-example") {
			t.Errorf("%s: err = %v, want the usage error", name, err)
		}
	}
	if err := run([]string{"-example"}, &stdout); err == nil || !strings.Contains(err.Error(), "-version") {
		t.Errorf("without a version: %v", err)
	}
	if err := run(append(append([]string{}, common...), "-example", "-version", "1.2.3-rc.1"), &stdout); err == nil || !strings.Contains(err.Error(), "stable") {
		t.Errorf("a pre-release in example mode: %v", err)
	}
}

func TestSumsFileProblemsNameTheFile(t *testing.T) {
	dir := t.TempDir()
	var stdout bytes.Buffer
	args := func(sums string) []string {
		return []string{"-version", testVersion, "-sums", sums, "-templates", templates, "-out", filepath.Join(dir, "out"), "-date", testDate}
	}
	missing := filepath.Join(dir, "nowhere", "SHA256SUMS")
	if err := run(args(missing), &stdout); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("a missing file: %v", err)
	}
	garbage := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(garbage, []byte("this is not a checksum\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(args(garbage), &stdout); err == nil || !strings.Contains(err.Error(), garbage) || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("a malformed file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "out")); err == nil {
		t.Error("something was written although the checksums could not be read")
	}
}

func TestRenderReportsEveryProblem(t *testing.T) {
	vars := map[string]string{"VERSION": testVersion}
	text, problems := render("@VERSION@ @NOPE@ @SHA256_LINUX_AMD64@ @NOPE@ a@b.dev", vars, map[string]string{}, testVersion)
	if len(problems) != 2 {
		t.Fatalf("problems: %v", problems)
	}
	if !strings.Contains(problems[0]+problems[1], "@NOPE@") || !strings.Contains(problems[0]+problems[1], "surfmonkey-1.2.3-linux-amd64.tar.gz") {
		t.Errorf("problems: %v", problems)
	}
	if !strings.HasPrefix(text, testVersion+" ") || !strings.HasSuffix(text, "a@b.dev") {
		t.Errorf("text %q", text)
	}
}

func TestCheckAssets(t *testing.T) {
	sums := map[string]string{"surfmonkey-1.2.3-linux-amd64.tar.gz": sum("x")}
	ok := "url \"" + releaseURL + "v#{version}/surfmonkey-#{version}-linux-amd64.tar.gz\"\n" +
		"autoupdate $version: " + releaseURL + "v$version/anything.zip\n"
	if problems := checkAssets(ok, testVersion, sums); len(problems) != 0 {
		t.Errorf("a correct manifest has problems: %v", problems)
	}
	other := releaseURL + "v1.2.4/surfmonkey-1.2.4-linux-amd64.tar.gz"
	if problems := checkAssets(other, testVersion, sums); len(problems) != 2 {
		t.Errorf("a URL of another release: %v", problems)
	}
	missing := releaseURL + "v1.2.3/surfmonkey-1.2.3-freebsd-amd64.tar.gz"
	if problems := checkAssets(missing, testVersion, sums); len(problems) != 1 || !strings.Contains(problems[0], "freebsd") {
		t.Errorf("an unlisted asset: %v", problems)
	}
}

func TestEveryTemplateIsReachable(t *testing.T) {
	// Every template the tool renders, and every file it copies, exists: a
	// renamed file is found here instead of at release time.
	for _, m := range manifests {
		if _, err := os.Stat(filepath.Join(templates, filepath.FromSlash(m.template))); err != nil {
			t.Errorf("%s: %v", m.name, err)
		}
	}
	for _, a := range aurFiles {
		if _, err := os.Stat(filepath.Join(templates, filepath.FromSlash(a.from))); err != nil {
			t.Errorf("%s: %v", a.from, err)
		}
	}
}
