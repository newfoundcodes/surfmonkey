package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func checkOptions(w *world) checkOpts {
	return checkOpts{
		buildOpts: buildOpts{repo: w.repo, script: "scripts/build.sh", targets: []string{"linux/amd64", "windows/amd64"}},
		settle:    2 * time.Second,
	}
}

func TestCheckPassesWhenTheTwoBuildsAreTheSame(t *testing.T) {
	w := newWorld(t)
	a, out, errb := w.app()
	summary := filepath.Join(t.TempDir(), "summary.md")
	o := checkOptions(w)
	o.summary = summary
	if err := a.check(o); err != nil {
		t.Fatalf("%v\n%s", err, errb.String())
	}
	if !strings.Contains(out.String(), "all 2 binaries are the same in every build") {
		t.Errorf("the result:\n%s", out.String())
	}
	if md, _ := os.ReadFile(summary); !strings.Contains(string(md), "| `linux/amd64` |") || !strings.Contains(string(md), "identical") {
		t.Errorf("the summary:\n%s", md)
	}

	// Two clones of the commit that the checkout is at, in places that differ in name and depth.
	clones := w.ran("git clone")
	if len(clones) != 2 {
		t.Fatalf("%d clones", len(clones))
	}
	var dirs [2]string
	for i, c := range clones {
		dirs[i] = c.args[len(c.args)-1]
		if c.args[len(c.args)-2] != w.repo {
			t.Errorf("clone %d is of %q, not of the checkout %q", i, c.args[len(c.args)-2], w.repo)
		}
	}
	if dirs[0] == dirs[1] || len(strings.Split(dirs[0], string(filepath.Separator))) == len(strings.Split(dirs[1], string(filepath.Separator))) {
		t.Errorf("the clones are in %s and %s: they must differ in depth as well as in name", dirs[0], dirs[1])
	}
	for _, c := range w.ran("git checkout") {
		if !strings.HasSuffix(c.line(), "--detach "+w.commit) {
			t.Errorf("checkout: %s", c.line())
		}
	}

	// Each build ran in its own clone, with a build cache, a temporary folder, a time zone and a locale of its own.
	builds := w.ran("bash ")
	if len(builds) != 2 || builds[0].dir != dirs[0] || builds[1].dir != dirs[1] {
		t.Fatalf("the builds ran in %v", builds)
	}
	for _, name := range []string{"GOCACHE", "TMPDIR", "TZ", "LC_ALL"} {
		if builds[0].getenv(name) == "" || builds[0].getenv(name) == builds[1].getenv(name) {
			t.Errorf("%s is %q and %q: the builds must differ in it", name, builds[0].getenv(name), builds[1].getenv(name))
		}
	}
	for _, b := range builds {
		if b.getenv("PATH") != "/usr/bin" || b.getenv("HOME") != "/home/x" {
			t.Errorf("the rest of the environment was not kept: %v", b.env)
		}
		if b.getenv("SOURCE_DATE_EPOCH") != "" {
			t.Error("the date was given to the build: it has to come from the commit")
		}
	}
	// The pause is between the builds, once, and nothing is left behind.
	if len(w.slept) != 1 || w.slept[0] != 2*time.Second {
		t.Errorf("slept %v", w.slept)
	}
	if entries, _ := os.ReadDir(w.root); len(entries) != 0 {
		t.Errorf("the temporary folder still holds %d entries", len(entries))
	}
	if strings.Contains(errb.String(), "not committed") {
		t.Error("a checkout that is clean was said to have changes")
	}
	// The caches are gone while the clones are kept only with -keep.
	for _, b := range builds {
		if _, err := os.Stat(b.getenv("GOCACHE")); err == nil {
			t.Errorf("the build cache %s was not removed", b.getenv("GOCACHE"))
		}
	}
}

func TestCheckSaysWhenTheCheckoutHasChanges(t *testing.T) {
	w := newWorld(t)
	w.dirty = true
	a, _, errb := w.app()
	if err := a.check(checkOptions(w)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errb.String(), "changes that are not committed") {
		t.Errorf("stderr: %q", errb.String())
	}
}

