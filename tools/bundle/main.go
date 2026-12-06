// Command bundle prepares the browser archives that get embedded into
// Surfmonkey release binaries.
//
//	go run ./tools/bundle fetch --os linux --arch amd64   # download + repack one platform
//	go run ./tools/bundle fetch --all                     # every platform in browsers.lock.json
//	go run ./tools/bundle fetch --all --download-only --cache ./mirror  # only download and verify, for a machine that is offline
//	go run ./tools/bundle fetch --all --from-dir ./mirror # build from downloaded archives, never touching the network
//	go run ./tools/bundle fetch --flavor chrome           # the full Chrome build instead of the shell
//	go run ./tools/bundle pack --os linux --arch amd64 --from /path/to/chromium --version 158.0.0.0
//	go run ./tools/bundle fetch --frame-mib 32            # other frame size (only the default produces the pinned archive)
//	go run ./tools/bundle lock [--channel Stable] [--version X.Y.Z.W] [--flavors chrome-headless-shell,chrome]
//	go run ./tools/bundle reproduce [--update]            # rebuild every archive and compare it with the lock
//	go run ./tools/bundle hashes --format markdown        # the archive hashes, for release notes
//	go run ./tools/bundle verify
//	go run ./tools/bundle clean
//
// fetch downloads the Chrome for Testing archive pinned in
// internal/bundled/browsers.lock.json (chrome-headless-shell by default, the
// full chrome build with --flavor chrome), verifies its checksum, converts it
// into a zstd compressed tar archive and writes it together with a manifest
// into internal/bundled/assets/<goos>-<goarch>/. Building with -tags bundled
// then embeds the archive into the binary. The archive is made of independent
// 16 MiB frames and a frame table (see internal/bundled/frames.go), which is
// what lets the first start unpack it on every core.
//
// The archive is reproducible: the same download always becomes the same
// bytes, on any machine. browsers.lock.json pins the SHA-256 of each archive
// next to the SHA-256 of the download it is made from; fetch refuses an
// archive that differs, reproduce rebuilds all of them from scratch (CI runs
// it on four operating system and architecture combinations) and hashes
// prints the pins for the release notes.
//
// A machine that cannot reach storage.googleapis.com (an air-gapped build
// host, a package build farm without network access) builds from archives
// that were downloaded elsewhere: fetch --download-only fills a directory on
// a connected machine, fetch --from-dir (or SURFMONKEY_BUNDLE_FROM_DIR) reads
// it on the other one. Every file is checked against the lock file's SHA-256,
// so a mirror or a copy in transit cannot change what ends up in the binary.
package main

import (
	"archive/tar"
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
)

const (
	defaultLock   = "internal/bundled/browsers.lock.json"
	defaultAssets = "internal/bundled/assets"
	cftVersions   = "https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json"
	cftDownload   = "https://storage.googleapis.com/chrome-for-testing-public/%s/%s/%s-%s.zip" // version, platform, flavour, platform
	browserName   = "chrome-headless-shell"
	chromeFlavor  = "chrome"
	// defaultLevel is the zstd level of every published archive (4 selects
	// the encoder's best compression). The pinned hashes in the lock file
	// are those of archives built at this level; other levels are for quick
	// local experiments and skip the comparison.
	defaultLevel = 4
)

// frameBytes is how much of the tar stream goes into one zstd frame. It is a
// variable so that the flags and the tests can change it; only the default,
// bundled.DefaultFrameBytes, produces the pinned archives.
var frameBytes = bundled.DefaultFrameBytes

// encoderConcurrency is the number of frames the packer compresses at the
// same time. It is a constant, not runtime.NumCPU(): the machine a bundle is
// built on must not be an input of the archive. The output does not depend on
// it either, every frame being a function of its own input
// (TestArchiveIgnoresEncoderConcurrency proves that), so a variable that
// tests can change is all it takes.
var encoderConcurrency = 4

// logw receives the progress and result lines; commands that print a
// document on standard output (reproduce --format json) point it at standard
// error for the time they run.
var logw io.Writer = os.Stdout

func logf(format string, a ...any) { _, _ = fmt.Fprintf(logw, format, a...) }
func logln(a ...any)               { _, _ = fmt.Fprintln(logw, a...) }

// knownFlavors are the Chrome for Testing builds Surfmonkey can embed: the
// headless-only shell (default, smaller) and the full browser (new headless
// mode, extensions, a visible window when browser.headless=false).
var knownFlavors = []string{browserName, chromeFlavor}

