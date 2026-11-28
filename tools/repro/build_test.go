package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestWithEnvReplacesWhatItSets(t *testing.T) {
	got := withEnv([]string{"A=1", "TZ=x", "Path=p", "B=2"}, "TZ=UTC", "PATH=q", "C=3")
	if strings.Join(got, " ") != "A=1 B=2 TZ=UTC PATH=q C=3" {
		t.Errorf("got %v", got)
	}
	if got := withEnv(nil); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestBinaryPath(t *testing.T) {
	for target, want := range map[string]string{
		"linux/amd64":   "dist/surfmonkey-linux-amd64/surfmonkey",
		"darwin/arm64":  "dist/surfmonkey-darwin-arm64/surfmonkey",
		"windows/amd64": "dist/surfmonkey-windows-amd64/surfmonkey.exe",
	} {
		if got := binaryPath(target); got != want {
			t.Errorf("%s: %s, want %s", target, got, want)
		}
	}
}

func TestBuildRunsTheScriptAndHashesWhatItMade(t *testing.T) {
	w := newWorld(t)
	a, _, errb := w.app()
	rep, err := a.build(buildOpts{repo: w.repo, script: "scripts/build.sh", targets: []string{"linux/amd64", "windows/arm64"}, env: []string{"PATH=/usr/bin", "SLIM=0", "BUILT_BY=me"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Version != "0.0.0-repro+0123456789ab" || rep.Commit != w.commit || rep.Go != "go1.26.0" || rep.Bundled || len(rep.Binaries) != 2 {
		t.Fatalf("got %+v", rep)
	}
	sum := sha256.Sum256([]byte("binary of linux/amd64"))
	if b := rep.Binaries[0]; b.Target != "linux/amd64" || b.File != "dist/surfmonkey-linux-amd64/surfmonkey" || b.SHA256 != hex.EncodeToString(sum[:]) || b.Size != int64(len("binary of linux/amd64")) {
		t.Errorf("the first binary: %+v", b)
	}
	if b := rep.Binaries[1]; b.File != "dist/surfmonkey-windows-arm64/surfmonkey.exe" {
		t.Errorf("the second binary: %+v", b)
	}
	if err := rep.validate(); err != nil {
		t.Errorf("what was built is not a report: %v", err)
	}
	if !strings.Contains(errb.String(), "building") {
		t.Errorf("what the script printed was not shown: %q", errb.String())
	}

	scripts := w.ran("bash ")
	if len(scripts) != 1 {
		t.Fatalf("the script ran %d times", len(scripts))
	}
	s := scripts[0]
	if s.dir != w.repo || s.line() != "bash scripts/build.sh 0.0.0-repro+0123456789ab linux/amd64 windows/arm64" {
		t.Errorf("the script ran as %q in %s", s.line(), s.dir)
	}
	// The slim binary, whatever the caller's environment said, and always the same builder.
	if s.getenv("SLIM") != "1" || s.getenv("BUILT_BY") != "repro" || s.getenv("PATH") != "/usr/bin" {
		t.Errorf("the environment of the script: %v", s.env)
	}
}

func TestBuildOfTheBundledBinaryDoesNotAskForTheSlimOne(t *testing.T) {
	w := newWorld(t)
	a, _, _ := w.app()
	rep, err := a.build(buildOpts{repo: w.repo, script: "scripts/build.sh", targets: []string{"linux/amd64"}, bundled: true, version: "1.2.3", env: []string{"SLIM=1", "FLAVOR=chrome"}})
	if err != nil {
		t.Fatal(err)
	}
	s := w.ran("bash ")[0]
	if s.getenv("SLIM") != "" || s.getenv("FLAVOR") != "chrome" || !rep.Bundled || rep.Version != "1.2.3" || !strings.HasPrefix(s.line(), "bash scripts/build.sh 1.2.3 ") {
		t.Errorf("the build: %+v with %v and %q", rep, s.env, s.line())
	}
	for _, e := range s.env {
		if e == "SLIM=1" {
			t.Error("SLIM=1 was left in the environment of a build that embeds the browser")
		}
	}
}

func TestBuildFailsWithTheReasonAtEachStep(t *testing.T) {
	opts := func(w *world) buildOpts {
		return buildOpts{repo: w.repo, script: "scripts/build.sh", targets: []string{"linux/amd64"}}
	}
	cases := map[string]struct {
		set  func(w *world)
		want string
	}{
		"no commit":    {func(w *world) { w.revParseErr = errBoom }, "the commit"},
		"no Go":        {func(w *world) { w.goEnvErr = errBoom }, "the Go release"},
		"the script":   {func(w *world) { w.buildErr = errBoom }, "boom"},
		"a short hash": {func(w *world) { w.commit = "abc" }, "is not a hash"},
	}
	for name, c := range cases {
		w := newWorld(t)
		c.set(w)
		a, _, _ := w.app()
		if _, err := a.build(opts(w)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A script that exits well and makes nothing is a failure that names the platform.
	w := newWorld(t)
	a, _, _ := w.app()
	d := w.deps()
	d.stream = func(_ io.Writer, _ string, _ []string, _ string, _ ...string) error { return nil }
	a.d = d
	if _, err := a.build(opts(w)); err == nil || !strings.Contains(err.Error(), "linux/amd64: the build did not make it") {
		t.Errorf("a build that made nothing: %v", err)
	}
}

func TestHashFile(t *testing.T) {
	w := newWorld(t)
	p := filepath.Join(w.repo, "f")
	if _, _, err := hashFile(p); err == nil {
		t.Error("a file that is not there was hashed")
	}
	if _, _, err := hashFile(w.repo); err == nil {
		t.Error("a folder was hashed")
	}
}
