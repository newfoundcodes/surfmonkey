package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/tools/internal/platforms"
)

// sourceTree is the repository that the tests are of, found before a test changes the folder that it is in.
var sourceTree = func() string {
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		panic(err)
	}
	return dir
}()

// call is a command that the tool ran.
type call struct {
	dir  string
	env  []string
	name string
	args []string
}

func (c call) line() string { return c.name + " " + strings.Join(c.args, " ") }

func (c call) getenv(name string) string {
	for _, e := range c.env {
		if v, ok := strings.CutPrefix(e, name+"="); ok {
			return v
		}
	}
	return ""
}

// world is the machine that the tool runs on, made up: git, go and bash answer from here, and a build writes what the test says.
type world struct {
	t         *testing.T
	repo      string
	commit    string
	goVersion string
	dirty     bool
	calls     []call
	slept     []time.Duration
	root      string // the temporary folder of the run

	cloneErr, checkoutErr, buildErr, goEnvErr, revParseErr error
	// binary is what the build in dir writes for a platform.
	binary func(dir, target string) []byte
	// info is what go version -m says of a file.
	info func(file string) string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	// The checkout has the list of platforms that the names of platforms are read from: the one of the repository.
	list, err := os.ReadFile(filepath.Join(sourceTree, filepath.FromSlash(platforms.File)))
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(platforms.File)), list, 0o644); err != nil {
		t.Fatal(err)
	}
	return &world{
		t: t, repo: repo, root: t.TempDir(),
		commit:    "0123456789abcdef0123456789abcdef01234567",
		goVersion: "go1.26.0",
		binary:    func(dir, target string) []byte { return []byte("binary of " + target) },
		info:      func(file string) string { return "path\texample.test/surfmonkey\nbuild\t-trimpath=true" },
	}
}

func (w *world) deps() deps {
	return deps{
		output: func(dir string, env []string, name string, args ...string) (string, error) {
			w.calls = append(w.calls, call{dir, env, name, args})
			switch {
			case name == "git" && args[0] == "rev-parse":
				return w.commit, w.revParseErr
			case name == "git" && args[0] == "status":
				if w.dirty {
					return " M scripts/build.sh", nil
				}
				return "", nil
			case name == "git" && args[0] == "clone":
				if w.cloneErr != nil {
					return "", w.cloneErr
				}
				return "", os.MkdirAll(args[len(args)-1], 0o755)
			case name == "git" && args[0] == "checkout":
				return "", w.checkoutErr
			case name == "go" && args[0] == "env":
				return w.goVersion, w.goEnvErr
			case name == "go" && args[0] == "version":
				return w.info(args[len(args)-1]), nil
			}
			w.t.Fatalf("an unexpected command: %s %v", name, args)
			return "", nil
		},
		stream: func(out io.Writer, dir string, env []string, name string, args ...string) error {
			w.calls = append(w.calls, call{dir, env, name, args})
			if name != "bash" {
				w.t.Fatalf("an unexpected command: %s %v", name, args)
			}
			// A build writes into the checkout that it is given, and so a test that forgot to give it one writes into the source tree.
			if src, err := os.Getwd(); err == nil && within(dir, src) {
				w.t.Fatalf("the build ran in %s, which is the source tree of the tests", dir)
			}
			if w.buildErr != nil {
				return w.buildErr
			}
			_, _ = fmt.Fprintln(out, "building")
			for _, target := range args[2:] {
				file := filepath.Join(dir, filepath.FromSlash(binaryPath(target)))
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(file, w.binary(dir, target), 0o755); err != nil {
					return err
				}
			}
			return nil
		},
		sleep: func(d time.Duration) { w.slept = append(w.slept, d) },
		environ: func() []string {
			return []string{"PATH=/usr/bin", "TZ=America/New_York", "HOME=/home/x", "GOCACHE=/home/x/.cache/go-build", "LC_ALL=en_US.UTF-8"}
		},
		mkdirTemp: func() (string, error) {
			return os.MkdirTemp(w.root, "repro-")
		},
	}
}

func (w *world) app() (*app, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	return &app{d: w.deps(), stdout: &out, stderr: &errb}, &out, &errb
}

// ran returns the commands whose line starts with the prefix.
func (w *world) ran(prefix string) []call {
	var cs []call
	for _, c := range w.calls {
		if strings.HasPrefix(c.line(), prefix) {
			cs = append(cs, c)
		}
	}
	return cs
}

var errBoom = errors.New("boom")

// within reports whether path (which may be relative to the folder that the tests run in) is dir or in it.
func within(path, dir string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dir, abs)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
