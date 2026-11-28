package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// buildOpts say what to build and how.
type buildOpts struct {
	repo    string   // the checkout, where the script is run
	script  string   // relative to the checkout
	targets []string // os/arch
	bundled bool
	version string   // stamped into the binaries; 0.0.0-repro+COMMIT when empty
	env     []string // the whole environment of the build
}

// withEnv returns env with the variables of kv (NAME=value) set, whatever they were.
func withEnv(env []string, kv ...string) []string {
	drop := map[string]bool{}
	for _, e := range kv {
		name, _, _ := strings.Cut(e, "=")
		drop[strings.ToUpper(name)] = true
	}
	out := make([]string, 0, len(env)+len(kv))
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if !drop[strings.ToUpper(name)] {
			out = append(out, e)
		}
	}
	return append(out, kv...)
}

// binaryPath is where scripts/build.sh puts the binary of a platform, relative to the checkout.
func binaryPath(target string) string {
	goos, goarch, _ := strings.Cut(target, "/")
	p := "dist/surfmonkey-" + goos + "-" + goarch + "/surfmonkey"
	if goos == "windows" {
		p += ".exe"
	}
	return p
}

// build builds the checkout with the script, once, and says what it made.
func (a *app) build(o buildOpts) (Report, error) {
	commit, err := a.d.output(o.repo, o.env, "git", "rev-parse", "HEAD")
	if err != nil {
		return Report{}, fmt.Errorf("the commit of %s: %w", o.repo, err)
	}
	goVersion, err := a.d.output(o.repo, o.env, "go", "env", "GOVERSION")
	if err != nil {
		return Report{}, fmt.Errorf("the Go release: %w", err)
	}
	version := o.version
	if version == "" {
		if len(commit) < 12 {
			return Report{}, fmt.Errorf("the commit %q is not a hash", commit)
		}
		version = "0.0.0-repro+" + commit[:12]
	}
	env := withEnv(o.env, "BUILT_BY=repro", "SLIM=1")
	if o.bundled {
		env = withEnv(o.env, "BUILT_BY=repro", "SLIM=")
	}
	args := append([]string{o.script, version}, o.targets...)
	if err := a.d.stream(a.stderr, o.repo, env, "bash", args...); err != nil {
		return Report{}, err
	}
	rep := Report{Version: version, Commit: commit, Go: goVersion, Bundled: o.bundled, Builder: runtime.GOOS + "/" + runtime.GOARCH}
	for _, t := range o.targets {
		file := binaryPath(t)
		sum, size, err := hashFile(filepath.Join(o.repo, filepath.FromSlash(file)))
		if err != nil {
			return Report{}, fmt.Errorf("%s: the build did not make it: %w", t, err)
		}
		rep.Binaries = append(rep.Binaries, Binary{Target: t, File: file, SHA256: sum, Size: size})
	}
	return rep, nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
