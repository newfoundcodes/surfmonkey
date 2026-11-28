package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// maxExplained is how many lines of the build settings that differ are shown.
const maxExplained = 20

// explain says how the two binaries of a platform differ: in size, where the first byte is that differs and how many do, and in
// what the go command recorded about the build (go version -m), which is where a flag, a path or a time shows first.
func (a *app) explain(target string, dirs []string, env []string) string {
	var files [2]string
	for i, d := range dirs {
		files[i] = filepath.Join(d, filepath.FromSlash(binaryPath(target)))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s differs:\n", target)
	first, count, sizeA, sizeB, err := firstDifference(files[0], files[1])
	switch {
	case err != nil:
		fmt.Fprintf(&b, "  could not compare the files: %v\n", err)
	case sizeA != sizeB:
		fmt.Fprintf(&b, "  the sizes differ: %d and %d bytes; the first byte that differs is at offset %d\n", sizeA, sizeB, first)
	default:
		fmt.Fprintf(&b, "  %d of %d bytes differ; the first is at offset %d\n", count, sizeA, first)
	}
	if err == nil {
		// What the first difference is a part of: a date, a path, a hash, a number that counts.
		for i, name := range []string{"a", "b"} {
			if text, err := around(files[i], first); err == nil {
				fmt.Fprintf(&b, "  around it in %s: %s\n", name, text)
			}
		}
	}
	var infos [2][]string
	for i, f := range files {
		out, err := a.d.output(filepath.Dir(f), env, "go", "version", "-m", f)
		if err != nil {
			fmt.Fprintf(&b, "  go version -m failed for %s: %v\n", f, err)
			return b.String()
		}
		infos[i] = strings.Split(out, "\n")
	}
	shown := 0
	for _, side := range []struct {
		name        string
		mine, other []string
	}{{"a", infos[0], infos[1]}, {"b", infos[1], infos[0]}} {
		have := map[string]bool{}
		for _, l := range side.other {
			have[strings.TrimSpace(l)] = true
		}
		for _, l := range side.mine {
			if l = strings.TrimSpace(l); l != "" && !have[l] && !strings.HasPrefix(l, "/") {
				if shown == maxExplained {
					b.WriteString("  ...\n")
					return b.String()
				}
				fmt.Fprintf(&b, "  only in %s: %s\n", side.name, l)
				shown++
			}
		}
	}
	if shown == 0 {
		b.WriteString("  go version -m says the same of both: the build settings are not what differs\n")
	}
	return b.String()
}

// firstDifference reads two files side by side. It returns the offset of the first byte that differs (where the shorter ends, when
// one is the start of the other), how many bytes differ over the length that the files share, and the sizes.
func firstDifference(pathA, pathB string) (first, count, sizeA, sizeB int64, err error) {
	fa, err := os.Open(pathA)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	defer func() { _ = fa.Close() }()
	fb, err := os.Open(pathB)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	defer func() { _ = fb.Close() }()
	ia, err := fa.Stat()
	if err != nil {
		return 0, 0, 0, 0, err
	}
	ib, err := fb.Stat()
	if err != nil {
		return 0, 0, 0, 0, err
	}
	sizeA, sizeB = ia.Size(), ib.Size()
	shared := min(sizeA, sizeB)
	ra, rb := bufio.NewReaderSize(fa, 1<<16), bufio.NewReaderSize(fb, 1<<16)
	bufA, bufB := make([]byte, 1<<16), make([]byte, 1<<16)
	first = -1
	for offset := int64(0); offset < shared; {
		n := int(min(int64(len(bufA)), shared-offset))
		if _, err := io.ReadFull(ra, bufA[:n]); err != nil {
			return 0, 0, 0, 0, err
		}
		if _, err := io.ReadFull(rb, bufB[:n]); err != nil {
			return 0, 0, 0, 0, err
		}
		for i := 0; i < n; i++ {
			if bufA[i] != bufB[i] {
				if first < 0 {
					first = offset + int64(i)
				}
				count++
			}
		}
		offset += int64(n)
	}
	if first < 0 && sizeA != sizeB {
		first = shared
	}
	return max(first, 0), count, sizeA, sizeB, nil
}

// around returns the bytes of a file around an offset, with what is not printable as dots: enough to see what a difference is a
// part of (a date, a path).
func around(path string, offset int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 96)
	n, err := f.ReadAt(buf, max(offset-32, 0))
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	for i := range buf[:n] {
		if buf[i] < 0x20 || buf[i] > 0x7e {
			buf[i] = '.'
		}
	}
	return string(buf[:n]), nil
}