// platforms maps "<goos>-<goarch>" to the Chrome for Testing platform.
// Windows on Arm has no native build yet; the x64 build runs through the
// operating system's emulation layer. `lock` switches it to win-arm64
// automatically once Chrome for Testing publishes that platform.
var platforms = map[string]bundled.LockPlatform{
	"linux-amd64":   {Platform: "linux64"},
	"linux-arm64":   {Platform: "linux-arm64"},
	"darwin-amd64":  {Platform: "mac-x64"},
	"darwin-arm64":  {Platform: "mac-arm64"},
	"windows-amd64": {Platform: "win64"},
	"windows-arm64": {Platform: "win64", Emulated: true},
}

// executableFor returns the browser executable's path inside an archive of
// the given flavour, relative to the stripped archive root.
func executableFor(flavor, goos string) string {
	switch flavor {
	case chromeFlavor:
		switch goos {
		case "windows":
			return "chrome.exe"
		case "darwin":
			return "Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"
		default:
			return "chrome"
		}
	default:
		if goos == "windows" {
			return browserName + ".exe"
		}
		return browserName
	}
}

func validFlavor(f string) error {
	for _, k := range knownFlavors {
		if k == f {
			return nil
		}
	}
	return fmt.Errorf("unknown flavour %q (known: %s)", f, strings.Join(knownFlavors, ", "))
}

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if len(os.Args) < 2 {
		usage()
		return 2
	}
	var err error
	switch os.Args[1] {
	case "fetch":
		err = cmdFetch(ctx, os.Args[2:])
	case "pack":
		err = cmdPack(ctx, os.Args[2:])
	case "lock":
		err = cmdLock(ctx, os.Args[2:])
	case "reproduce":
		err = cmdReproduce(ctx, os.Args[2:])
	case "hashes":
		err = cmdHashes(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	case "clean":
		err = cmdClean(os.Args[2:])
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bundle:", err)
		return 1
	}
	return 0
}

func usage() {
	fmt.Fprint(os.Stderr, `usage: go run ./tools/bundle <command> [flags]

commands:
  fetch   download the pinned build (chrome-headless-shell, or chrome with --flavor) and write the embeddable archive
          (--download-only only downloads it, --from-dir builds from a directory of downloads without network access)
  pack    build an embeddable archive from a local browser directory
  lock    resolve the latest Chrome for Testing version and refresh browsers.lock.json for every flavour
  reproduce  rebuild every archive from the pinned downloads and compare it with the hash pinned in the lock file
  hashes  print the pinned archive hashes (markdown for release notes)
  verify  check the archives in internal/bundled/assets against the lock file
  clean   remove internal/bundled/assets/*/ and the download cache

run a command with -h for its flags
`)
}

func cacheDir() string {
	if v := os.Getenv("SURFMONKEY_BUNDLE_CACHE"); v != "" {
		return v
	}
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "surfmonkey-bundle")
	}
	return filepath.Join(os.TempDir(), "surfmonkey-bundle")
}

func readLock(p string) (*bundled.Lock, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var l bundled.Lock
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("parse %s: %w", p, err)
	}
	if l.Version == "" || len(l.Platforms) == 0 {
		return nil, fmt.Errorf("%s is incomplete", p)
	}
	return &l, nil
}

// ---------------------------------------------------------------------------
// fetch

