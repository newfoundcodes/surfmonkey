package bundled

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

// ---------------------------------------------------------------------------
// helpers

func prng(seed uint64) func() uint64 {
	x := seed*2685821657736338717 + 88172645463325252
	return func() uint64 {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		return x
	}
}

var vocabulary = strings.Fields("chrome headless shell locale pak resource icu data swiftshader vulkan egl gles " +
	"render capture document stream archive frame table decode window block literal sequence offset match")

// textOf returns n bytes of text-like data: it compresses well, but not to
// one repeated block.
func textOf(seed uint64, n int) []byte {
	next := prng(seed)
	var b bytes.Buffer
	for b.Len() < n {
		b.WriteString(vocabulary[next()%uint64(len(vocabulary))])
		b.WriteByte(' ')
		if next()%53 == 0 {
			fmt.Fprintf(&b, "%d ", next())
		}
	}
	return b.Bytes()[:n]
}

// bigEntries is a tree of several files of a few hundred kilobytes, enough
// for dozens of small frames.
func bigEntries() []fakeEntry {
	entries := defaultEntries()
	for i := range 6 {
		entries = append(entries, fakeEntry{name: fmt.Sprintf("data/part-%d.bin", i), mode: 0o644, body: string(textOf(uint64(i+1), 150<<10+i*997))})
	}
	return entries
}

// treeDigest hashes the names, kinds, sizes, permissions and contents below dir.
func treeDigest(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		info, err := d.Info()
		if err != nil {
			return err
		}
		perm := info.Mode().Perm()
		if runtime.GOOS == "windows" {
			perm = 0
		}
		fmt.Fprintf(h, "%s|%v|%d|%o\n", filepath.ToSlash(rel), info.Mode().Type(), info.Size(), perm)
		switch {
		case info.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h.Write(b)
		case info.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "->%s\n", l)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// settled fails the test unless the goroutines that existed before are the
// only ones left, which proves that the readers and writers stopped.
func settled(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			n := runtime.Stack(buf, true)
			t.Fatalf("%d goroutines are left, %d existed before:\n%s", runtime.NumGoroutine(), before, buf[:n])
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func withFrameWorkers(t *testing.T, n int) {
	t.Helper()
	old := frameWorkers
	frameWorkers = func() int { return n }
	t.Cleanup(func() { frameWorkers = old })
}

func readAll(t *testing.T, rd io.ReadCloser) []byte {
	t.Helper()
	b, err := io.ReadAll(rd)
	if err != nil {
		t.Fatalf("read the archive: %v", err)
	}
	if err := rd.Close(); err != nil {
		t.Fatal(err)
	}
	return b
}

// ---------------------------------------------------------------------------
// the writer and the table

func TestFrameWriterRoundTrip(t *testing.T) {
	const frame = 4096
	for _, size := range []int{1, frame - 1, frame, frame + 1, 5*frame + 7, 1<<20 + 3} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			payload := textOf(uint64(size), size)
			var buf bytes.Buffer
			fw, err := NewFrameWriter(&buf, FrameOptions{Level: zstd.SpeedFastest, FrameBytes: frame, Concurrency: 3})
			if err != nil {
				t.Fatal(err)
			}
			// Irregular chunks: the writer must not depend on how it is fed.
			next := prng(7)
			for rest := payload; len(rest) > 0; {
				n := min(int(next()%9000)+1, len(rest))
				if _, err := fw.Write(rest[:n]); err != nil {
					t.Fatal(err)
				}
				rest = rest[n:]
			}
			if err := fw.Close(); err != nil {
				t.Fatal(err)
			}
			archive := buf.Bytes()

			spans, ok, err := parseFrameTable(archive)
			if err != nil || !ok {
				t.Fatalf("parseFrameTable: ok %v, err %v", ok, err)
			}
			if want := (size + frame - 1) / frame; len(spans) != want {
				t.Fatalf("%d frames, want %d", len(spans), want)
			}
			for i, s := range spans {
				if i < len(spans)-1 && s.raw != frame {
					t.Fatalf("frame %d holds %d bytes, want %d", i, s.raw, frame)
				}
			}
			if decodedSize(spans) != int64(size) {
				t.Fatalf("the table accounts for %d bytes, want %d", decodedSize(spans), size)
			}

			rd, frames, err := openArchive(archive, 1<<30)
			if err != nil {
				t.Fatal(err)
			}
			if frames != len(spans) {
				t.Fatalf("openArchive reports %d frames, the table has %d", frames, len(spans))
			}
			if got := readAll(t, rd); !bytes.Equal(got, payload) {
				t.Fatal("the frames do not decode to what was written")
			}

			// An ordinary zstd decoder reads the archive as one stream.
			dec, err := zstd.NewReader(bytes.NewReader(archive))
			if err != nil {
				t.Fatal(err)
			}
			defer dec.Close()
			if got, err := io.ReadAll(dec); err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("a plain zstd decoder gives %d bytes (err %v), want the %d written", len(got), err, size)
			}
		})
	}
}

