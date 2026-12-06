package bundled

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

type fakeEntry struct {
	name string
	mode int64
	body string
	link string
	typ  byte
}

// tarStream builds the tar stream of the entries and counts the regular files
// and their bytes.
func tarStream(t *testing.T, entries []fakeEntry) (stream []byte, unpacked int64, files int) {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: e.mode, ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
		switch e.typ {
		case tar.TypeSymlink:
			hdr.Typeflag = tar.TypeSymlink
			hdr.Linkname = e.link
		case tar.TypeDir:
			hdr.Typeflag = tar.TypeDir
		default:
			hdr.Typeflag = tar.TypeReg
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
			unpacked += int64(len(e.body))
			files++
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), unpacked, files
}

// embed installs an archive and the manifest that describes it as the
// package's embedded data for the duration of the test.
func embed(t *testing.T, data []byte, unpacked int64, files int) Manifest {
	t.Helper()
	sum := sha256.Sum256(data)
	exe := "chrome-headless-shell"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	m := Manifest{
		Name: "chrome-headless-shell", Version: "1.2.3.4", Platform: "test", OS: runtime.GOOS, Arch: runtime.GOARCH,
		Executable: exe, Archive: "bundle.tar.zst", ArchiveSHA: hex.EncodeToString(sum[:]), ArchiveSize: int64(len(data)),
		UnpackedSize: unpacked, Files: files, CreatedAt: time.Now().UTC(),
	}
	mj, _ := json.Marshal(m)
	setEmbedded(t, data, mj)
	return m
}

// buildArchive produces a small tar.zst, one zstd frame as the first
// releases wrote it, and the manifest describing it, then installs both as
// the package's embedded data for the duration of the test.
func buildArchive(t *testing.T, entries []fakeEntry) Manifest {
	t.Helper()
	stream, unpacked, files := tarStream(t, entries)
	var buf bytes.Buffer
	enc, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Write(stream); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return embed(t, buf.Bytes(), unpacked, files)
}

// buildFramedArchive does the same with independent frames of frameBytes and
// a frame table.
func buildFramedArchive(t *testing.T, entries []fakeEntry, frameBytes int) Manifest {
	t.Helper()
	stream, unpacked, files := tarStream(t, entries)
	return embed(t, framed(t, stream, frameBytes, 2), unpacked, files)
}

// framed compresses a stream the way tools/bundle does.
func framed(t testing.TB, stream []byte, frameBytes, concurrency int) []byte {
	t.Helper()
	var buf bytes.Buffer
	fw, err := NewFrameWriter(&buf, FrameOptions{Level: zstd.SpeedDefault, FrameBytes: frameBytes, Concurrency: concurrency})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(stream); err != nil {
		t.Fatal(err)
	}
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func setEmbedded(t *testing.T, a, mj []byte) {
	t.Helper()
	oldA, oldM := archive, manifestJSON
	archive, manifestJSON = a, mj
	t.Cleanup(func() { archive, manifestJSON = oldA, oldM })
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return "chrome-headless-shell.exe"
	}
	return "chrome-headless-shell"
}

func defaultEntries() []fakeEntry {
	entries := []fakeEntry{
		{name: exeName(), mode: 0o755, body: "#!/bin/sh\necho fake browser\n"},
		{name: "resources.pak", mode: 0o644, body: strings.Repeat("pak", 1000)},
		{name: "locales/", mode: 0o755, typ: tar.TypeDir},
		{name: "locales/en-US.pak", mode: 0o644, body: "en"},
	}
	if runtime.GOOS != "windows" {
		entries = append(entries, fakeEntry{name: "lib/libchrome.so", mode: 0o755, body: "ELF"}, fakeEntry{name: "lib/libchrome.so.1", mode: 0o777, link: "libchrome.so", typ: tar.TypeSymlink})
	}
	return entries
}

func TestNotBundled(t *testing.T) {
	setEmbedded(t, nil, nil)
	if Available() {
		t.Fatal("expected no embedded browser")
	}
	if _, err := Get(); !errors.Is(err, ErrNotBundled) {
		t.Fatalf("Get: %v", err)
	}
	if _, err := Install(context.Background(), t.TempDir(), nil); !errors.Is(err, ErrNotBundled) {
		t.Fatalf("Install: %v", err)
	}
	if _, _, err := Locate(t.TempDir()); !errors.Is(err, ErrNotBundled) {
		t.Fatalf("Locate: %v", err)
	}
}