func cmdFetch(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("fetch", flag.ExitOnError)
	goos := flags.String("os", runtime.GOOS, "target GOOS")
	goarch := flags.String("arch", runtime.GOARCH, "target GOARCH")
	all := flags.Bool("all", false, "fetch every platform in the lock file")
	lockPath := flags.String("lock", defaultLock, "lock file")
	out := flags.String("out", defaultAssets, "assets directory")
	cache := flags.String("cache", cacheDir(), "download cache directory")
	fromDir := flags.String("from-dir", os.Getenv("SURFMONKEY_BUNDLE_FROM_DIR"), "use the Chrome for Testing archives in this directory instead of downloading them: no network access (env SURFMONKEY_BUNDLE_FROM_DIR)")
	downloadOnly := flags.Bool("download-only", false, "only download and verify the archives into --cache, for copying to a machine that builds with --from-dir")
	force := flags.Bool("force", false, "rebuild the archive even when it is up to date")
	level := flags.Int("level", defaultLevel, "zstd level: 1 fastest, 2 default, 3 better, 4 best (only 4 produces the pinned archive)")
	frameMiB := flags.Int("frame-mib", bundled.DefaultFrameBytes>>20, "MiB of the tar stream per zstd frame, 1 to 64 (only the default produces the pinned archive)")
	flavor := flags.String("flavor", envOr("SURFMONKEY_BUNDLE_FLAVOR", browserName), "browser build to embed: chrome-headless-shell (default) or chrome")
	_ = flags.Parse(args)
	if err := setFrameSize(*frameMiB); err != nil {
		return err
	}

	if err := validFlavor(*flavor); err != nil {
		return err
	}
	if *downloadOnly && *fromDir != "" {
		return errors.New("--download-only downloads archives and --from-dir reads them from a directory: use one of them")
	}
	lock, err := readLock(*lockPath)
	if err != nil {
		return err
	}
	plats, ok := lock.PlatformsFor(*flavor)
	if !ok {
		return fmt.Errorf("%s has no entry for flavour %s (run: go run ./tools/bundle lock)", *lockPath, *flavor)
	}
	keys := []string{bundled.Key(*goos, *goarch)}
	if *all {
		keys = lock.Keys()
	}
	src := archiveSource{cache: *cache, fromDir: *fromDir}
	for _, key := range keys {
		lp, ok := plats[key]
		if !ok {
			return fmt.Errorf("no entry for %s in %s (supported: %s)", key, *lockPath, strings.Join(lock.Keys(), ", "))
		}
		if *downloadOnly {
			p, err := download(ctx, *cache, lock.Version, lp)
			if err != nil {
				return err
			}
			logf("%s: %s\n", key, p)
			continue
		}
		dest := filepath.Join(*out, key)
		if !*force && upToDate(dest, lock, *flavor, lp) {
			logf("%s: up to date (%s %s)\n", key, *flavor, lock.Version)
			continue
		}
		zipPath, err := src.zip(ctx, lock.Version, lp)
		if err != nil {
			return err
		}
		built, err := repackZip(ctx, zipPath, dest, newManifest(lock, *flavor, key, lp), encoderLevel(*level))
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		switch {
		case lp.ArchiveSHA256 == "":
			logf("%s: the lock file pins no archive hash yet (run: go run ./tools/bundle reproduce --update)\n", key)
		case *level != defaultLevel || frameBytes != bundled.DefaultFrameBytes:
			logf("%s: built at level %d with %d MiB frames, not compared with the pinned archive hash\n", key, *level, frameBytes>>20)
		case !strings.EqualFold(built.ArchiveSHA, lp.ArchiveSHA256):
			// The archive is already in place; fail loudly so a release
			// build never embeds bytes nobody pinned.
			return fmt.Errorf("%s: the archive built from %s has sha256 %s, the lock file pins %s: the build is not reproducible (a different Go or zstd version?) or the packing changed on purpose (then run: go run ./tools/bundle reproduce --update --accept)", key, path.Base(lp.URL), built.ArchiveSHA, lp.ArchiveSHA256)
		default:
			logf("%s: archive sha256 %s matches the lock file\n", key, built.ArchiveSHA[:12])
		}
	}
	if *downloadOnly {
		scope := ""
		if *all {
			scope = " --all"
		}
		logf("downloaded and verified into %s\ncopy %s to the machine that builds and run there: go run ./tools/bundle fetch%s --from-dir %s\n",
			filepath.Join(*cache, lock.Version), *cache, scope, *cache)
	}
	return nil
}

// archiveSource says where fetch and reproduce get the Chrome for Testing
// archives from: the network, through the download cache, or, for a machine
// that cannot reach storage.googleapis.com, a directory that holds them.
type archiveSource struct {
	cache   string
	fromDir string
}

// zip returns the path of the verified archive for one lock entry.
func (s archiveSource) zip(ctx context.Context, version string, lp bundled.LockPlatform) (string, error) {
	if s.fromDir != "" {
		return findInDir(s.fromDir, version, lp)
	}
	return download(ctx, s.cache, version, lp)
}

// zipName is the file name of the download behind one lock entry.
func zipName(version string, lp bundled.LockPlatform) string {
	name := path.Base(lp.URL)
	if name == "" || name == "." || name == "/" {
		name = fmt.Sprintf("%s-%s-%s.zip", browserName, version, lp.Platform)
	}
	return name
}

// dirCandidates are the places a downloaded archive may sit in a directory:
// directly in it, in the layout of the download cache (<version>/<file>, what
// fetch --download-only writes) and in the layout of the storage bucket
// (<version>/<platform>/<file>, what mirroring the bucket produces).
func dirCandidates(dir, version string, lp bundled.LockPlatform) []string {
	name := zipName(version, lp)
	return []string{
		filepath.Join(dir, name),
		filepath.Join(dir, version, name),
		filepath.Join(dir, version, lp.Platform, name),
	}
}

