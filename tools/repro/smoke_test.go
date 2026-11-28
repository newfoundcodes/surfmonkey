package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// These tests use the real git, bash and go on a small program, so that what the tool does to a repository is seen as it is and not
// as a made-up machine says it is. A build of the program takes seconds.

const fixtureProgram = `package main

var (
	version = "dev"
	date    = "unknown"
)

func main() { println(version, date) }
`

// fixtureBuild is a build script of the shape of scripts/build.sh: the version first, then the platforms, a binary for each in
// dist/surfmonkey-OS-ARCH. FLAGS and STAMP are what a variant changes.
const fixtureBuild = `#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="$1"; shift
DATE="@@DATE@@"
for target in "$@"; do
  os="${target%/*}"; arch="${target#*/}"
  bin="dist/surfmonkey-${os}-${arch}/surfmonkey"
  [ "$os" = "windows" ] && bin="${bin}.exe"
  mkdir -p "$(dirname "$bin")"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build @@TRIM@@ -ldflags "-s -w -X main.version=${VERSION} -X main.date=${DATE}" -o "$bin" .
done
`

type fixture struct {
	dir string
}

// newFixture makes a repository with one commit, dated 2026-11-22 10:00 at +08:00, whose build script stamps the date as
// date (a shell expression) and builds with trim (a flag, or nothing).
func newFixture(t *testing.T, date, trim string) fixture {
	t.Helper()
	if testing.Short() {
		t.Skip("builds a program with a cold build cache")
	}
	skipOnWindows(t)
	for _, tool := range []string{"git", "bash", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not available", tool)
		}
	}
	dir := t.TempDir()
	source, err := os.ReadFile("../../scripts/source-date.sh")
	if err != nil {
		t.Fatal(err)
	}
	build := strings.NewReplacer("@@DATE@@", date, "@@TRIM@@", trim).Replace(fixtureBuild)
	for name, content := range map[string]string{
		"go.mod":                 "module example.test/hello\n\ngo 1.22\n",
		"main.go":                fixtureProgram,
		"scripts/source-date.sh": string(source),
		"scripts/build.sh":       build,
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test",
			"GIT_AUTHOR_DATE=2026-11-22T10:00:00+08:00", "GIT_COMMITTER_DATE=2026-11-22T10:00:00+08:00")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	return fixture{dir}
}

// outcome is what a check of the fixture did: what it printed, where it kept the builds and the error that it ended with.
type outcome struct {
	out, errb, keep string
	err             error
}

func (f fixture) check(t *testing.T) outcome {
	t.Helper()
	var out, errb bytes.Buffer
	a := &app{d: realDeps(), stdout: &out, stderr: &errb}
	keep := filepath.Join(t.TempDir(), "kept")
	err := a.check(checkOpts{
		buildOpts: buildOpts{repo: f.dir, script: "scripts/build.sh", targets: []string{runtime.GOOS + "/" + runtime.GOARCH}},
		settle:    1100 * time.Millisecond, // more than a second, for a clock that counts seconds
		keep:      keep,
	})
	return outcome{out.String(), errb.String(), keep, err}
}

func TestSmokeABuildThatIsReproduciblePasses(t *testing.T) {
	f := newFixture(t, "$(scripts/source-date.sh)", "-trimpath")
	r := f.check(t)
	if r.err != nil {
		t.Fatalf("%v\n%s\n%s", r.err, r.out, r.errb)
	}
	if !strings.Contains(r.out, "are the same in every build") {
		t.Errorf("the result:\n%s", r.out)
	}
	// The date in the binary is the one of the commit, 10:00 at +08:00, and not of the build.
	bin := filepath.Join(r.keep, "a", "surfmonkey", filepath.FromSlash(binaryPath(runtime.GOOS+"/"+runtime.GOARCH)))
	cmd := exec.Command(bin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the binary: %v", err)
	}
	if got := strings.TrimSpace(stderr.String()); got != "0.0.0-repro+"+commitOf(t, f.dir)[:12]+" 2026-11-22T02:00:00Z" {
		t.Errorf("the binary says %q", got)
	}
}