func TestInstallAndReuse(t *testing.T) {
	m := buildArchive(t, defaultEntries())
	if !Available() {
		t.Fatal("expected embedded browser")
	}
	if _, err := Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	dir := t.TempDir()
	if _, ok, err := Locate(dir); err != nil || ok {
		t.Fatalf("Locate before install: ok=%v err=%v", ok, err)
	}
	inst, err := Install(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !inst.Extracted {
		t.Fatal("first install should extract")
	}
	if inst.Dir != filepath.Join(dir, m.DirName()) {
		t.Fatalf("unexpected dir %s", inst.Dir)
	}
	if !isExecutable(inst.Executable) {
		t.Fatalf("%s is not executable", inst.Executable)
	}
	if b, err := os.ReadFile(filepath.Join(inst.Dir, "locales", "en-US.pak")); err != nil || string(b) != "en" {
		t.Fatalf("nested file: %q %v", b, err)
	}
	if runtime.GOOS != "windows" {
		target, err := os.Readlink(filepath.Join(inst.Dir, "lib", "libchrome.so.1"))
		if err != nil || target != "libchrome.so" {
			t.Fatalf("symlink: %q %v", target, err)
		}
		st, _ := os.Stat(filepath.Join(inst.Dir, "resources.pak"))
		if st.Mode().Perm()&0o111 != 0 {
			t.Fatalf("data file should not be executable: %v", st.Mode())
		}
	}
	if _, err := os.Stat(filepath.Join(inst.Dir, MarkerFile)); err != nil {
		t.Fatalf("marker missing: %v", err)
	}
	// Second call reuses the installation.
	again, err := Install(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("Install again: %v", err)
	}
	if again.Extracted {
		t.Fatal("second install should reuse the existing directory")
	}
	if _, ok, err := Locate(dir); err != nil || !ok {
		t.Fatalf("Locate after install: ok=%v err=%v", ok, err)
	}
	// No temporary directories are left behind.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("leftover temporary directory %s", e.Name())
		}
	}
	list, err := Installed(dir)
	if err != nil || len(list) != 1 || list[0].Version != "1.2.3.4" {
		t.Fatalf("Installed: %+v %v", list, err)
	}
}

func TestInstallRepairsBrokenInstallation(t *testing.T) {
	m := buildArchive(t, defaultEntries())
	dir := t.TempDir()
	inst, err := Install(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash before the marker was written: directory without marker.
	if err := os.Remove(filepath.Join(inst.Dir, MarkerFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(inst.Executable); err != nil {
		t.Fatal(err)
	}
	again, err := Install(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if !again.Extracted || !isExecutable(again.Executable) {
		t.Fatalf("expected a fresh extraction, got %+v", again)
	}
	// A marker from a different archive is ignored as well.
	mk := Marker{Manifest: m, InstalledAt: time.Now()}
	mk.ArchiveSHA = strings.Repeat("0", 64)
	if err := writeMarker(again.Dir, mk); err != nil {
		t.Fatal(err)
	}
	third, err := Install(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !third.Extracted {
		t.Fatal("stale marker should trigger re-extraction")
	}
}

func TestReinstallAndClean(t *testing.T) {
	buildArchive(t, defaultEntries())
	dir := t.TempDir()
	first, err := Install(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Reinstall(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("Reinstall: %v", err)
	}
	if !second.Extracted || second.Dir != first.Dir {
		t.Fatalf("unexpected reinstall result %+v", second)
	}
	// Create an old version directory and a stale temp dir, plus an
	// unrelated directory that must survive.
	old := filepath.Join(dir, "chrome-headless-shell-0.0.0.1-"+runtime.GOOS+"-"+runtime.GOARCH)
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeMarker(old, Marker{Manifest: Manifest{Version: "0.0.0.1"}}); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, ".tmp-leftover")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "unrelated")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	removed, err := Clean(dir)
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if len(removed) != 2 {
		t.Fatalf("expected 2 removals, got %v", removed)
	}
	for _, p := range []string{old, stale} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s should be removed", p)
		}
	}
	for _, p := range []string{other, first.Dir} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s should survive: %v", p, err)
		}
	}
	if removed, err := Clean(filepath.Join(dir, "does-not-exist")); err != nil || removed != nil {
		t.Fatalf("Clean missing dir: %v %v", removed, err)
	}
}