// findInDir returns the archive of one lock entry from a directory of
// downloads, after checking it against the lock file. It never touches the
// network. A file with another checksum is skipped, so one directory can hold
// the archives of several versions side by side, and is reported when no other
// file qualifies.
func findInDir(dir, version string, lp bundled.LockPlatform) (string, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("--from-dir %s is not a directory", dir)
	}
	candidates := dirCandidates(dir, version, lp)
	var mismatched []string
	for _, p := range candidates {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		if lp.SHA256 == "" {
			logf("using %s (the lock file pins no checksum for it)\n", p)
			return p, nil
		}
		sum, err := fileSHA256(p)
		if err != nil {
			return "", err
		}
		if strings.EqualFold(sum, lp.SHA256) {
			logf("using %s\n", p)
			return p, nil
		}
		mismatched = append(mismatched, fmt.Sprintf("%s has sha256 %s", p, sum))
	}
	name := zipName(version, lp)
	if len(mismatched) > 0 {
		return "", fmt.Errorf("checksum mismatch for %s: %s, the lock file says %s (a damaged copy, or an archive of another version than %s)", name, strings.Join(mismatched, "; "), lp.SHA256, version)
	}
	return "", fmt.Errorf("%s is not in %s (looked for %s); download %s on a machine that can reach it and copy the file there (go run ./tools/bundle fetch --download-only does that for every archive)", name, dir, strings.Join(candidates, ", "), lp.URL)
}