func commitOf(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestSmokeABuildThatEmbedsTheClockFails(t *testing.T) {
	f := newFixture(t, "$(date -u +%s)", "-trimpath")
	r := f.check(t)
	if !errors.Is(r.err, errDiffer) {
		t.Fatalf("the error is %v\n%s\n%s", r.err, r.out, r.errb)
	}
	if !strings.Contains(r.out, "DIFFERENT") {
		t.Errorf("the result:\n%s", r.out)
	}
	// The explanation shows what is around the first byte that differs, in each file, and the two are not the same.
	m := regexp.MustCompile(`around it in a: (.*)\n\s+around it in b: (.*)\n`).FindStringSubmatch(r.errb)
	if m == nil || m[1] == m[2] {
		t.Errorf("no sign of what differs:\n%s", r.errb)
	}
}

func TestSmokeABuildThatEmbedsTheFolderFails(t *testing.T) {
	// Without -trimpath the folder that the program was built in is in the binary, and the two clones are in different ones.
	f := newFixture(t, "$(scripts/source-date.sh)", "")
	r := f.check(t)
	if !errors.Is(r.err, errDiffer) {
		t.Fatalf("the error is %v\n%s\n%s", r.err, r.out, r.errb)
	}
	if !regexp.MustCompile(`\d+ of \d+ bytes differ; the first is at offset \d+`).MatchString(r.errb) && !strings.Contains(r.errb, "the sizes differ") {
		t.Errorf("no word of where the files differ:\n%s", r.errb)
	}
}

// skipOnWindows skips a test of the build scripts, which are bash scripts: on Windows the first bash on the path may be the one of
// WSL, which is a different machine, and the scripts are built and checked on Linux and macOS.
func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the build scripts are checked on Linux and macOS")
	}
}

func TestSourceDateScript(t *testing.T) {
	skipOnWindows(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not available")
	}
	script, err := filepath.Abs("../../scripts/source-date.sh")
	if err != nil {
		t.Fatal(err)
	}
	run := func(dir string, env ...string) (string, string, error) {
		cmd := exec.Command("bash", script)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), append([]string{"SOURCE_DATE_EPOCH="}, env...)...)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		return strings.TrimSpace(out.String()), errb.String(), err
	}
	// Outside any repository, git finds nothing to ask.
	elsewhere := t.TempDir()
	noGit := "GIT_CEILING_DIRECTORIES=" + filepath.Dir(elsewhere)

	for epoch, want := range map[string]string{
		"1795341600":  "2026-11-22T10:00:00Z",
		"0":           "1970-01-01T00:00:00Z",
		"4102444800":  "2100-01-01T00:00:00Z",
		"00000000042": "1970-01-01T00:00:42Z",
	} {
		if got, _, err := run(elsewhere, noGit, "SOURCE_DATE_EPOCH="+epoch); err != nil || got != want {
			t.Errorf("SOURCE_DATE_EPOCH=%s: %q, %v, want %s", epoch, got, err, want)
		}
	}
	for _, bad := range []string{"abc", "-5", "1.5", "12 34", "1e3", "$(touch pwned)"} {
		if got, stderr, err := run(elsewhere, noGit, "SOURCE_DATE_EPOCH="+bad); err == nil || got != "" || !strings.Contains(stderr, "not a number") {
			t.Errorf("SOURCE_DATE_EPOCH=%q: %q, %q, %v", bad, got, stderr, err)
		}
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "pwned")); err == nil {
		t.Error("the value of the variable was run")
	}

	// No variable and no repository: the time of the build, which is the one case where two builds differ.
	got, _, err := run(elsewhere, noGit)
	if err != nil {
		t.Fatal(err)
	}
	when, err := time.Parse("2006-01-02T15:04:05Z", got)
	if err != nil || time.Since(when) > time.Minute || time.Until(when) > time.Minute {
		t.Errorf("without a repository: %q (%v)", got, err)
	}

	// A repository: the time of its commit, in UTC, and an environment variable beats it.
	repo := newFixture(t, "$(scripts/source-date.sh)", "-trimpath")
	if got, _, err := run(repo.dir); err != nil || got != "2026-11-22T02:00:00Z" {
		t.Errorf("in a repository: %q, %v", got, err)
	}
	if got, _, err := run(repo.dir, "SOURCE_DATE_EPOCH="+strconv.Itoa(86400)); err != nil || got != "1970-01-02T00:00:00Z" {
		t.Errorf("the variable in a repository: %q, %v", got, err)
	}
}