// Every frame is a function of its own input, so the archive does not
// depend on how many are compressed at a time.
func TestFrameWriterIgnoresConcurrency(t *testing.T) {
	payload := textOf(3, 300_000)
	want := framed(t, payload, 8192, 1)
	for _, n := range []int{2, 3, 8} {
		if got := framed(t, payload, 8192, n); !bytes.Equal(got, want) {
			t.Fatalf("concurrency %d writes other bytes than concurrency 1", n)
		}
	}
}

func TestFrameWriterRefusesWhatCannotBeRight(t *testing.T) {
	for _, size := range []int{minFrameBytes - 1, maxFrameBytes + 1, -1} {
		if _, err := NewFrameWriter(io.Discard, FrameOptions{FrameBytes: size}); err == nil {
			t.Errorf("a frame size of %d was accepted", size)
		}
	}
	fw, err := NewFrameWriter(io.Discard, FrameOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := fw.Close(); err == nil {
		t.Error("an archive of nothing was accepted")
	}
	if _, err := fw.Write([]byte("x")); err == nil {
		t.Error("a closed writer accepted data")
	}
}

type failingWriter struct {
	left int
	err  error
}

func (f *failingWriter) Write(p []byte) (int, error) {
	if len(p) > f.left {
		return 0, f.err
	}
	f.left -= len(p)
	return len(p), nil
}

func TestFrameWriterReportsAFailingDestination(t *testing.T) {
	before := runtime.NumGoroutine()
	boom := errors.New("disk full")
	fw, err := NewFrameWriter(&failingWriter{left: 300, err: boom}, FrameOptions{Level: zstd.SpeedFastest, FrameBytes: 2048, Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	var werr error
	payload := textOf(1, 200_000)
	for rest := payload; len(rest) > 0 && werr == nil; {
		n := min(5000, len(rest))
		_, werr = fw.Write(rest[:n])
		rest = rest[n:]
	}
	if !errors.Is(werr, boom) {
		// The failure may only show up when the writer is closed.
		werr = fw.Close()
	}
	if !errors.Is(werr, boom) {
		t.Fatalf("the error of the destination was lost: %v", werr)
	}
	if err := fw.Close(); !errors.Is(err, boom) {
		t.Fatalf("a second Close: %v", err)
	}
	settled(t, before)
}

func TestFrameWriterAbortReleasesEverything(t *testing.T) {
	before := runtime.NumGoroutine()
	var buf bytes.Buffer
	fw, err := NewFrameWriter(&buf, FrameOptions{Level: zstd.SpeedFastest, FrameBytes: 2048, Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(textOf(2, 50_000)); err != nil {
		t.Fatal(err)
	}
	fw.Abort()
	fw.Abort()
	if _, ok, _ := parseFrameTable(buf.Bytes()); ok {
		t.Fatal("an aborted archive carries a frame table")
	}
	settled(t, before)
}

func validTable(t *testing.T) []byte {
	t.Helper()
	return framed(t, textOf(5, 20_000), 4096, 1)
}

func TestParseFrameTableRejectsWhatCannotBeRight(t *testing.T) {
	valid := validTable(t)
	spans, ok, err := parseFrameTable(valid)
	if err != nil || !ok || len(spans) != 5 {
		t.Fatalf("the valid archive: %d frames, ok %v, err %v", len(spans), ok, err)
	}
	n := len(spans)
	table := len(valid) - 8 - (8*n + tableTrailer) // where the skippable frame starts
	entry := func(i int) int { return table + 8 + 8*i }
	put := func(b []byte, at int, v uint32) { binary.LittleEndian.PutUint32(b[at:], v) }
	mutations := map[string]func(b []byte) []byte{
		"no frames":               func(b []byte) []byte { put(b, len(b)-tableTrailer, 0); return b },
		"more frames than fit":    func(b []byte) []byte { put(b, len(b)-tableTrailer, uint32(n+1)); return b },
		"far too many frames":     func(b []byte) []byte { put(b, len(b)-tableTrailer, maxFrames+1); return b },
		"wrong magic":             func(b []byte) []byte { put(b, table, 0x184D2A4F); return b },
		"wrong size":              func(b []byte) []byte { put(b, table+4, uint32(8*n+tableTrailer+1)); return b },
		"frame larger than data":  func(b []byte) []byte { put(b, entry(1), uint32(len(b))); return b },
		"frame of no bytes":       func(b []byte) []byte { put(b, entry(1), 0); return b },
		"frames cover less":       func(b []byte) []byte { put(b, entry(2), binary.LittleEndian.Uint32(b[entry(2):])-1); return b },
		"decoded size too large":  func(b []byte) []byte { put(b, entry(0)+4, maxFrameBytes+1); return b },
		"decoded size of nothing": func(b []byte) []byte { put(b, entry(0)+4, 0); return b },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			b := mutate(bytes.Clone(valid))
			if spans, ok, err := parseFrameTable(b); err == nil {
				t.Fatalf("accepted: %d frames, ok %v", len(spans), ok)
			}
			if _, _, err := openArchive(b, 1<<30); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("openArchive: %v, want ErrCorrupt", err)
			}
		})
	}
	// Without the tag it is a plain zstd stream, not a damaged table.
	for name, b := range map[string][]byte{"cut": valid[:len(valid)-1], "empty": nil, "short": []byte("SMF1"), "plain": validPlain(t)} {
		if spans, ok, err := parseFrameTable(b); ok || err != nil {
			t.Errorf("%s: %d frames, ok %v, err %v, want a plain stream", name, len(spans), ok, err)
		}
	}
}

func validPlain(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc, _ := zstd.NewWriter(&buf)
	if _, err := enc.Write(textOf(1, 10_000)); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func FuzzParseFrameTable(f *testing.F) {
	f.Add(framed(f, textOf(1, 5_000), 1024, 1))
	f.Add(framed(f, textOf(2, 100), 1024, 1))
	f.Add([]byte("SMF1"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		spans, ok, err := parseFrameTable(data)
		if err != nil && ok {
			t.Fatal("ok and an error")
		}
		if !ok {
			return
		}
		off := 0
		for i, s := range spans {
			if s.off != off || s.size < 1 || s.raw < 1 || s.raw > maxFrameBytes {
				t.Fatalf("frame %d: %+v after %d", i, s, off)
			}
			off += s.size
		}
		if off+8+8*len(spans)+tableTrailer != len(data) {
			t.Fatalf("the frames and the table cover %d of %d bytes", off+8+8*len(spans)+tableTrailer, len(data))
		}
	})
}

// A decoder that has never heard of the table must read the archive too, and
// the zstd command line tool is the one a person debugging an archive has.
func TestZstdCommandReadsAFramedArchive(t *testing.T) {
	path, err := exec.LookPath("zstd")
	if err != nil {
		t.Skip("the zstd command is not installed")
	}
	stream, _, _ := tarStream(t, bigEntries())
	archive := framed(t, stream, 64<<10, 2)
	file := filepath.Join(t.TempDir(), "bundle.tar.zst")
	if err := os.WriteFile(file, archive, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(path, "-dc", file).Output()
	if err != nil {
		t.Fatalf("zstd -dc: %v", err)
	}
	if !bytes.Equal(out, stream) {
		t.Fatalf("zstd -dc gives %d bytes, the tar stream has %d", len(out), len(stream))
	}
}

// ---------------------------------------------------------------------------
// extraction

func TestFramedArchiveGivesTheSameTreeAsOneFrame(t *testing.T) {
	entries := bigEntries()
	want := ""
	{
		m := buildArchive(t, entries)
		dir := t.TempDir()
		stats, err := extractArchive(context.Background(), archive, dir, &m)
		if err != nil {
			t.Fatal(err)
		}
		if stats.frames != 0 {
			t.Fatalf("a plain stream reports %d frames", stats.frames)
		}
		want = treeDigest(t, dir)
	}
	for _, workers := range []int{1, 2, 4, 9} {
		t.Run(fmt.Sprintf("%d workers", workers), func(t *testing.T) {
			withFrameWorkers(t, workers)
			before := runtime.NumGoroutine()
			m := buildFramedArchive(t, entries, 16<<10)
			dir := t.TempDir()
			stats, err := extractArchive(context.Background(), archive, dir, &m)
			if err != nil {
				t.Fatal(err)
			}
			if stats.frames < 20 {
				t.Fatalf("%d frames: the test does not cover many", stats.frames)
			}
			if got := treeDigest(t, dir); got != want {
				t.Fatal("the unpacked tree differs from the one of the single frame archive")
			}
			settled(t, before)
		})
	}
}

func TestFramedArchiveInstalls(t *testing.T) {
	m := buildFramedArchive(t, defaultEntries(), 1<<10)
	dir := t.TempDir()
	inst, err := Install(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !inst.Extracted {
		t.Fatal("nothing was unpacked")
	}
	if b, err := os.ReadFile(filepath.Join(inst.Dir, "locales", "en-US.pak")); err != nil || string(b) != "en" {
		t.Fatalf("locales/en-US.pak: %q, %v", b, err)
	}
	if _, err := Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got, err := Check(dir); err != nil || !got.Verified || got.Manifest.Version != m.Version {
		t.Fatalf("Check: %+v, %v", got, err)
	}
}

// The archive is checked before the first byte is written, whatever its
// structure is.
func TestCorruptArchivesWriteNothing(t *testing.T) {
	flip := func(b []byte, at int) []byte { b = bytes.Clone(b); b[at] ^= 0xff; return b }
	for name, build := range map[string]func(t *testing.T) Manifest{
		"one frame": func(t *testing.T) Manifest { return buildArchive(t, bigEntries()) },
		"frames":    func(t *testing.T) Manifest { return buildFramedArchive(t, bigEntries(), 16<<10) },
	} {
		t.Run(name, func(t *testing.T) {
			m := build(t)
			good := archive
			for where, bad := range map[string][]byte{
				"first byte": flip(good, 0),
				"middle":     flip(good, len(good)/2),
				"last byte":  flip(good, len(good)-1),
				"truncated":  good[:len(good)-5],
			} {
				before := runtime.NumGoroutine()
				dir := t.TempDir()
				_, err := extractArchive(context.Background(), bad, dir, &m)
				if !errors.Is(err, ErrCorrupt) {
					t.Fatalf("%s: %v, want ErrCorrupt", where, err)
				}
				if left, _ := os.ReadDir(dir); len(left) != 0 {
					t.Fatalf("%s: %d entries written before the checksum failed", where, len(left))
				}
				settled(t, before)
			}
		})
	}
}

// A table that does not match the frames is caught even when the checksum
// matches, which is what a packer with a bug would produce.
func TestFramedArchiveWhoseTableLies(t *testing.T) {
	stream, unpacked, files := tarStream(t, bigEntries())
	good := framed(t, stream, 16<<10, 2)
	spans, _, err := parseFrameTable(good)
	if err != nil {
		t.Fatal(err)
	}
	n := len(spans)
	if spans[0].size == spans[1].size {
		t.Fatal("the first two frames are of the same size, swapping them proves nothing")
	}
	tableAt := len(good) - 8 - (8*n + tableTrailer)
	rawOf := func(i int) int { return tableAt + 8 + 8*i + 4 }
	cases := map[string]struct {
		mutate func(b []byte)
		want   string
	}{
		"a frame holds less than the table says": {func(b []byte) { binary.LittleEndian.PutUint32(b[rawOf(3):], uint32(spans[3].raw+1)) }, "decodes to"},
		"a frame holds more than the table says": {func(b []byte) { binary.LittleEndian.PutUint32(b[rawOf(3):], uint32(spans[3].raw-1)) }, "decodes to"},
		"two frames swapped": {func(b []byte) {
			first, second := bytes.Clone(b[tableAt+8:tableAt+16]), bytes.Clone(b[tableAt+16:tableAt+24])
			copy(b[tableAt+8:], second)
			copy(b[tableAt+16:], first)
		}, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			before := runtime.NumGoroutine()
			bad := bytes.Clone(good)
			c.mutate(bad)
			m := embed(t, bad, unpacked, files) // the checksum matches the bad archive
			_, err := extractArchive(context.Background(), archive, t.TempDir(), &m)
			if err == nil {
				t.Fatal("the archive was unpacked")
			}
			if c.want != "" && !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%v, want it to mention %q", err, c.want)
			}
			settled(t, before)
		})
	}
}

func TestFramedArchiveIsBoundedByTheManifest(t *testing.T) {
	archive := framed(t, textOf(1, 100_000), 4096, 1)
	if _, _, err := openArchive(archive, 50_000); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("a stream larger than the limit: %v", err)
	}
	rd, _, err := openArchive(archive, 100_000)
	if err != nil {
		t.Fatal(err)
	}
	_ = readAll(t, rd)
}

func TestFramedArchiveStopsWhenCancelled(t *testing.T) {
	before := runtime.NumGoroutine()
	m := buildFramedArchive(t, bigEntries(), 8<<10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	if _, err := extractArchive(ctx, archive, dir, &m); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v, want context.Canceled", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("%d entries written for a cancelled unpack", len(left))
	}
	settled(t, before)
}

// Stopping in the middle must not leave workers behind either.
func TestFrameStreamCloseStopsTheWorkers(t *testing.T) {
	before := runtime.NumGoroutine()
	payload := textOf(9, 600_000)
	archive := framed(t, payload, 4096, 2)
	spans, _, err := parseFrameTable(archive)
	if err != nil {
		t.Fatal(err)
	}
	s := newFrameStream(archive, spans, 3)
	buf := make([]byte, 10_000)
	if _, err := io.ReadFull(s, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, payload[:len(buf)]) {
		t.Fatal("wrong data")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	settled(t, before)
}

// An error stays: a reader that carried on after a bad frame would hand a
// misaligned stream to the tar reader.
func TestFrameStreamErrorsAreSticky(t *testing.T) {
	archive := framed(t, textOf(4, 40_000), 4096, 1)
	spans, _, _ := parseFrameTable(archive)
	bad := bytes.Clone(archive)
	for i := range 20 { // ruin the third frame
		bad[spans[2].off+spans[2].size/2+i] ^= 0x5a
	}
	s := newFrameStream(bad, spans, 2)
	defer s.Close()
	if _, err := io.Copy(io.Discard, s); err == nil {
		t.Fatal("the damaged frame was read")
	}
	if n, err := s.Read(make([]byte, 10)); err == nil || n != 0 {
		t.Fatalf("a read after the error returned %d bytes and %v", n, err)
	}
}

// The default is a number the benchmarks and the documentation quote.
func TestDefaultFrameWorkers(t *testing.T) {
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)
	if n := frameWorkers(); n != 2 {
		t.Errorf("one CPU: %d workers, want 2", n)
	}
	runtime.GOMAXPROCS(64)
	if n := frameWorkers(); n != 4 {
		t.Errorf("64 CPUs: %d workers, want 4", n)
	}
}

// ---------------------------------------------------------------------------
// benchmark

// BenchmarkExtractArchive compares one frame, as the first releases wrote the
// archive, with independent frames on the same data. The data is text, which
// compresses well and decodes quicker than the browser does, so the numbers
// are only a way to see the shape; the figures in the documentation come from
// the real archive.
func BenchmarkExtractArchive(b *testing.B) {
	entries := make([]fakeEntry, 0, 9)
	entries = append(entries, fakeEntry{name: exeName(), mode: 0o755, body: string(textOf(1, 24<<20))})
	for i := range 8 {
		entries = append(entries, fakeEntry{name: fmt.Sprintf("locales/%d.pak", i), mode: 0o644, body: string(textOf(uint64(i+2), 2<<20))})
	}
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	var unpacked int64
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0)}); err != nil {
			b.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			b.Fatal(err)
		}
		unpacked += int64(len(e.body))
	}
	if err := tw.Close(); err != nil {
		b.Fatal(err)
	}
	var plain bytes.Buffer
	enc, _ := zstd.NewWriter(&plain, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithWindowSize(64<<20))
	_, _ = enc.Write(tarBuf.Bytes())
	_ = enc.Close()

	for name, data := range map[string][]byte{
		"one frame":     plain.Bytes(),
		"16 MiB frames": framed(b, tarBuf.Bytes(), DefaultFrameBytes, 2),
		"4 MiB frames":  framed(b, tarBuf.Bytes(), 4<<20, 2),
	} {
		sum := sha256.Sum256(data)
		m := &Manifest{ArchiveSHA: hex.EncodeToString(sum[:]), UnpackedSize: unpacked}
		b.Run(name, func(b *testing.B) {
			b.SetBytes(unpacked)
			for range b.N {
				dir, err := os.MkdirTemp(b.TempDir(), "unpack-")
				if err != nil {
					b.Fatal(err)
				}
				if _, err := extractArchive(context.Background(), data, dir, m); err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				_ = os.RemoveAll(dir)
				b.StartTimer()
			}
		})
	}
}