// newManifest returns the manifest of the archive built from one lock entry,
// before the archive itself is written.
func newManifest(lock *bundled.Lock, flavor, key string, lp bundled.LockPlatform) bundled.Manifest {
	parts := strings.SplitN(key, "-", 2)
	return bundled.Manifest{
		Name:         flavor,
		Version:      lock.Version,
		Revision:     lock.Revision,
		Channel:      lock.Channel,
		Platform:     lp.Platform,
		OS:           parts[0],
		Arch:         parts[1],
		Emulated:     lp.Emulated,
		Source:       lp.URL,
		SourceSHA256: lp.SHA256,
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// upToDate reports whether dest already holds an archive for this lock entry.
func upToDate(dest string, lock *bundled.Lock, flavor string, lp bundled.LockPlatform) bool {
	data, err := os.ReadFile(filepath.Join(dest, "manifest.json"))
	if err != nil {
		return false
	}
	var m bundled.Manifest
	if json.Unmarshal(data, &m) != nil {
		return false
	}
	if m.Name != flavor || m.Version != lock.Version || m.Platform != lp.Platform || !strings.EqualFold(m.SourceSHA256, lp.SHA256) {
		return false
	}
	if lp.ArchiveSHA256 != "" && !strings.EqualFold(m.ArchiveSHA, lp.ArchiveSHA256) {
		return false
	}
	st, err := os.Stat(filepath.Join(dest, m.Archive))
	return err == nil && st.Size() == m.ArchiveSize
}

func encoderLevel(n int) zstd.EncoderLevel {
	switch {
	case n <= 1:
		return zstd.SpeedFastest
	case n == 2:
		return zstd.SpeedDefault
	case n == 3:
		return zstd.SpeedBetterCompression
	default:
		return zstd.SpeedBestCompression
	}
}

// setFrameSize applies --frame-mib.
func setFrameSize(mib int) error {
	if mib < 1 || mib > 64 {
		return fmt.Errorf("--frame-mib %d: use 1 to 64", mib)
	}
	frameBytes = mib << 20
	return nil
}

// download fetches the archive into the cache (reusing a verified copy) and
// returns its path.
func download(ctx context.Context, cache, version string, lp bundled.LockPlatform) (string, error) {
	dir := filepath.Join(cache, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := zipName(version, lp)
	dest := filepath.Join(dir, name)
	if st, err := os.Stat(dest); err == nil && st.Size() > 0 {
		if lp.SHA256 == "" {
			logf("using cached %s\n", dest)
			return dest, nil
		}
		if sum, err := fileSHA256(dest); err == nil && strings.EqualFold(sum, lp.SHA256) {
			logf("using cached %s\n", dest)
			return dest, nil
		}
	}
	logf("downloading %s\n", lp.URL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, lp.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "surfmonkey-bundle/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: HTTP %s", lp.URL, resp.Status)
	}
	part := dest + ".part"
	f, err := os.Create(part)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	pr := &progress{total: resp.ContentLength, label: name, started: time.Now()}
	_, err = io.Copy(io.MultiWriter(f, h, pr), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	pr.done()
	if err != nil {
		_ = os.Remove(part)
		return "", fmt.Errorf("download %s: %w", lp.URL, err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if lp.SHA256 != "" && !strings.EqualFold(got, lp.SHA256) {
		_ = os.Remove(part)
		return "", fmt.Errorf("checksum mismatch for %s: got %s, lock says %s", lp.URL, got, lp.SHA256)
	}
	if err := os.Rename(part, dest); err != nil {
		return "", err
	}
	return dest, nil
}

type progress struct {
	total   int64
	n       int64
	label   string
	started time.Time
	last    time.Time
}

func (p *progress) Write(b []byte) (int, error) {
	p.n += int64(len(b))
	if time.Since(p.last) > 2*time.Second {
		p.last = time.Now()
		if p.total > 0 {
			logf("  %s: %d%% (%d/%d MB)\n", p.label, p.n*100/p.total, p.n>>20, p.total>>20)
		} else {
			logf("  %s: %d MB\n", p.label, p.n>>20)
		}
	}
	return len(b), nil
}

func (p *progress) done() {
	logf("  %s: %d MB in %s\n", p.label, p.n>>20, time.Since(p.started).Round(time.Second))
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---------------------------------------------------------------------------
// archive conversion

// entry is one file to put into the archive.
type entry struct {
	name    string // slash separated path inside the archive
	mode    fs.FileMode
	size    int64
	link    string
	modTime time.Time
	open    func() (io.ReadCloser, error)
}

// repackZip converts a Chrome for Testing zip into the embeddable archive.
func repackZip(ctx context.Context, zipPath, dest string, m bundled.Manifest, level zstd.EncoderLevel) (bundled.Manifest, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return bundled.Manifest{}, fmt.Errorf("open %s: %w", zipPath, err)
	}
	defer func() { _ = zr.Close() }()
	var entries []entry
	for _, f := range zr.File {
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "./")
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		if f.UncompressedSize64 > math.MaxInt64 {
			return bundled.Manifest{}, fmt.Errorf("%s: entry too large", name)
		}
		e := entry{name: name, mode: f.Mode(), size: int64(f.UncompressedSize64), modTime: f.Modified}
		if f.Mode()&fs.ModeSymlink != 0 {
			rc, err := f.Open()
			if err != nil {
				return bundled.Manifest{}, err
			}
			target, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				return bundled.Manifest{}, err
			}
			e.link = string(target)
		} else {
			e.open = f.Open
		}
		entries = append(entries, e)
	}
	stripCommonRoot(entries)
	return writeArchive(ctx, entries, dest, m, level)
}

// stripCommonRoot removes a single top-level directory shared by every entry
// (Chrome for Testing archives wrap their files in <flavour>-<platform>/).
func stripCommonRoot(entries []entry) {
	if len(entries) == 0 {
		return
	}
	root := ""
	for i, e := range entries {
		parts := strings.SplitN(e.name, "/", 2)
		if len(parts) < 2 {
			return
		}
		if i == 0 {
			root = parts[0]
		} else if parts[0] != root {
			return
		}
	}
	for i := range entries {
		entries[i].name = strings.TrimPrefix(entries[i].name, root+"/")
	}
}

// writeArchive produces dest/bundle.tar.zst and dest/manifest.json and
// returns the manifest it wrote.
//
// The archive is a function of the entry names, modes, link targets and
// contents and of the encoder settings, and of nothing else: entries are
// sorted by name, every header carries the same modification time and no
// owner, the tar format is fixed, and the encoder configuration does not
// depend on the machine. Only the manifest's createdAt records when it ran.
func writeArchive(ctx context.Context, entries []entry, dest string, m bundled.Manifest, level zstd.EncoderLevel) (bundled.Manifest, error) {
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	exe := m.Executable
	if exe == "" {
		exe = executableFor(m.Name, m.OS)
	}
	found := false
	for _, e := range entries {
		if e.name == exe {
			found = true
			break
		}
	}
	if !found {
		return bundled.Manifest{}, fmt.Errorf("executable %s not found in archive", exe)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return bundled.Manifest{}, err
	}
	archivePath := filepath.Join(dest, "bundle.tar.zst")
	tmp := archivePath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return bundled.Manifest{}, err
	}
	defer func() { _ = os.Remove(tmp) }()
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(f, h)}
	fw, err := bundled.NewFrameWriter(cw, bundled.FrameOptions{Level: level, FrameBytes: frameBytes, Concurrency: encoderConcurrency})
	if err != nil {
		return bundled.Manifest{}, err
	}
	defer fw.Abort() // no effect once the archive is closed
	tw := tar.NewWriter(fw)
	var unpacked int64
	files := 0
	fixed := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	logf("packing %d entries for %s/%s (%s %s)\n", len(entries), m.OS, m.Arch, m.Name, m.Version)
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return bundled.Manifest{}, err
		}
		hdr := &tar.Header{Name: e.name, ModTime: fixed, Format: tar.FormatPAX}
		switch {
		case e.link != "":
			hdr.Typeflag = tar.TypeSymlink
			hdr.Linkname = e.link
			hdr.Mode = 0o777
			if err := tw.WriteHeader(hdr); err != nil {
				return bundled.Manifest{}, err
			}
		default:
			hdr.Typeflag = tar.TypeReg
			hdr.Size = e.size
			perm := int64(e.mode.Perm())
			if perm == 0 {
				perm = 0o644
			}
			if m.OS == "windows" && (e.name == exe || strings.HasSuffix(e.name, ".exe")) {
				perm |= 0o111
			}
			if e.name == exe {
				perm |= 0o111
			}
			hdr.Mode = perm
			if err := tw.WriteHeader(hdr); err != nil {
				return bundled.Manifest{}, err
			}
			rc, err := e.open()
			if err != nil {
				return bundled.Manifest{}, err
			}
			n, err := io.Copy(tw, rc)
			_ = rc.Close()
			if err != nil {
				return bundled.Manifest{}, fmt.Errorf("write %s: %w", e.name, err)
			}
			if n != e.size {
				return bundled.Manifest{}, fmt.Errorf("%s: wrote %d bytes, expected %d", e.name, n, e.size)
			}
			unpacked += n
		}
		files++
	}
	if err := tw.Close(); err != nil {
		return bundled.Manifest{}, err
	}
	if err := fw.Close(); err != nil {
		return bundled.Manifest{}, err
	}
	if err := f.Close(); err != nil {
		return bundled.Manifest{}, err
	}
	m.Executable = exe
	m.Archive = "bundle.tar.zst"
	m.ArchiveSHA = hex.EncodeToString(h.Sum(nil))
	m.ArchiveSize = cw.n
	m.UnpackedSize = unpacked
	m.Files = files
	m.CreatedAt = time.Now().UTC().Truncate(time.Second)
	if err := os.Rename(tmp, archivePath); err != nil {
		return bundled.Manifest{}, err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return bundled.Manifest{}, err
	}
	if err := os.WriteFile(filepath.Join(dest, "manifest.json"), append(data, '\n'), 0o644); err != nil {
		return bundled.Manifest{}, err
	}
	logf("wrote %s (%d MB compressed in %d frames, %d MB unpacked, %d files, sha256 %s)\n", archivePath, cw.n>>20, fw.Frames(), unpacked>>20, files, m.ArchiveSHA[:12])
	return m, nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// ---------------------------------------------------------------------------
