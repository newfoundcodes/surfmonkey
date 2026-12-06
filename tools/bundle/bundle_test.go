package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
)

// goldenArchiveSHA256 is the SHA-256 of the archive built from
// goldenInput. It changes when the tar layout, the frame layout, the zstd
// configuration or the zstd library's output changes, and any of those changes every pinned hash
// in browsers.lock.json: update the constant together with the lock file
// (go run ./tools/bundle reproduce --update --accept), on purpose.
const goldenArchiveSHA256 = "2ff672b84536ed8b789d35f662e459928a0b5f954fbf93fdd77d6fb74be72297"

type zipFile struct {
	name     string
	data     []byte
	mode     fs.FileMode
	method   uint16
	modified time.Time
}

// writeZip writes a Chrome for Testing style archive: every path below one
// top level directory, a symlink and an executable.
func writeZip(t *testing.T, path string, files []zipFile) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, zf := range files {
		hdr := &zip.FileHeader{Name: zf.name, Method: zf.method, Modified: zf.modified}
		hdr.SetMode(zf.mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(zf.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// payload returns n deterministic bytes made of random chunks that repeat at
// long distances, so the encoder has matches to find across many blocks.
func payload(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	chunks := make([][]byte, 4)
	for i := range chunks {
		chunks[i] = make([]byte, 192<<10)
		for j := range chunks[i] {
			chunks[i][j] = byte(r.UintN(256))
		}
	}
	out := make([]byte, 0, n)
	for len(out) < n {
		out = append(out, chunks[r.IntN(len(chunks))]...)
		fresh := make([]byte, 4<<10)
		for j := range fresh {
			fresh[j] = byte(r.UintN(256))
		}
		out = append(out, fresh...)
	}
	return out[:n]
}

func browserFiles(root string, size int, modified time.Time, method uint16) []zipFile {
	return []zipFile{
		{name: root + "/chrome-headless-shell", data: payload(1, size), mode: 0o755, method: method, modified: modified},
		{name: root + "/libEGL.so", data: payload(2, size/4), mode: 0o644, method: method, modified: modified},
		{name: root + "/locales/en-US.pak", data: payload(3, size/8), mode: 0o644, method: method, modified: modified},
		{name: root + "/libvulkan.so", data: []byte("libvulkan.so.1"), mode: fs.ModeSymlink | 0o777, method: zip.Store, modified: modified},
		{name: root + "/", mode: fs.ModeDir | 0o755, method: zip.Store, modified: modified},
	}
}

func testManifest() bundled.Manifest {
	return bundled.Manifest{Name: browserName, Version: "158.0.1.1", Platform: "linux64", OS: "linux", Arch: "amd64"}
}

func quiet(t *testing.T) {
	t.Helper()
	old := logw
	logw = io.Discard
	t.Cleanup(func() { logw = old })
}

func archiveOf(t *testing.T, zipPath string, level zstd.EncoderLevel) (bundled.Manifest, []byte) {
	t.Helper()
	dest := t.TempDir()
	m, err := repackZip(context.Background(), zipPath, dest, testManifest(), level)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dest, "bundle.tar.zst"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != m.ArchiveSHA {
		t.Fatalf("manifest says %s, the archive hashes to %s", m.ArchiveSHA, got)
	}
	return m, data
}

// The same files must give the same archive whatever the download looked
// like: another compression method, other modification times, another order.
func TestArchiveIsDeterministic(t *testing.T) {
	quiet(t)
	dir := t.TempDir()
	a := filepath.Join(dir, "a.zip")
	b := filepath.Join(dir, "b.zip")
	writeZip(t, a, browserFiles("chrome-headless-shell-linux64", 3<<20, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), zip.Deflate))
	reversed := browserFiles("chrome-headless-shell-linux64", 3<<20, time.Date(2031, 12, 31, 23, 59, 58, 0, time.UTC), zip.Store)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	writeZip(t, b, reversed)

	ma, da := archiveOf(t, a, zstd.SpeedBestCompression)
	mb, db := archiveOf(t, b, zstd.SpeedBestCompression)
	if !bytes.Equal(da, db) {
		t.Fatalf("archives differ: %s vs %s", ma.ArchiveSHA, mb.ArchiveSHA)
	}
	if ma.ArchiveSHA != mb.ArchiveSHA || ma.ArchiveSize != mb.ArchiveSize || ma.Files != mb.Files || ma.UnpackedSize != mb.UnpackedSize {
		t.Fatalf("manifests disagree: %+v vs %+v", ma, mb)
	}
}

// withFrameBytes packs with frames of n bytes for the rest of the test.
func withFrameBytes(t *testing.T, n int) {
	t.Helper()
	old := frameBytes
	frameBytes = n
	t.Cleanup(func() { frameBytes = old })
}

// The archive is made of independent frames and says so, and a decoder that
// has never heard of the frame table reads it as one stream of the same
// tar archive.
func TestArchiveIsMadeOfFrames(t *testing.T) {
	quiet(t)
	zipPath := filepath.Join(t.TempDir(), "in.zip")
	writeZip(t, zipPath, browserFiles("chrome-headless-shell-linux64", 6<<20, time.Unix(1_700_000_000, 0), zip.Deflate))

	_, one := archiveOf(t, zipPath, zstd.SpeedFastest) // the default: one frame holds this much
	if n, err := bundled.FrameCount(one); err != nil || n != 1 {
		t.Fatalf("frames at the default size: %d, %v, want 1", n, err)
	}
	withFrameBytes(t, 1<<20)
	_, many := archiveOf(t, zipPath, zstd.SpeedFastest)
	n, err := bundled.FrameCount(many)
	if err != nil || n < 6 {
		t.Fatalf("frames of 1 MiB: %d, %v, want 6 or more", n, err)
	}
	read := func(archive []byte) []byte {
		dec, err := zstd.NewReader(bytes.NewReader(archive))
		if err != nil {
			t.Fatal(err)
		}
		defer dec.Close()
		b, err := io.ReadAll(dec)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !bytes.Equal(read(one), read(many)) {
		t.Fatal("the framed archive holds another tar stream than the one of a single frame")
	}
}

func TestFrameSizeFlag(t *testing.T) {
	old := frameBytes
	t.Cleanup(func() { frameBytes = old })
	for _, mib := range []int{0, -1, 65} {
		if err := setFrameSize(mib); err == nil {
			t.Errorf("--frame-mib %d was accepted", mib)
		}
	}
	if err := setFrameSize(32); err != nil || frameBytes != 32<<20 {
		t.Fatalf("--frame-mib 32: %v, %d", err, frameBytes)
	}
}

// The number of CPUs of the machine that builds an archive must not matter.
func TestArchiveIgnoresEncoderConcurrency(t *testing.T) {
	quiet(t)
	zipPath := filepath.Join(t.TempDir(), "in.zip")
	writeZip(t, zipPath, browserFiles("chrome-headless-shell-linux64", 6<<20, time.Unix(1_700_000_000, 0), zip.Deflate))
	withFrameBytes(t, 1<<20) // eight or so frames, so that several are compressed at a time
	old := encoderConcurrency
	t.Cleanup(func() { encoderConcurrency = old })
	var want string
	for _, n := range []int{1, 2, 4, 16} {
		encoderConcurrency = n
		m, _ := archiveOf(t, zipPath, zstd.SpeedBestCompression)
		if want == "" {
			want = m.ArchiveSHA
		}
		if m.ArchiveSHA != want {
			t.Fatalf("encoder concurrency %d produced %s, concurrency 1 produced %s", n, m.ArchiveSHA, want)
		}
	}
}

// Nothing that identifies the machine, the user or the time may end up in
// the archive: read it back and look at every header.
func TestArchiveHoldsNoMachineDetails(t *testing.T) {
	quiet(t)
	zipPath := filepath.Join(t.TempDir(), "in.zip")
	writeZip(t, zipPath, browserFiles("chrome-headless-shell-linux64", 1<<20, time.Now(), zip.Deflate))
	_, data := archiveOf(t, zipPath, zstd.SpeedFastest)

	dec, err := zstd.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	tr := tar.NewReader(dec)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		if !h.ModTime.Equal(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("%s: modification time %s", h.Name, h.ModTime)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s: owner %d:%d %q:%q", h.Name, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		if !h.AccessTime.IsZero() || !h.ChangeTime.IsZero() {
			t.Errorf("%s: access or change time recorded", h.Name)
		}
		switch h.Name {
		case "chrome-headless-shell":
			if h.Mode&0o111 == 0 {
				t.Errorf("the executable lost its execute bit: %o", h.Mode)
			}
		case "libvulkan.so":
			if h.Typeflag != tar.TypeSymlink || h.Linkname != "libvulkan.so.1" {
				t.Errorf("symlink not kept: %+v", h)
			}
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"chrome-headless-shell", "libEGL.so", "libvulkan.so", "locales/en-US.pak"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("entries %v, want %v (sorted, root directory stripped)", names, want)
	}
}

// goldenInput is a few bytes of fixed content.
func goldenInput() []zipFile {
	mod := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	return []zipFile{
		{name: "chrome-headless-shell-linux64/chrome-headless-shell", data: []byte("#!/bin/sh\necho golden\n"), mode: 0o755, method: zip.Deflate, modified: mod},
		{name: "chrome-headless-shell-linux64/resources.pak", data: bytes.Repeat([]byte("surfmonkey "), 4096), mode: 0o644, method: zip.Deflate, modified: mod},
		{name: "chrome-headless-shell-linux64/libgolden.so", data: []byte("libgolden.so.1"), mode: fs.ModeSymlink | 0o777, method: zip.Store, modified: mod},
	}
}

func TestArchiveGolden(t *testing.T) {
	quiet(t)
	zipPath := filepath.Join(t.TempDir(), "golden.zip")
	writeZip(t, zipPath, goldenInput())
	m, _ := archiveOf(t, zipPath, zstd.SpeedBestCompression)
	if m.ArchiveSHA != goldenArchiveSHA256 {
		t.Fatalf("the archive of the golden input hashes to %s, not %s: the tar layout or the zstd output changed, and with it every archive hash pinned in browsers.lock.json. If that is intended, set goldenArchiveSHA256 and run: go run ./tools/bundle reproduce --update --accept", m.ArchiveSHA, goldenArchiveSHA256)
	}
}

// ---------------------------------------------------------------------------
// the lock file: reproduce, fetch, verify, lock, hashes

const testVersion = "158.0.1.1"

// fakeCache fills a download cache with one tiny Chrome for Testing archive
// per platform and returns a lock file that pins them, so that every command
// runs without a network.
func fakeCache(t *testing.T, flavors ...string) (cache, lockPath string, lock *bundled.Lock) {
	t.Helper()
	cache = t.TempDir()
	lockPath = filepath.Join(t.TempDir(), "browsers.lock.json")
	verDir := filepath.Join(cache, testVersion)
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lock = &bundled.Lock{Name: browserName, Channel: "Stable", Version: testVersion, Revision: "1", Platforms: map[string]bundled.LockPlatform{}}
	for _, flavor := range flavors {
		plats := map[string]bundled.LockPlatform{}
		for key, p := range platforms {
			name := flavor + "-" + p.Platform + ".zip"
			root := flavor + "-" + p.Platform
			exe := executableFor(flavor, strings.SplitN(key, "-", 2)[0])
			files := []zipFile{
				{name: root + "/" + exe, data: payload(uint64(len(key))+7, 64<<10), mode: 0o755, method: zip.Deflate, modified: time.Unix(1_700_000_000, 0)},
				{name: root + "/resources.pak", data: payload(uint64(len(flavor)), 32<<10), mode: 0o644, method: zip.Deflate, modified: time.Unix(1_700_000_000, 0)},
			}
			zipPath := filepath.Join(verDir, name)
			writeZip(t, zipPath, files)
			sum, err := fileSHA256(zipPath)
			if err != nil {
				t.Fatal(err)
			}
			st, _ := os.Stat(zipPath)
			plats[key] = bundled.LockPlatform{
				Platform: p.Platform, URL: "https://example.invalid/chrome-for-testing-public/" + testVersion + "/" + p.Platform + "/" + name,
				SHA256: sum, Size: st.Size(), Emulated: p.Emulated,
			}
		}
		if flavor == browserName {
			lock.Platforms = plats
		} else {
			if lock.Flavors == nil {
				lock.Flavors = map[string]bundled.LockFlavor{}
			}
			lock.Flavors[flavor] = bundled.LockFlavor{Platforms: plats}
		}
	}
	if err := writeLock(lockPath, lock); err != nil {
		t.Fatal(err)
	}
	return cache, lockPath, lock
}

func mustReadLock(t *testing.T, path string) *bundled.Lock {
	t.Helper()
	l, err := readLock(path)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestReproducePinsAndChecksHashes(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	cache, lockPath, _ := fakeCache(t, browserName, chromeFlavor)
	args := []string{"--lock", lockPath, "--cache", cache}

	// A fresh lock pins no archive hashes, which is an error until they are
	// recorded...
	if err := cmdReproduce(ctx, args); err == nil || !strings.Contains(err.Error(), "no pinned hash") {
		t.Fatalf("unpinned lock: got %v", err)
	}
	// ...and --update records them without being asked twice.
	if err := cmdReproduce(ctx, append([]string{"--update"}, args...)); err != nil {
		t.Fatal(err)
	}
	pinned := mustReadLock(t, lockPath)
	if missingPins(pinned) {
		t.Fatal("--update left an entry without a pinned hash")
	}
	if pinned.Platforms["windows-arm64"].ArchiveSHA256 != pinned.Platforms["windows-amd64"].ArchiveSHA256 {
		t.Error("Windows on Arm embeds the x64 build, so its archive must equal the x64 one")
	}
	if err := cmdReproduce(ctx, args); err != nil {
		t.Fatalf("a rebuild must match the pins it just recorded: %v", err)
	}
	if err := cmdReproduce(ctx, append([]string{"--update", "--only-unpinned"}, args...)); err != nil {
		t.Fatalf("--only-unpinned with every entry pinned has nothing to do: %v", err)
	}

	// A pin that is not what the rebuild gives is an error, and --update
	// alone does not paper over it.
	key := "linux-amd64"
	real := pinned.Platforms[key]
	tampered := pinned
	lp := tampered.Platforms[key]
	lp.ArchiveSHA256 = strings.Repeat("0", 64)
	tampered.Platforms[key] = lp
	if err := writeLock(lockPath, tampered); err != nil {
		t.Fatal(err)
	}
	if err := cmdReproduce(ctx, args); err == nil || !strings.Contains(err.Error(), "differ") {
		t.Fatalf("tampered pin: got %v", err)
	}
	if err := cmdReproduce(ctx, append([]string{"--update"}, args...)); err == nil {
		t.Fatal("--update must not replace a differing pin")
	}
	if got := mustReadLock(t, lockPath).Platforms[key].ArchiveSHA256; got != strings.Repeat("0", 64) {
		t.Fatalf("--update changed a differing pin: %s", got)
	}
	if err := cmdReproduce(ctx, append([]string{"--update", "--accept"}, args...)); err != nil {
		t.Fatal(err)
	}
	if got := mustReadLock(t, lockPath).Platforms[key]; got.ArchiveSHA256 != real.ArchiveSHA256 || got.ArchiveSize != real.ArchiveSize {
		t.Fatalf("--accept pinned %+v, want %+v", got, real)
	}
	if err := cmdReproduce(ctx, []string{"--accept", "--lock", lockPath, "--cache", cache}); err == nil {
		t.Fatal("--accept without --update must be refused")
	}
	if err := cmdReproduce(ctx, append([]string{"--platforms", "plan9-amd64"}, args...)); err == nil {
		t.Fatal("an unknown platform selects nothing and must be an error")
	}
}

func TestReproduceJSONHasNoMachineDetails(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	cache, lockPath, _ := fakeCache(t, browserName)
	if err := cmdReproduce(ctx, []string{"--update", "--lock", lockPath, "--cache", cache, "--format", "text"}); err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	runErr := cmdReproduce(ctx, []string{"--lock", lockPath, "--cache", cache, "--format", "json", "--platforms", "linux-amd64,darwin-arm64"})
	os.Stdout, os.Stderr = oldOut, oldErr
	_ = outW.Close()
	_ = errW.Close()
	stdout, _ := io.ReadAll(outR)
	stderr, _ := io.ReadAll(errR)
	if runErr != nil {
		t.Fatal(runErr)
	}
	// Standard output is the report and nothing else; the progress lines
	// went to standard error.
	var rep rebuildReport
	dec := json.NewDecoder(bytes.NewReader(stdout))
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("standard output is not a JSON document: %v\n%s", err, stdout)
	}
	if dec.More() {
		t.Fatalf("standard output holds more than the report:\n%s", stdout)
	}
	if !bytes.Contains(stderr, []byte("every one identical to the pin")) {
		t.Errorf("progress lines are missing from standard error:\n%s", stderr)
	}
	if rep.Version != testVersion || rep.Level != defaultLevel || len(rep.Results) != 2 {
		t.Fatalf("report: %+v", rep)
	}
	for _, r := range rep.Results {
		if r.Status != statusOK || r.ArchiveSHA256 == "" || r.ArchiveSHA256 != r.Pinned {
			t.Errorf("result %+v", r)
		}
	}
}

func TestFetchComparesWithThePinnedArchive(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	cache, lockPath, _ := fakeCache(t, browserName)
	if err := cmdReproduce(ctx, []string{"--update", "--lock", lockPath, "--cache", cache}); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	fetch := func(extra ...string) error {
		return cmdFetch(ctx, append([]string{"--os", "linux", "--arch", "amd64", "--lock", lockPath, "--cache", cache, "--out", out, "--force"}, extra...))
	}
	if err := fetch(); err != nil {
		t.Fatalf("fetch of a pinned entry: %v", err)
	}
	// Only linux-amd64 was fetched; the others are reported missing, which is not a failure.
	if err := cmdVerify([]string{"--lock", lockPath, "--out", out}); err != nil {
		t.Fatalf("verify of what fetch just built: %v", err)
	}

	// A pin that does not match fails the fetch...
	l := mustReadLock(t, lockPath)
	lp := l.Platforms["linux-amd64"]
	good := lp.ArchiveSHA256
	lp.ArchiveSHA256 = strings.Repeat("a", 64)
	l.Platforms["linux-amd64"] = lp
	if err := writeLock(lockPath, l); err != nil {
		t.Fatal(err)
	}
	if err := fetch(); err == nil || !strings.Contains(err.Error(), "not reproducible") {
		t.Fatalf("fetch with a wrong pin: got %v", err)
	}
	// ...verify notices it on what is on disk...
	if err := cmdVerify([]string{"--lock", lockPath, "--out", out}); err == nil || !strings.Contains(err.Error(), "failed verification") {
		t.Fatalf("verify with a wrong pin: got %v", err)
	}
	// ...a quicker, weaker level is not compared at all...
	if err := fetch("--level", "1"); err != nil {
		t.Fatalf("fetch at level 1 must skip the comparison: %v", err)
	}
	// ...nor are frames of another size...
	if err := fetch("--frame-mib", "1"); err != nil {
		t.Fatalf("fetch with 1 MiB frames must skip the comparison: %v", err)
	}
	if err := fetch("--frame-mib", "0"); err == nil {
		t.Fatal("a frame size of 0 was accepted")
	}
	// ...and the right pin makes it pass again, rebuilding what is stale.
	lp.ArchiveSHA256 = good
	l.Platforms["linux-amd64"] = lp
	if err := writeLock(lockPath, l); err != nil {
		t.Fatal(err)
	}
	if err := cmdFetch(ctx, []string{"--os", "linux", "--arch", "amd64", "--lock", lockPath, "--cache", cache, "--out", out}); err != nil {
		t.Fatalf("fetch after fixing the pin: %v", err)
	}
	var m bundled.Manifest
	data, _ := os.ReadFile(filepath.Join(out, "linux-amd64", "manifest.json"))
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.ArchiveSHA != good {
		t.Fatalf("the archive on disk is %s, the pin is %s (a stale archive of another level or frame size must be rebuilt)", m.ArchiveSHA, good)
	}
}

func TestLockKeepsThePinsOfUnchangedDownloads(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	cache, lockPath, _ := fakeCache(t, browserName)
	if err := cmdReproduce(ctx, []string{"--update", "--lock", lockPath, "--cache", cache}); err != nil {
		t.Fatal(err)
	}
	before := mustReadLock(t, lockPath)

	// The same version again, same bytes: nothing is lost.
	lockArgs := []string{"--version", testVersion, "--flavors", browserName, "--lock", lockPath, "--cache", cache}
	// Pinned entries carry URLs of example.invalid; lock rebuilds them from
	// the template, so point the cache at the template's file names.
	for key, p := range platforms {
		src := filepath.Join(cache, testVersion, browserName+"-"+p.Platform+".zip")
		if _, err := os.Stat(src); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if err := cmdLock(ctx, lockArgs); err != nil {
		t.Fatal(err)
	}
	after := mustReadLock(t, lockPath)
	for key, lp := range before.Platforms {
		if got := after.Platforms[key]; got.ArchiveSHA256 != lp.ArchiveSHA256 || got.ArchiveSHA256 == "" {
			t.Errorf("%s: pin %q became %q", key, lp.ArchiveSHA256, got.ArchiveSHA256)
		}
	}

	// A download that changed loses its pin; the others keep theirs.
	changed := filepath.Join(cache, testVersion, browserName+"-linux64.zip")
	writeZip(t, changed, []zipFile{{name: browserName + "-linux64/" + browserName, data: []byte("new build"), mode: 0o755, method: zip.Deflate, modified: time.Unix(1_800_000_000, 0)}})
	if err := cmdLock(ctx, lockArgs); err != nil {
		t.Fatal(err)
	}
	after = mustReadLock(t, lockPath)
	if got := after.Platforms["linux-amd64"].ArchiveSHA256; got != "" {
		t.Errorf("a changed download kept its pin %s", got)
	}
	if got := after.Platforms["linux-arm64"].ArchiveSHA256; got != before.Platforms["linux-arm64"].ArchiveSHA256 || got == "" {
		t.Errorf("an unchanged download lost its pin: %q", got)
	}
}

func TestHashesFormatsThePins(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	cache, lockPath, _ := fakeCache(t, browserName, chromeFlavor)

	var out bytes.Buffer
	if err := runHashes(&out, []string{"--lock", lockPath, "--format", "markdown"}); err == nil || !strings.Contains(err.Error(), "no pinned archive hash") {
		t.Fatalf("hashes of an unpinned lock: got %v", err)
	}
	if err := cmdReproduce(ctx, []string{"--update", "--lock", lockPath, "--cache", cache}); err != nil {
		t.Fatal(err)
	}
	l := mustReadLock(t, lockPath)

	out.Reset()
	if err := runHashes(&out, []string{"--lock", lockPath, "--format", "markdown"}); err != nil {
		t.Fatal(err)
	}
	md := out.String()
	lines := strings.Split(strings.TrimSpace(md), "\n")
	if len(lines) != 2+len(l.Platforms) {
		t.Fatalf("want a header, a separator and %d rows:\n%s", len(l.Platforms), md)
	}
	for key, lp := range l.Platforms {
		if !strings.Contains(md, "`"+key+"`") || !strings.Contains(md, lp.SHA256) || !strings.Contains(md, lp.ArchiveSHA256) {
			t.Errorf("%s: row missing from\n%s", key, md)
		}
	}
	if !strings.Contains(md, "`windows-arm64` (x64 build, runs through emulation)") {
		t.Errorf("the emulated platform is not marked:\n%s", md)
	}
	if strings.Contains(md, l.Flavors[chromeFlavor].Platforms["linux-amd64"].ArchiveSHA256) {
		t.Error("the default listing must not include the other flavour")
	}

	out.Reset()
	if err := runHashes(&out, []string{"--lock", lockPath, "--format", "markdown", "--flavor", "all"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "**chrome 158.0.1.1**") || !strings.Contains(out.String(), l.Flavors[chromeFlavor].Platforms["linux-amd64"].ArchiveSHA256) {
		t.Errorf("--flavor all misses the full build:\n%s", out.String())
	}
	if err := runHashes(&out, []string{"--lock", lockPath, "--format", "xml"}); err == nil {
		t.Error("an unknown format must be refused")
	}
}

// placeZips copies the archives that fakeCache wrote into a directory in one
// of the layouts --from-dir understands.
func placeZips(t *testing.T, lock *bundled.Lock, cache, dir, layout string) {
	t.Helper()
	for _, lp := range lock.Platforms {
		name := zipName(lock.Version, lp)
		var dest string
		switch layout {
		case "flat":
			dest = filepath.Join(dir, name)
		case "cache":
			dest = filepath.Join(dir, lock.Version, name)
		case "bucket":
			dest = filepath.Join(dir, lock.Version, lp.Platform, name)
		default:
			t.Fatalf("unknown layout %q", layout)
		}
		data, err := os.ReadFile(filepath.Join(cache, lock.Version, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The lock file's URLs of fakeCache cannot be resolved (example.invalid), so
// a fetch that tried the network would fail; the empty download cache shows
// that nothing was downloaded either.
func TestFetchFromDirNeverTouchesTheNetwork(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	for _, layout := range []string{"flat", "cache", "bucket"} {
		t.Run(layout, func(t *testing.T) {
			cache, lockPath, lock := fakeCache(t, browserName)
			mirror, emptyCache, out := t.TempDir(), t.TempDir(), t.TempDir()
			placeZips(t, lock, cache, mirror, layout)
			if err := cmdFetch(ctx, []string{"--all", "--lock", lockPath, "--cache", emptyCache, "--out", out, "--from-dir", mirror}); err != nil {
				t.Fatal(err)
			}
			for _, key := range lock.Keys() {
				if _, err := os.Stat(filepath.Join(out, key, "manifest.json")); err != nil {
					t.Errorf("%s was not built: %v", key, err)
				}
			}
			if left, _ := os.ReadDir(emptyCache); len(left) != 0 {
				t.Errorf("the download cache holds %d entries, nothing should have been downloaded", len(left))
			}
		})
	}
}

func TestFetchFromDirHoldsFilesToTheLock(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	cache, lockPath, lock := fakeCache(t, browserName)
	emptyCache, out := t.TempDir(), t.TempDir()
	fetch := func(mirror string) error {
		return cmdFetch(ctx, []string{"--os", "linux", "--arch", "amd64", "--lock", lockPath, "--cache", emptyCache, "--out", out, "--force", "--from-dir", mirror})
	}
	name := zipName(lock.Version, lock.Platforms["linux-amd64"])

	// A file with another checksum (an older version, a damaged copy) is
	// refused, with both checksums in the message...
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, name), []byte("not the browser"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := fetch(bad)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") || !strings.Contains(err.Error(), lock.Platforms["linux-amd64"].SHA256) {
		t.Fatalf("a wrong file: got %v", err)
	}
	// ...unless the right one is somewhere else in the same directory.
	placeZips(t, lock, cache, bad, "cache")
	if err := fetch(bad); err != nil {
		t.Fatalf("the right file next to a wrong one: %v", err)
	}

	// An empty directory says what is missing and where to get it.
	err = fetch(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), name+" is not in ") || !strings.Contains(err.Error(), lock.Platforms["linux-amd64"].URL) {
		t.Fatalf("an empty directory: got %v", err)
	}
	// A path that is no directory is not mistaken for an empty one.
	if err := fetch(filepath.Join(t.TempDir(), "missing")); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("a missing directory: got %v", err)
	}
	// A directory entry named like the archive does not count either.
	dirs := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirs, name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fetch(dirs); err == nil || !strings.Contains(err.Error(), "is not in") {
		t.Fatalf("a directory named like the archive: got %v", err)
	}
}

func TestFetchFromDirIsAlsoSetByTheEnvironmentAndUsedByReproduce(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	cache, lockPath, lock := fakeCache(t, browserName)
	mirror, emptyCache, out := t.TempDir(), t.TempDir(), t.TempDir()
	placeZips(t, lock, cache, mirror, "flat")
	t.Setenv("SURFMONKEY_BUNDLE_FROM_DIR", mirror)

	// No flag: the variable alone keeps every command off the network.
	if err := cmdReproduce(ctx, []string{"--update", "--lock", lockPath, "--cache", emptyCache}); err != nil {
		t.Fatalf("reproduce: %v", err)
	}
	if err := cmdFetch(ctx, []string{"--all", "--lock", lockPath, "--cache", emptyCache, "--out", out}); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if err := cmdVerify([]string{"--lock", lockPath, "--out", out}); err != nil {
		t.Fatalf("verify of what an offline fetch built: %v", err)
	}
	if left, _ := os.ReadDir(emptyCache); len(left) != 0 {
		t.Errorf("the download cache holds %d entries", len(left))
	}
	// The flag wins over the variable.
	if err := cmdFetch(ctx, []string{"--all", "--force", "--lock", lockPath, "--cache", emptyCache, "--out", out, "--from-dir", t.TempDir()}); err == nil || !strings.Contains(err.Error(), "is not in") {
		t.Fatalf("--from-dir must override the variable, got %v", err)
	}
}

// --download-only on a machine with network access and --from-dir on one
// without are two halves of the same job: what the first leaves in its cache
// is exactly what the second needs, and the second gives the same archives as
// a plain fetch.
func TestDownloadOnlyThenFromDirGivesTheSameArchives(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	cache, lockPath, lock := fakeCache(t, browserName)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.ServeFile(w, r, filepath.Join(cache, lock.Version, filepath.Base(r.URL.Path)))
	}))
	defer srv.Close()
	for key, lp := range lock.Platforms {
		lp.URL = srv.URL + "/chrome-for-testing-public/" + lock.Version + "/" + lp.Platform + "/" + zipName(lock.Version, lp)
		lock.Platforms[key] = lp
	}
	if err := writeLock(lockPath, lock); err != nil {
		t.Fatal(err)
	}
	// Pin the archives first, so that the offline build below is held to them.
	if err := cmdReproduce(ctx, []string{"--update", "--lock", lockPath, "--cache", cache}); err != nil {
		t.Fatal(err)
	}

	if err := cmdFetch(ctx, []string{"--all", "--download-only", "--from-dir", t.TempDir(), "--lock", lockPath, "--cache", t.TempDir()}); err == nil {
		t.Fatal("--download-only together with --from-dir must be refused")
	}

	transfer, assets := t.TempDir(), t.TempDir()
	if err := cmdFetch(ctx, []string{"--all", "--download-only", "--lock", lockPath, "--cache", transfer, "--out", assets}); err != nil {
		t.Fatalf("download only: %v", err)
	}
	if requests.Load() == 0 {
		t.Fatal("nothing was downloaded")
	}
	if built, _ := os.ReadDir(assets); len(built) != 0 {
		t.Errorf("--download-only built %d bundles", len(built))
	}
	seen := map[string]bool{}
	for _, lp := range lock.Platforms {
		name := zipName(lock.Version, lp)
		if seen[name] {
			continue
		}
		seen[name] = true
		sum, err := fileSHA256(filepath.Join(transfer, lock.Version, name))
		if err != nil || sum != lp.SHA256 {
			t.Errorf("%s in the transfer directory: %v (sha256 %s, lock %s)", name, err, sum, lp.SHA256)
		}
	}

	// The connected machine is out of the picture from here on.
	srv.Close()
	before := requests.Load()
	offline, plain := t.TempDir(), t.TempDir()
	if err := cmdFetch(ctx, []string{"--all", "--lock", lockPath, "--cache", t.TempDir(), "--out", offline, "--from-dir", transfer}); err != nil {
		t.Fatalf("offline fetch: %v", err)
	}
	if err := cmdFetch(ctx, []string{"--all", "--lock", lockPath, "--cache", cache, "--out", plain}); err != nil {
		t.Fatalf("plain fetch: %v", err)
	}
	if requests.Load() != before {
		t.Error("the offline fetch reached the server")
	}
	pinned := mustReadLock(t, lockPath)
	for _, key := range pinned.Keys() {
		a, b := readManifest(t, offline, key), readManifest(t, plain, key)
		if a.ArchiveSHA == "" || a.ArchiveSHA != b.ArchiveSHA || a.ArchiveSHA != pinned.Platforms[key].ArchiveSHA256 {
			t.Errorf("%s: offline %s, plain %s, pinned %s", key, a.ArchiveSHA, b.ArchiveSHA, pinned.Platforms[key].ArchiveSHA256)
		}
	}
}

func readManifest(t *testing.T, assets, key string) bundled.Manifest {
	t.Helper()
	var m bundled.Manifest
	data, err := os.ReadFile(filepath.Join(assets, key, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}