func TestCheckFindsABinaryThatDependsOnWhereItWasBuilt(t *testing.T) {
	w := newWorld(t)
	// What is wrong with this build: the folder of the checkout is in the windows binary.
	w.binary = func(dir, target string) []byte {
		if strings.HasPrefix(target, "windows") {
			return []byte("binary of " + target + " built in " + dir + strings.Repeat("-", 40))
		}
		return []byte("binary of " + target)
	}
	w.info = func(file string) string {
		return "path\texample.test/surfmonkey\nbuild\t-ldflags=-X main.where=" + filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(file)))) + "\nbuild\t-trimpath=true"
	}
	a, out, errb := w.app()
	err := a.check(checkOptions(w))
	if !errors.Is(err, errDiffer) {
		t.Fatalf("the error is %v", err)
	}
	if !strings.Contains(out.String(), "1 of 2 binaries differ: windows/amd64") || !strings.Contains(out.String(), "DIFFERENT") {
		t.Errorf("the result:\n%s", out.String())
	}
	e := errb.String()
	for _, want := range []string{"windows/amd64 differs:", "the sizes differ", "first byte that differs is at offset", "only in a: build\t-ldflags=-X main.where=", "only in b: build\t-ldflags=-X main.where="} {
		if !strings.Contains(e, want) {
			t.Errorf("the explanation lacks %q:\n%s", want, e)
		}
	}
	if strings.Contains(e, "linux/amd64 differs") {
		t.Errorf("a binary that is the same was explained:\n%s", e)
	}
	// The builds are kept, and the message says where, so that the files can be looked at.
	if !strings.Contains(e, "the builds are kept in "+w.root) {
		t.Errorf("no word of where the builds are kept:\n%s", e)
	}
	kept, _ := filepath.Glob(filepath.Join(w.root, "repro-*", "a", "surfmonkey", "dist", "*", "*"))
	if len(kept) != 2 {
		t.Errorf("kept %v", kept)
	}
}

func TestCheckExplainsABinaryOfTheSameSize(t *testing.T) {
	w := newWorld(t)
	w.binary = func(dir, target string) []byte {
		if strings.Contains(dir, "another") {
			return []byte("binary of linux/amd64!")
		}
		return []byte("binary of linux/amd64.")
	}
	w.info = func(string) string { return "build\t-trimpath=true" }
	a, _, errb := w.app()
	o := checkOptions(w)
	o.targets = []string{"linux/amd64"}
	if err := a.check(o); !errors.Is(err, errDiffer) {
		t.Fatalf("the error is %v", err)
	}
	for _, want := range []string{"1 of 22 bytes differ; the first is at offset 21", "go version -m says the same of both", "around it in a: binary of linux/amd64.", "around it in b: binary of linux/amd64!"} {
		if !strings.Contains(errb.String(), want) {
			t.Errorf("the explanation lacks %q:\n%s", want, errb.String())
		}
	}
}

func TestCheckKeepsWhatItIsToldTo(t *testing.T) {
	w := newWorld(t)
	a, _, _ := w.app()
	o := checkOptions(w)
	o.keep = filepath.Join(t.TempDir(), "kept")
	if err := a.check(o); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(o.keep, "a", "surfmonkey", "dist", "surfmonkey-linux-amd64", "surfmonkey"),
		filepath.Join(o.keep, "b", "another", "place", "for-the-second-checkout", "dist", "surfmonkey-windows-amd64", "surfmonkey.exe"),
		filepath.Join(o.keep, "a", "report.json"),
		filepath.Join(o.keep, "b", "report.json"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("not kept: %v", err)
		}
	}
	rep, err := readReport(filepath.Join(o.keep, "a", "report.json"))
	if err != nil || len(rep.Binaries) != 2 {
		t.Errorf("the report of the first build: %+v, %v", rep, err)
	}
	for _, n := range []string{"a-gocache", "b-gocache", "a-tmp", "b-tmp"} {
		if _, err := os.Stat(filepath.Join(o.keep, n)); err == nil {
			t.Errorf("%s is not worth keeping, and was", n)
		}
	}
}