// pack

func cmdPack(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("pack", flag.ExitOnError)
	goos := flags.String("os", runtime.GOOS, "target GOOS")
	goarch := flags.String("arch", runtime.GOARCH, "target GOARCH")
	from := flags.String("from", "", "directory containing the browser (required)")
	version := flags.String("version", "", "browser version to record (required)")
	name := flags.String("name", browserName, "browser build name (chrome-headless-shell, chrome or a custom label)")
	executable := flags.String("executable", "", "executable path relative to --from (default: derived from --name and --os)")
	out := flags.String("out", defaultAssets, "assets directory")
	level := flags.Int("level", defaultLevel, "zstd level: 1 fastest, 2 default, 3 better, 4 best")
	frameMiB := flags.Int("frame-mib", bundled.DefaultFrameBytes>>20, "MiB of the tar stream per zstd frame, 1 to 64")
	_ = flags.Parse(args)
	if err := setFrameSize(*frameMiB); err != nil {
		return err
	}
	if *from == "" || *version == "" {
		return errors.New("pack requires --from and --version")
	}
	var entries []entry
	root := filepath.Clean(*from)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return nil
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			entries = append(entries, entry{name: rel, mode: info.Mode(), link: filepath.ToSlash(target), modTime: info.ModTime()})
		case info.Mode().IsRegular():
			p := p
			entries = append(entries, entry{name: rel, mode: info.Mode(), size: info.Size(), modTime: info.ModTime(), open: func() (io.ReadCloser, error) { return os.Open(p) }})
		}
		return nil
	})
	if err != nil {
		return err
	}
	m := bundled.Manifest{Name: *name, Version: *version, Platform: "custom", OS: *goos, Arch: *goarch, Source: "file://" + root, Executable: filepath.ToSlash(*executable)}
	_, err = writeArchive(ctx, entries, filepath.Join(*out, bundled.Key(*goos, *goarch)), m, encoderLevel(*level))
	return err
}

