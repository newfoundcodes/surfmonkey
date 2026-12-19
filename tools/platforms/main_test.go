package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const listText = "# platforms\nlinux/amd64 embedded\nlinux/arm64 embedded\nfreebsd/amd64 slim\n"

const stale = `jobs:
  build:
    strategy:
      matrix:
        include:
          # platforms:start embedded
          - { goos: linux, goarch: amd64 }
          # platforms:end
`

func repo(t *testing.T, workflow string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range map[string]string{"scripts/platforms": listText, ".github/workflows/ci.yml": workflow} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func do(args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestListPrintsWhatTheNamesStandFor(t *testing.T) {
	root := repo(t, stale)
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"every platform":      {nil, "linux/amd64 linux/arm64 freebsd/amd64"},
		"a kind":              {[]string{"slim"}, "freebsd/amd64"},
		"an operating system": {[]string{"linux"}, "linux/amd64 linux/arm64"},
		"names that overlap":  {[]string{"linux/arm64", "embedded", "linux"}, "linux/arm64 linux/amd64"},
	} {
		code, stdout, stderr := do(append([]string{"list", "-repo", root}, tc.args...)...)
		if code != 0 || strings.Join(strings.Fields(stdout), " ") != tc.want || stderr != "" {
			t.Errorf("%s: %d, %q, %q", name, code, stdout, stderr)
		}
	}
	if code, _, stderr := do("list", "-repo", root, "riscv"); code != 1 || !strings.Contains(stderr, "riscv is not a platform of scripts/platforms") {
		t.Errorf("a name that stands for nothing: %d, %q", code, stderr)
	}
}

func TestCheckFailsOnAMatrixThatSyncWouldWrite(t *testing.T) {
	root := repo(t, stale)
	code, _, stderr := do("check", "-repo", root)
	if code != 1 || !strings.Contains(stderr, ".github/workflows/ci.yml:8") || !strings.Contains(stderr, "make platforms") {
		t.Fatalf("check of a stale matrix: %d, %q", code, stderr)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".github/workflows/ci.yml")); string(b) != stale {
		t.Fatal("check wrote the file")
	}
	if code, stdout, stderr := do("sync", "-repo", root); code != 0 || !strings.Contains(stdout, "wrote .github/workflows/ci.yml") || stderr != "" {
		t.Fatalf("sync: %d, %q, %q", code, stdout, stderr)
	}
	code, stdout, stderr := do("check", "-repo", root)
	if code != 0 || !strings.Contains(stdout, "the 1 matrices of the workflows are written from scripts/platforms") || stderr != "" {
		t.Fatalf("check after sync: %d, %q, %q", code, stdout, stderr)
	}
}

func TestSyncAndCheckRefuseARepositoryWithNothingToWrite(t *testing.T) {
	root := repo(t, "on: push\n")
	for _, cmd := range []string{"sync", "check"} {
		if code, _, stderr := do(cmd, "-repo", root); code != 1 || !strings.Contains(stderr, "no workflow has a block") {
			t.Errorf("%s: %d, %q", cmd, code, stderr)
		}
	}
	if code, _, stderr := do("check", "-repo", t.TempDir()); code != 1 || !strings.Contains(stderr, "platforms:") {
		t.Errorf("a folder with no list: %d, %q", code, stderr)
	}
}

func TestTheCommandRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, args := range [][]string{nil, {"build"}, {"check", "extra"}, {"sync", "-nope"}} {
		if code, _, _ := do(args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	if code, stdout, _ := do("help"); code != 0 || !strings.Contains(stdout, "usage: go run ./tools/platforms") {
		t.Errorf("help: %d, %q", code, stdout)
	}
}