func TestCheckFailsAtEachStepWithTheReason(t *testing.T) {
	cases := map[string]struct {
		set  func(w *world)
		want string
	}{
		"no commit":  {func(w *world) { w.revParseErr = errBoom }, "the commit of"},
		"a clone":    {func(w *world) { w.cloneErr = errBoom }, "build a: boom"},
		"a checkout": {func(w *world) { w.checkoutErr = errBoom }, "build a: boom"},
		"a build":    {func(w *world) { w.buildErr = errBoom }, "build a: boom"},
	}
	for name, c := range cases {
		w := newWorld(t)
		c.set(w)
		a, _, _ := w.app()
		if err := a.check(checkOptions(w)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The second build failing is named as the second.
	w := newWorld(t)
	d := w.deps()
	calls := 0
	stream := d.stream
	d.stream = func(out io.Writer, dir string, env []string, name string, args ...string) error {
		calls++
		if calls == 2 {
			return errBoom
		}
		return stream(out, dir, env, name, args...)
	}
	a, _, _ := w.app()
	a.d = d
	if err := a.check(checkOptions(w)); err == nil || !strings.Contains(err.Error(), "build b: boom") {
		t.Errorf("the second build: %v", err)
	}

	// Builds of different commits cannot be compared: nothing makes this happen, and the tool says so and does not call it a pass.
	w = newWorld(t)
	d = w.deps()
	revs := 0
	output := d.output
	d.output = func(dir string, env []string, name string, args ...string) (string, error) {
		if name == "git" && args[0] == "rev-parse" && strings.Contains(dir, "another") {
			revs++
			return strings.Repeat("f", 40), nil
		}
		return output(dir, env, name, args...)
	}
	a, _, _ = w.app()
	a.d = d
	if err := a.check(checkOptions(w)); err == nil || !strings.Contains(err.Error(), "not of the same build") {
		t.Errorf("clones at different commits: %v", err)
	}
	if revs == 0 {
		t.Error("the commit of the second clone was never asked")
	}
}

func TestCheckCannotMakeItsFolders(t *testing.T) {
	w := newWorld(t)
	a, _, _ := w.app()
	o := checkOptions(w)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	o.keep = filepath.Join(file, "inside") // under a file
	if err := a.check(o); err == nil {
		t.Error("a folder under a file was accepted")
	}
	d := w.deps()
	d.mkdirTemp = func() (string, error) { return "", errBoom }
	a.d = d
	o.keep = ""
	if err := a.check(o); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("no temporary folder: %v", err)
	}
}

func TestFirstDifference(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	big := make([]byte, 3*65536+100)
	for i := range big {
		big[i] = byte(i % 251)
	}
	other := append([]byte(nil), big...)
	other[70000]++
	other[190000]++
	cases := []struct {
		name         string
		a, b         []byte
		first, count int64
	}{
		{"the same", big, big, 0, 0},
		{"two bytes apart over several blocks", big, other, 70000, 2},
		{"one is the start of the other", big[:1000], big, 1000, 0},
		{"empty and not", nil, []byte("x"), 0, 0},
	}
	for _, c := range cases {
		first, count, sa, sb, err := firstDifference(write("a", c.a), write("b", c.b))
		if err != nil || first != c.first || count != c.count || sa != int64(len(c.a)) || sb != int64(len(c.b)) {
			t.Errorf("%s: %d, %d, %d, %d, %v", c.name, first, count, sa, sb, err)
		}
	}
	if _, _, _, _, err := firstDifference(filepath.Join(dir, "none"), write("b", nil)); err == nil {
		t.Error("a file that is not there")
	}
	if _, _, _, _, err := firstDifference(write("a", nil), filepath.Join(dir, "none")); err == nil {
		t.Error("a second file that is not there")
	}
}