// ---------------------------------------------------------------------------
// lock

type cftIndex struct {
	Channels map[string]struct {
		Version   string `json:"version"`
		Revision  string `json:"revision"`
		Downloads map[string][]struct {
			Platform string `json:"platform"`
			URL      string `json:"url"`
		} `json:"downloads"`
	} `json:"channels"`
}

func cmdLock(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("lock", flag.ExitOnError)
	channel := flags.String("channel", "Stable", "Chrome for Testing channel (Stable, Beta, Dev, Canary)")
	version := flags.String("version", "", "pin this exact version instead of the channel's current one")
	lockPath := flags.String("lock", defaultLock, "lock file to write")
	cache := flags.String("cache", cacheDir(), "download cache directory")
	flavorList := flags.String("flavors", strings.Join(knownFlavors, ","), "comma separated builds to pin")
	_ = flags.Parse(args)

	var flavors []string
	for _, f := range strings.Split(*flavorList, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if err := validFlavor(f); err != nil {
			return err
		}
		flavors = append(flavors, f)
	}
	if len(flavors) == 0 {
		return errors.New("no flavours selected")
	}
	// Entries whose download did not change keep their pinned archive hash,
	// so running lock twice, or for the version that is already pinned,
	// loses nothing.
	previous, _ := readLock(*lockPath)
	oldVersion := ""
	if previous != nil {
		oldVersion = previous.Version
	}
	lock := &bundled.Lock{Name: browserName, Channel: *channel, Version: *version, Platforms: map[string]bundled.LockPlatform{}, Flavors: map[string]bundled.LockFlavor{}}
	urls := map[string]map[string]string{} // flavour -> platform -> url
	if *version == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cftVersions, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: HTTP %s", cftVersions, resp.Status)
		}
		var idx cftIndex
		if err := json.NewDecoder(resp.Body).Decode(&idx); err != nil {
			return fmt.Errorf("decode %s: %w", cftVersions, err)
		}
		ch, ok := idx.Channels[*channel]
		if !ok {
			return fmt.Errorf("channel %q not found", *channel)
		}
		lock.Version, lock.Revision = ch.Version, ch.Revision
		for _, f := range flavors {
			urls[f] = map[string]string{}
			for _, d := range ch.Downloads[f] {
				urls[f][d.Platform] = d.URL
			}
		}
	}
	// Native Windows on Arm builds replace the emulated x64 one as soon as
	// Chrome for Testing publishes them.
	targets := map[string]bundled.LockPlatform{}
	for k, v := range platforms {
		targets[k] = v
	}
	if u := urls[browserName]["win-arm64"]; u != "" {
		targets["windows-arm64"] = bundled.LockPlatform{Platform: "win-arm64"}
		logln("Chrome for Testing publishes win-arm64: pinning the native Windows on Arm build")
	}
	for _, flavor := range flavors {
		logf("pinning %s %s (%s)\n", flavor, lock.Version, *channel)
		plats := map[string]bundled.LockPlatform{}
		for _, key := range sortedKeys(targets) {
			p := targets[key]
			url := urls[flavor][p.Platform]
			if url == "" {
				url = fmt.Sprintf(cftDownload, lock.Version, p.Platform, flavor, p.Platform)
			}
			lp := bundled.LockPlatform{Platform: p.Platform, URL: url, Emulated: p.Emulated}
			zipPath, err := download(ctx, *cache, lock.Version, lp)
			if err != nil {
				return err
			}
			sum, err := fileSHA256(zipPath)
			if err != nil {
				return err
			}
			st, err := os.Stat(zipPath)
			if err != nil {
				return err
			}
			lp.SHA256, lp.Size = sum, st.Size()
			if previous != nil {
				if old, ok := previous.Entry(flavor, key); ok && strings.EqualFold(old.SHA256, lp.SHA256) {
					lp.ArchiveSHA256, lp.ArchiveSize = old.ArchiveSHA256, old.ArchiveSize
				}
			}
			plats[key] = lp
			logf("  %-14s %s  %d MB  %s\n", key, p.Platform, lp.Size>>20, sum[:16])
		}
		if flavor == browserName {
			lock.Platforms = plats
		} else {
			lock.Flavors[flavor] = bundled.LockFlavor{Platforms: plats}
		}
	}
	if len(lock.Flavors) == 0 {
		lock.Flavors = nil
	}
	if len(lock.Platforms) == 0 {
		// Only alternative flavours were pinned: keep the default's entries.
		if old, err := readLock(*lockPath); err == nil {
			lock.Platforms = old.Platforms
			if old.Version != lock.Version {
				return fmt.Errorf("refusing to pin %s %s next to %s %s: pin every flavour in one run", flavors[0], lock.Version, old.Name, old.Version)
			}
		}
	}
	lock.UpdatedAt = time.Now().UTC().Truncate(time.Second)
	if err := writeLock(*lockPath, lock); err != nil {
		return err
	}
	logf("wrote %s\n", *lockPath)
	if lock.Version != oldVersion || missingPins(lock) {
		logln("archive hashes are not pinned for the new downloads yet: run `go run ./tools/bundle reproduce --update`")
	}
	return nil
}

