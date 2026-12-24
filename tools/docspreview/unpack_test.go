package main

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type entry struct {
	name string
	typ  byte
	body string
	link string
	size int64 // when it is not len(body)
}

func tarOf(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, e := range entries {
		if e.size != 0 {
			// A header that promises more than the file has: the tar is left as it is, because a writer will not finish it.
			if err := tw.WriteHeader(&tar.Header{Name: e.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: e.size}); err != nil {
				t.Fatal(err)
			}
			_, _ = io.WriteString(tw, e.body)
			return b.Bytes()
		}
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o777, Size: int64(len(e.body)), Linkname: e.link}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := io.WriteString(tw, e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestUnpacksASite(t *testing.T) {
	out := filepath.Join(t.TempDir(), "site")
	data := tarOf(t,
		entry{name: "./", typ: tar.TypeDir},
		entry{name: "./index.html", body: "<html>home</html>"},
		entry{name: "./api/", typ: tar.TypeDir},
		entry{name: "./api/overview/index.html", body: "<html>overview</html>"}, // its folder comes from the file
		entry{name: "assets/site.css", body: "body{}"},
	)
	files, total, err := unpack(bytes.NewReader(data), out, 1<<20, 100)
	if err != nil || files != 3 || total != int64(len("<html>home</html>")+len("<html>overview</html>")+len("body{}")) {
		t.Fatalf("%d files, %d bytes, %v", files, total, err)
	}
	for name, want := range map[string]string{"index.html": "<html>home</html>", "api/overview/index.html": "<html>overview</html>", "assets/site.css": "body{}"} {
		got, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	// What the tar said of permissions is not believed.
	info, err := os.Stat(filepath.Join(out, "index.html"))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o644) {
		t.Errorf("the mode of a file: %v, %v", info, err)
	}

	// An empty folder that exists is fine to unpack into.
	empty := t.TempDir()
	if _, _, err := unpack(bytes.NewReader(data), empty, 1<<20, 100); err != nil {
		t.Errorf("an empty folder: %v", err)
	}
}

func TestWhatAnArchiveIsNotAllowedToDo(t *testing.T) {
	site := entry{name: "index.html", body: "<html></html>"}
	for name, c := range map[string]struct {
		entries []entry
		want    string
	}{
		"a name that goes up":            {[]entry{site, {name: "../evil.html", body: "x"}}, "not inside the site"},
		"a name that goes up, deeper":    {[]entry{site, {name: "a/../../evil.html", body: "x"}}, "not inside the site"},
		"an absolute name":               {[]entry{site, {name: "/etc/cron.d/evil", body: "x"}}, "not inside the site"},
		"a symbolic link":                {[]entry{site, {name: "link", typ: tar.TypeSymlink, link: "/etc"}}, "neither a file nor a folder"},
		"a hard link":                    {[]entry{site, {name: "link", typ: tar.TypeLink, link: "index.html"}}, "neither a file nor a folder"},
		"a device":                       {[]entry{site, {name: "null", typ: tar.TypeChar}}, "neither a file nor a folder"},
		"a pipe":                         {[]entry{site, {name: "pipe", typ: tar.TypeFifo}}, "neither a file nor a folder"},
		"a file that is there twice":     {[]entry{site, {name: "a.html", body: "1"}, {name: "a.html", body: "2"}}, "exists"},
		"a file inside a file":           {[]entry{site, {name: "a", body: "1"}, {name: "a/b", body: "2"}}, "a/b: mkdir"},
		"more bytes than there is room":  {[]entry{site, {name: "big.bin", body: strings.Repeat("x", 200)}}, "more than 100 bytes"},
		"a size that is not true":        {[]entry{site, {name: "liar.bin", body: "x", size: 1 << 40}}, "more than 100 bytes"},
		"more files than there is room":  {[]entry{site, {name: "1", body: "x"}, {name: "2", body: "x"}, {name: "3", body: "x"}}, "more than 3 files"},
		"no index.html":                  {[]entry{{name: "other.html", body: "x"}}, "no index.html"},
		"an index.html that is a folder": {[]entry{{name: "index.html", typ: tar.TypeDir}}, "no index.html"},
	} {
		out := filepath.Join(t.TempDir(), "site")
		_, _, err := unpack(bytes.NewReader(tarOf(t, c.entries...)), out, 100, 3)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error with %q", name, err, c.want)
		}
	}
}

func TestNothingIsWrittenOutsideTheSite(t *testing.T) {
	parent := t.TempDir()
	out := filepath.Join(parent, "site")
	_, _, err := unpack(bytes.NewReader(tarOf(t,
		entry{name: "index.html", body: "x"},
		entry{name: "../escaped.txt", body: "x"},
	)), out, 1<<20, 100)
	if err == nil {
		t.Fatal("a name that goes up was accepted")
	}
	if _, err := os.Stat(filepath.Join(parent, "escaped.txt")); err == nil {
		t.Error("a file was written outside the site")
	}

	// A link that was already in the folder does not lead out of it either.
	elsewhere := t.TempDir()
	linked := filepath.Join(parent, "linked")
	if err := os.MkdirAll(linked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(linked, "out")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	_, _, err = unpack(bytes.NewReader(tarOf(t, entry{name: "index.html", body: "x"})), linked, 1<<20, 100)
	if err == nil || !strings.Contains(err.Error(), "is not empty") {
		t.Errorf("a folder with something in it: %v", err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("something was written through a link: %v", entries)
	}
}

func TestUnpackingThatFails(t *testing.T) {
	out := filepath.Join(t.TempDir(), "site")
	if _, _, err := unpack(strings.NewReader("this is not a tar archive at all, not even close to one"), out, 100, 10); err == nil || !strings.Contains(err.Error(), "not a tar") {
		t.Errorf("a file that is not a tar: %v", err)
	}
	truncated := tarOf(t, entry{name: "index.html", body: strings.Repeat("x", 600)})
	if _, _, err := unpack(bytes.NewReader(truncated[:700]), filepath.Join(t.TempDir(), "site"), 1<<20, 10); err == nil {
		t.Error("a tar that stops in the middle of a file was accepted")
	}
	// The place cannot be made: its parent is a file.
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := unpack(bytes.NewReader(tarOf(t, entry{name: "index.html", body: "x"})), filepath.Join(parent, "site"), 1<<20, 10); err == nil {
		t.Error("a place that cannot be made was accepted")
	}
	// A global header of the tar (git archive writes one) is no entry.
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": "abc"}})
	_ = tw.WriteHeader(&tar.Header{Name: "index.html", Size: 1, Mode: 0o644, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	if files, _, err := unpack(&b, filepath.Join(t.TempDir(), "site"), 1<<20, 10); err != nil || files != 1 {
		t.Errorf("a tar with a global header: %d files, %v", files, err)
	}
}

func TestTheUnpackCommand(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "artifact.tar")
	if err := os.WriteFile(archive, tarOf(t, entry{name: "./index.html", body: "hello"}), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := cmdUnpack([]string{"-tar", archive, "-out", filepath.Join(dir, "site")}, &stdout, &stderr); err != nil || stdout.String() != "unpacked 1 files, 5 bytes\n" {
		t.Errorf("%v, %q", err, stdout.String())
	}
	for name, args := range map[string][]string{
		"no arguments":       nil,
		"no folder":          {"-tar", archive},
		"no archive":         {"-tar", filepath.Join(dir, "none.tar"), "-out", filepath.Join(dir, "site2")},
		"a limit too low":    {"-tar", archive, "-out", filepath.Join(dir, "site3"), "-max-bytes", "2"},
		"a folder in use":    {"-tar", archive, "-out", filepath.Join(dir, "site")},
		"a flag that is not": {"-nope"},
	} {
		if err := cmdUnpack(args, &stdout, &stderr); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