func TestConcurrentInstall(t *testing.T) {
	buildArchive(t, defaultEntries())
	dir := t.TempDir()
	var wg sync.WaitGroup
	results := make([]*Installation, 8)
	errs := make([]error, 8)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = Install(context.Background(), dir, nil)
		}(i)
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("install %d: %v", i, errs[i])
		}
		if results[i].Dir != results[0].Dir {
			t.Fatalf("install %d used %s, expected %s", i, results[i].Dir, results[0].Dir)
		}
	}
	if !isExecutable(results[0].Executable) {
		t.Fatal("executable missing after concurrent installs")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("leftover temporary directory %s", e.Name())
		}
	}
}

func TestCorruptArchiveRejected(t *testing.T) {
	m := buildArchive(t, defaultEntries())
	corrupt := append([]byte(nil), archive...)
	corrupt[len(corrupt)/2] ^= 0xff
	mj, _ := json.Marshal(m)
	setEmbedded(t, corrupt, mj)
	if _, err := Verify(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Verify: %v", err)
	}
	dir := t.TempDir()
	if _, err := Install(context.Background(), dir, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Install: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("nothing should be left in %s: %v", dir, entries)
	}
}

func TestUnsafeEntriesRejected(t *testing.T) {
	cases := map[string][]fakeEntry{
		"parent":          {{name: "../evil", mode: 0o644, body: "x"}, {name: exeName(), mode: 0o755, body: "x"}},
		"absolute":        {{name: "/etc/passwd", mode: 0o644, body: "x"}, {name: exeName(), mode: 0o755, body: "x"}},
		"symlink-escape":  {{name: "link", mode: 0o777, link: "../../outside", typ: tar.TypeSymlink}, {name: exeName(), mode: 0o755, body: "x"}},
		"symlink-abs":     {{name: "link", mode: 0o777, link: "/etc", typ: tar.TypeSymlink}, {name: exeName(), mode: 0o755, body: "x"}},
		"missing-exe":     {{name: "other", mode: 0o755, body: "x"}},
		"oversized-entry": nil,
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			if name == "oversized-entry" {
				m := buildArchive(t, []fakeEntry{{name: exeName(), mode: 0o755, body: strings.Repeat("x", 200<<10)}})
				m.UnpackedSize = 0
				mj, _ := json.Marshal(m)
				setEmbedded(t, archive, mj)
				// Budget is 2*unpacked + 64 MiB, so this one is accepted; the
				// check only guards against grossly corrupt archives.
				if _, err := Install(context.Background(), t.TempDir(), nil); err != nil {
					t.Fatalf("install within budget: %v", err)
				}
				return
			}
			buildArchive(t, entries)
			dir := t.TempDir()
			if _, err := Install(context.Background(), dir, nil); err == nil {
				t.Fatal("expected an error")
			}
			left, _ := os.ReadDir(dir)
			if len(left) != 0 {
				t.Fatalf("temporary files left behind: %v", left)
			}
		})
	}
}