// writeLock stores the lock file the way every command does.
func writeLock(path string, lock *bundled.Lock) error {
	data, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// missingPins reports whether an entry of the lock lacks its archive hash.
func missingPins(lock *bundled.Lock) bool {
	for _, flavor := range lock.FlavorNames() {
		plats, _ := lock.PlatformsFor(flavor)
		for _, lp := range plats {
			if lp.ArchiveSHA256 == "" {
				return true
			}
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---------------------------------------------------------------------------
// verify / clean

func cmdVerify(args []string) error {
	flags := flag.NewFlagSet("verify", flag.ExitOnError)
	lockPath := flags.String("lock", defaultLock, "lock file")
	out := flags.String("out", defaultAssets, "assets directory")
	_ = flags.Parse(args)
	lock, err := readLock(*lockPath)
	if err != nil {
		return err
	}
	failed := 0
	for _, key := range lock.Keys() {
		dir := filepath.Join(*out, key)
		data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			logf("%-14s missing (run: go run ./tools/bundle fetch --os %s --arch %s)\n", key, strings.SplitN(key, "-", 2)[0], strings.SplitN(key, "-", 2)[1])
			continue
		}
		var m bundled.Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			logf("%-14s invalid manifest: %v\n", key, err)
			failed++
			continue
		}
		sum, err := fileSHA256(filepath.Join(dir, m.Archive))
		plats, known := lock.PlatformsFor(m.Name)
		switch {
		case err != nil:
			logf("%-14s archive unreadable: %v\n", key, err)
			failed++
		case !strings.EqualFold(sum, m.ArchiveSHA):
			logf("%-14s archive checksum mismatch\n", key)
			failed++
		case m.Version != lock.Version:
			logf("%-14s version %s differs from lock %s\n", key, m.Version, lock.Version)
			failed++
		case m.Platform != "custom" && known && !strings.EqualFold(plats[key].SHA256, m.SourceSHA256):
			logf("%-14s source checksum differs from the lock entry for %s\n", key, m.Name)
			failed++
		case m.Platform != "custom" && known && plats[key].ArchiveSHA256 != "" && !strings.EqualFold(plats[key].ArchiveSHA256, m.ArchiveSHA):
			logf("%-14s archive sha256 %s differs from the %s the lock file pins (built at another level, or not reproducible: run reproduce)\n", key, m.ArchiveSHA[:12], plats[key].ArchiveSHA256[:12])
			failed++
		default:
			logf("%-14s ok (%s %s, %d MB)\n", key, m.Name, m.Version, m.ArchiveSize>>20)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d platform(s) failed verification", failed)
	}
	return nil
}

func cmdClean(args []string) error {
	flags := flag.NewFlagSet("clean", flag.ExitOnError)
	out := flags.String("out", defaultAssets, "assets directory")
	cache := flags.String("cache", cacheDir(), "download cache directory")
	keepCache := flags.Bool("keep-cache", false, "do not delete the download cache")
	_ = flags.Parse(args)
	entries, err := os.ReadDir(*out)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			p := filepath.Join(*out, e.Name())
			logln("removing", p)
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
	}
	if !*keepCache {
		logln("removing", *cache)
		return os.RemoveAll(*cache)
	}
	return nil
}
