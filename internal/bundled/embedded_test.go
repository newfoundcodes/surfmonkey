//go:build bundled

package bundled

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestEmbeddedArchive exercises the real archive compiled into the test
// binary: it must verify, unpack and start.
func TestEmbeddedArchive(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real archive extraction in short mode")
	}
	m, err := Verify()
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if m.OS != runtime.GOOS || m.Arch != runtime.GOARCH {
		t.Fatalf("archive is for %s/%s, test runs on %s/%s", m.OS, m.Arch, runtime.GOOS, runtime.GOARCH)
	}
	lock, err := ReadLock()
	if err != nil {
		t.Fatal(err)
	}
	if m.Platform != "custom" && m.Version != lock.Version {
		t.Fatalf("embedded version %s differs from lock %s", m.Version, lock.Version)
	}
	// The archive is reproducible: it has to be the one the lock file pins.
	if lp, ok := lock.Entry(m.Name, Key(m.OS, m.Arch)); ok && m.Platform != "custom" && lp.ArchiveSHA256 != "" && !strings.EqualFold(lp.ArchiveSHA256, m.ArchiveSHA) {
		t.Fatalf("the embedded archive has sha256 %s but browsers.lock.json pins %s; rebuild it with `go run ./tools/bundle fetch --force` (a zstd level other than the default gives other bytes)", m.ArchiveSHA, lp.ArchiveSHA256)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	inst, err := Install(ctx, dir, nil)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !inst.Extracted {
		t.Fatal("expected extraction into an empty directory")
	}
	st, err := os.Stat(inst.Executable)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() < 1<<20 {
		t.Fatalf("executable suspiciously small: %d bytes", st.Size())
	}
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		return
	}
	args := []string{"--headless", "--no-sandbox", "--disable-gpu", "--version"}
	out, err := exec.CommandContext(ctx, inst.Executable, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("run embedded browser: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), strings.Join(strings.Split(m.Version, ".")[:2], ".")) {
		t.Fatalf("unexpected version output %q for %s", strings.TrimSpace(string(out)), m.Version)
	}
	t.Logf("embedded browser: %s", strings.TrimSpace(string(out)))
}