func TestSafeRelPath(t *testing.T) {
	good := map[string]string{"a/b": "a/b", "./a": "a", "a//b": "a/b", "a/./b": "a/b", "a/../b": "b"}
	for in, want := range good {
		got, err := safeRelPath(in)
		if err != nil || got != want {
			t.Errorf("safeRelPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"..", "../x", "/abs", "C:/x", "a/../../b"} {
		if _, err := safeRelPath(in); err == nil {
			t.Errorf("safeRelPath(%q) should fail", in)
		}
	}
	if err := safeLinkTarget("lib/a", "b"); err != nil {
		t.Error(err)
	}
	if err := safeLinkTarget("lib/a", "../b"); err != nil {
		t.Error(err)
	}
	if err := safeLinkTarget("lib/a", "../../b"); err == nil {
		t.Error("expected escape error")
	}
}

func TestDefaultDirAndLock(t *testing.T) {
	if DefaultDir() == "" {
		t.Fatal("empty default dir")
	}
	if Dir("") != DefaultDir() {
		t.Fatal("Dir(\"\") should return the default")
	}
	t.Setenv("SURFMONKEY_TEST_HOME", "/srv/x")
	if got := Dir("$SURFMONKEY_TEST_HOME/browser"); got != "/srv/x/browser" {
		t.Fatalf("Dir expand: %s", got)
	}
	lock, err := ReadLock()
	if err != nil {
		t.Fatalf("ReadLock: %v", err)
	}
	if lock.Version == "" || lock.Name != "chrome-headless-shell" {
		t.Fatalf("unexpected lock %+v", lock)
	}
	want := []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"}
	if got := lock.Keys(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("lock keys %v", got)
	}
	for _, k := range want {
		p := lock.Platforms[k]
		if p.URL == "" || len(p.SHA256) != 64 || p.Size <= 0 {
			t.Fatalf("incomplete lock entry %s: %+v", k, p)
		}
	}
	if !lock.Platforms["windows-arm64"].Emulated {
		t.Fatal("windows-arm64 should be marked emulated")
	}
	if Key("linux", "amd64") != "linux-amd64" {
		t.Fatal("Key")
	}
	m := Manifest{Name: "chrome-headless-shell", Version: "1.0", OS: "linux", Arch: "arm64"}
	if m.DirName() != "chrome-headless-shell-1.0-linux-arm64" {
		t.Fatalf("DirName %s", m.DirName())
	}
}

func TestContextCancellation(t *testing.T) {
	buildArchive(t, defaultEntries())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	if _, err := Install(ctx, dir, nil); err == nil {
		t.Fatal("expected cancellation error")
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}

func TestCheckAndRecordVerification(t *testing.T) {
	buildArchive(t, defaultEntries())
	dir := t.TempDir()
	// Before unpacking: size matches, nothing verified yet.
	res, err := Check(dir)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !res.SizeOK || res.Verified {
		t.Fatalf("unexpected integrity before install: %+v", res)
	}
	if _, err := Install(context.Background(), dir, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	res, err = Check(dir)
	if err != nil {
		t.Fatalf("Check after install: %v", err)
	}
	if !res.Verified || res.VerifiedAt.IsZero() {
		t.Fatalf("install should record a verification: %+v", res)
	}
	first := res.VerifiedAt
	time.Sleep(10 * time.Millisecond)
	if err := RecordVerification(dir); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}
	res, _ = Check(dir)
	if !res.VerifiedAt.After(first) {
		t.Fatalf("verification time should advance: %v -> %v", first, res.VerifiedAt)
	}
	// A size mismatch is reported without hashing.
	m, _ := Get()
	m.ArchiveSize++
	mj, _ := json.Marshal(m)
	setEmbedded(t, archive, mj)
	if _, err := Check(dir); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("expected ErrCorrupt for a size mismatch, got %v", err)
	}
}

func TestCleanStale(t *testing.T) {
	buildArchive(t, defaultEntries())
	dir := t.TempDir()
	if _, err := Install(context.Background(), dir, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	old := filepath.Join(dir, ".tmp-old-123")
	fresh := filepath.Join(dir, ".tmp-fresh-456")
	other := filepath.Join(dir, "chrome-headless-shell-1.0.0-linux-amd64")
	for _, d := range []string{old, fresh, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stale := time.Now().Add(-2 * StaleTempAge)
	if err := os.Chtimes(old, stale, stale); err != nil {
		t.Fatal(err)
	}
	removed, err := CleanStale(dir)
	if err != nil {
		t.Fatalf("CleanStale: %v", err)
	}
	if len(removed) != 1 || removed[0] != old {
		t.Fatalf("expected only the stale directory to be removed, got %v", removed)
	}
	for _, d := range []string{fresh, other} {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("%s should survive: %v", d, err)
		}
	}
	if _, err := CleanStale(filepath.Join(dir, "missing")); err != nil {
		t.Fatalf("missing dir should not fail: %v", err)
	}
}

func TestSupportedMatchesTheLock(t *testing.T) {
	lock, err := ReadLock()
	if err != nil {
		t.Fatal(err)
	}
	// Every platform the lock pins is one a release build can embed ...
	for _, key := range lock.Keys() {
		goos, goarch, _ := strings.Cut(key, "-")
		if !Supported(goos, goarch) {
			t.Errorf("%s is pinned in the lock file but Supported says no", key)
		}
	}
	// ... and the platforms Supported accepts are exactly those.
	n := 0
	for _, goos := range []string{"linux", "darwin", "windows", "freebsd", "openbsd", "netbsd", "dragonfly", "solaris", "plan9"} {
		for _, goarch := range []string{"amd64", "arm64", "386", "arm", "riscv64", "ppc64le"} {
			_, pinned := lock.Platforms[Key(goos, goarch)]
			if Supported(goos, goarch) != pinned {
				t.Errorf("%s/%s: Supported is %v, the lock file pins it: %v", goos, goarch, Supported(goos, goarch), pinned)
			}
			if pinned {
				n++
			}
		}
	}
	if n != len(lock.Platforms) {
		t.Errorf("checked %d of the %d pinned platforms", n, len(lock.Platforms))
	}
	for _, goos := range []string{"freebsd", "openbsd"} {
		if Supported(goos, "amd64") || Supported(goos, "arm64") {
			t.Errorf("Chrome for Testing publishes no %s build", goos)
		}
	}
}
