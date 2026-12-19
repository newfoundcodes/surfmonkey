package ciconfig_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/build/constraint"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/tools/internal/platforms"
)

// scripts/platforms is the one list of the platforms that are built. These are the places that spell a platform and cannot be
// written from it, held to it: a platform that is added to the list and left out of one of them fails the test that names it.
// The matrices that can be written are written by `make platforms`, which these tests also hold the workflows to.

func platformList(t *testing.T) platforms.List {
	t.Helper()
	l, err := platforms.Read(repo(t))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// compare says how two sets of names differ, and nothing when they do not.
func compare(got, want []string) (missing, extra []string) {
	in := func(set []string, s string) bool {
		for _, x := range set {
			if x == s {
				return true
			}
		}
		return false
	}
	for _, w := range want {
		if !in(got, w) {
			missing = append(missing, w)
		}
	}
	for _, g := range got {
		if !in(want, g) {
			extra = append(extra, g)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

// sameSet fails the test when two sets of names are not the same, and says what each lacks.
func sameSet(t *testing.T, what string, got, want []string) {
	t.Helper()
	missing, extra := compare(got, want)
	if len(missing) > 0 || len(extra) > 0 {
		t.Errorf("%s: it lacks %v and has %v that the list does not have", what, missing, extra)
	}
}

func TestTheMatricesOfTheWorkflowsAreWrittenFromTheListOfPlatforms(t *testing.T) {
	mismatches, blocks, err := platforms.Sync(repo(t), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range mismatches {
		t.Errorf("%s: run make platforms", m)
	}
	// The matrices of the build and of the slim build of ci.yml are written from the list. A workflow that has lost its
	// markers is left to be edited by hand, which a check of the lines between them cannot see.
	found, err := platforms.Blocks(readFile(t, ".github/workflows/ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(found))
	for _, b := range found {
		names = append(names, b.Name)
	}
	sameSet(t, "the blocks of ci.yml that are written from the list", names, []string{"embedded", "slim"})
	if blocks < 2 {
		t.Errorf("only %d blocks of the workflows are written from the list", blocks)
	}
}

// The build script reads the list with awk and the tools read it with Go, and a name has to mean the same to both.
func TestTheBuildScriptReadsTheListAsTheToolsDo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the build script runs in Git Bash on Windows, and which bash this finds depends on the machine")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("no awk")
	}
	l := platformList(t)
	list := func(args ...string) (string, string, error) {
		cmd := exec.Command(bash, append([]string{"scripts/build.sh", "--list"}, args...)...)
		cmd.Dir = repo(t)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}

	names := append([]string{platforms.All, string(platforms.Embedded), string(platforms.Slim)}, l.OSes()...)
	names = append(names, l.Strings()...)
	for _, name := range names {
		out, stderr, err := list(name)
		if err != nil {
			t.Errorf("--list %s: %v: %s", name, err, stderr)
			continue
		}
		got, want := strings.Fields(out), l.Select(name).Strings()
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("--list %s: the script says %v and the tool says %v", name, got, want)
		}
	}
	// With no name it lists them all, and names that overlap list a platform once.
	if out, _, err := list(); err != nil || strings.Join(strings.Fields(out), " ") != strings.Join(l.Strings(), " ") {
		t.Errorf("--list with no name: %q, %v", out, err)
	}
	// Names that overlap list a platform once, where the first name that stands for it lists it.
	overlap := []string{l[len(l)-1].String(), l[0].OS, platforms.All}
	var want []string
	seen := map[string]bool{}
	for _, name := range overlap {
		for _, p := range l.Select(name).Strings() {
			if !seen[p] {
				seen[p] = true
				want = append(want, p)
			}
		}
	}
	if out, _, err := list(overlap...); err != nil || strings.Join(strings.Fields(out), " ") != strings.Join(want, " ") {
		t.Errorf("--list %v: %q, %v, want %v", overlap, out, err, want)
	}
	// A name that stands for nothing is refused, with the status 2 and the reason.
	_, stderr, err := list("riscv")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(stderr, "riscv is not a platform of scripts/platforms") {
		t.Errorf("--list riscv: %v, %q", err, stderr)
	}
}

// A platform that has an embedded browser has the browser that the lock file pins and the file that embeds it, and one that has
// none has neither, and is the one that the file for the platforms with nothing to embed is for.
func TestEveryEmbeddedPlatformHasItsBrowserAndEveryOtherHasNone(t *testing.T) {
	l := platformList(t)
	embeddedPlatforms := l.Select(string(platforms.Embedded))
	embedded := make([]string, 0, len(embeddedPlatforms))
	for _, p := range embeddedPlatforms {
		embedded = append(embedded, p.Dash())
	}

	var lock struct {
		Platforms map[string]json.RawMessage `json:"platforms"`
	}
	if err := json.Unmarshal([]byte(readFile(t, "internal/bundled/browsers.lock.json")), &lock); err != nil {
		t.Fatal(err)
	}
	pinned := make([]string, 0, len(lock.Platforms))
	for p := range lock.Platforms {
		pinned = append(pinned, p)
	}
	sameSet(t, "the platforms that internal/bundled/browsers.lock.json pins a browser for (go run ./tools/bundle lock)", pinned, embedded)

	files, err := filepath.Glob(filepath.Join(repo(t), "internal", "bundled", "embed_*_*.go"))
	if err != nil {
		t.Fatal(err)
	}
	embedding := make([]string, 0, len(files))
	for _, f := range files {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "embed_"), ".go")
		embedding = append(embedding, strings.ReplaceAll(name, "_", "-"))
	}
	sameSet(t, "the platforms that internal/bundled has an embed_<os>_<arch>.go for", embedding, embedded)

	// embed_unsupported.go is what a build with the bundled tag gets on a platform that has no such file.
	var expr constraint.Expr
	for _, line := range strings.Split(readFile(t, "internal/bundled/embed_unsupported.go"), "\n") {
		if constraint.IsGoBuild(line) {
			if expr, err = constraint.Parse(line); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if expr == nil {
		t.Fatal("internal/bundled/embed_unsupported.go has no //go:build line")
	}
	for _, p := range l {
		applies := expr.Eval(func(tag string) bool { return tag == "bundled" || tag == p.OS || tag == p.Arch })
		if want := p.Kind == platforms.Slim; applies != want {
			t.Errorf("the build constraint of embed_unsupported.go is %v for %s, which is %s, and should be %v", applies, p, p.Kind, want)
		}
	}
}

func TestTheWindowsInstallersAreBuiltForTheWindowsPlatforms(t *testing.T) {
	l := platformList(t)
	job, ok := workflows(t)["build.yml"].Jobs["windows-msi"]
	if !ok {
		t.Fatal("build.yml has no job windows-msi")
	}
	sameSet(t, "the architectures of the matrix of the job windows-msi of build.yml", matrixValues(job, "goarch"), l.Arches("windows"))
}

func TestTheImagesAreBuiltForTheLinuxPlatforms(t *testing.T) {
	l := platformList(t)
	linux := l.Select("linux").Strings()
	var widest []string
	for id, j := range workflows(t)["docker.yml"].Jobs {
		for _, s := range j.Steps {
			spec, _ := s.With["platforms"].(string)
			if spec == "" {
				continue
			}
			var named []string
			for _, p := range strings.Split(spec, ",") {
				named = append(named, strings.TrimSpace(p))
			}
			if _, extra := compare(named, linux); len(extra) > 0 {
				t.Errorf("job %s of docker.yml builds an image for %v, which scripts/platforms does not list for Linux", id, extra)
			}
			if len(named) > len(widest) {
				widest = named
			}
		}
	}
	sameSet(t, "the platforms of the multi-architecture images of docker.yml", widest, linux)
}

func TestTheUniversalMacOSBinaryIsMadeOfTheDarwinPlatforms(t *testing.T) {
	want := platformList(t).Arches("darwin")
	arch := regexp.MustCompile(`surfmonkey-darwin-(\w+)/surfmonkey`)
	lines := 0
	for _, file := range []string{".github/workflows/build.yml", "Makefile"} {
		for _, line := range strings.Split(readFile(t, file), "\n") {
			if !strings.Contains(line, "lipo -create") {
				continue
			}
			lines++
			var got []string
			for _, m := range arch.FindAllStringSubmatch(line, -1) {
				if m[1] != "universal" {
					got = append(got, m[1])
				}
			}
			sameSet(t, "the binaries that "+file+" joins into the universal one", got, want)
		}
	}
	if lines != 2 {
		t.Errorf("the universal binary is made on %d lines of build.yml and the Makefile, and the test knows 2", lines)
	}
}

// The archives of the platforms that carry no browser hold the files that the system's service manager needs, and those are
// kept per operating system.
func TestTheBSDArchivesAreBuiltAndPackedForTheSlimPlatforms(t *testing.T) {
	slim := platformList(t).Select(string(platforms.Slim))
	job, ok := workflows(t)["build.yml"].Jobs["bsd-binaries"]
	if !ok {
		t.Fatal("build.yml has no job bsd-binaries")
	}
	var build, archive string
	for _, s := range job.Steps {
		switch {
		case strings.Contains(s.Run, "scripts/build.sh"):
			build = commands(s.Run)
		case s.Name == "Archive":
			archive = commands(s.Run)
		}
	}
	if !regexp.MustCompile(`scripts/build\.sh\s+("[^"]*"|\S+)\s+slim\b`).MatchString(build) {
		t.Errorf("the job bsd-binaries does not build the platforms that the list calls slim, by that name: %q", build)
	}
	matches := regexp.MustCompile(`surfmonkey-(\w+)-\*`).FindAllStringSubmatch(archive, -1)
	packed := make([]string, 0, len(matches))
	for _, m := range matches {
		packed = append(packed, m[1])
	}
	sameSet(t, "the operating systems that the job bsd-binaries archives", packed, slim.OSes())
	for _, system := range slim.OSes() {
		for _, file := range []string{"rc.d", "config.yaml"} {
			rel := filepath.Join("packaging", "bsd", system, file)
			if _, err := os.Stat(filepath.Join(repo(t), rel)); err != nil {
				t.Errorf("%s is a platform with no browser, and its archive needs %s: %v", system, filepath.ToSlash(rel), err)
			}
		}
	}
}
