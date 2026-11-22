package main

import (
	"archive/zip"
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/golden")

const (
	fixture    = "testdata/mini.json"
	goldenDir  = "testdata/golden"
	realSpec   = "../../docs/public/openapi.json"
	epochStamp = "2026-11-22T10:00:00.000Z"
)

var testOptions = options{BaseURL: defaultBaseURL, Date: fallbackModified}

// generate runs the exporter over a document into a fresh directory.
func generate(t *testing.T, spec string, zipOnly bool) string {
	t.Helper()
	out := t.TempDir()
	if err := run(io.Discard, spec, out, testOptions, zipOnly); err != nil {
		t.Fatal(err)
	}
	return out
}

// readTree returns every file below dir, by slash separated path.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func names(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// firstDiff says where two texts first differ.
func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return fmt.Sprintf("line %d:\n  got:  %s\n  want: %s", i+1, gl, wl)
		}
	}
	return "no difference"
}

// TestGolden pins the three formats for a small document that has one of each
// case the exporter handles. Run `go test ./tools/apicollections -update` after
// a change on purpose, and read the diff of testdata/golden before committing.
func TestGolden(t *testing.T) {
	out := generate(t, fixture, true)
	got := readTree(t, out)
	delete(got, brunoZip) // an archive: TestBrunoArchive reads it

	// The directory form is what -zip-only leaves out; build it for the comparison.
	full := readTree(t, generate(t, fixture, false))
	for name, content := range full {
		if strings.HasPrefix(name, brunoDir+"/") {
			got[name] = content
		}
	}

	if *update {
		if err := os.RemoveAll(goldenDir); err != nil {
			t.Fatal(err)
		}
		for name, content := range got {
			p := filepath.Join(goldenDir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}

	want := readTree(t, goldenDir)
	if g, w := names(got), names(want); strings.Join(g, "\n") != strings.Join(w, "\n") {
		t.Fatalf("the files differ from testdata/golden (run with -update if that is intended)\n got: %v\nwant: %v", g, w)
	}
	for _, name := range names(want) {
		if got[name] != want[name] {
			t.Errorf("%s differs from testdata/golden (run with -update if that is intended)\n%s", name, firstDiff(got[name], want[name]))
		}
	}
}

func TestOnlyTheArchiveWithZipOnly(t *testing.T) {
	files := readTree(t, generate(t, fixture, true))
	for name := range files {
		if strings.HasPrefix(name, brunoDir+"/") {
			t.Errorf("%s written although only the archive was asked for", name)
		}
	}
	if _, ok := files[brunoZip]; !ok {
		t.Errorf("%s was not written", brunoZip)
	}
}

// TestBrunoArchive checks the archive holds the directory exactly, in name
// order and with one modification time.
func TestBrunoArchive(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "")
	out := generate(t, fixture, false)
	dir := readTree(t, filepath.Join(out, brunoDir))

	r, err := zip.OpenReader(filepath.Join(out, brunoZip))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	var listed []string
	for _, f := range r.File {
		listed = append(listed, f.Name)
		rel, ok := strings.CutPrefix(f.Name, brunoDir+"/")
		if !ok {
			t.Errorf("%s is not below %s/", f.Name, brunoDir)
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != dir[rel] {
			t.Errorf("%s in the archive is not the file in the directory", rel)
		}
		if want := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC); !f.Modified.UTC().Equal(want) {
			t.Errorf("%s is dated %s, want %s", f.Name, f.Modified.UTC(), want)
		}
	}
	if !sort.StringsAreSorted(listed) {
		t.Errorf("the archive is not in name order: %v", listed)
	}
	if len(listed) != len(dir) {
		t.Errorf("the archive has %d files, the directory %d", len(listed), len(dir))
	}
}

// TestReproducible: the same document gives the same bytes, so a release's
// collections can be checked against the ones built from its tag.
func TestReproducible(t *testing.T) {
	for _, spec := range []string{fixture, realSpec} {
		a, b := generate(t, spec, false), generate(t, spec, false)
		ta, tb := readTree(t, a), readTree(t, b)
		if strings.Join(names(ta), "\n") != strings.Join(names(tb), "\n") {
			t.Fatalf("%s: two runs wrote different files", spec)
		}
		for name := range ta {
			if ta[name] != tb[name] {
				t.Errorf("%s: %s differs between two runs\n%s", spec, name, firstDiff(ta[name], tb[name]))
			}
		}
	}
}

func TestSourceDateEpoch(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1795341600") // 2026-11-22T10:00:00Z
	if got := exportDate(); got != epochStamp {
		t.Errorf("exportDate = %s, want %s", got, epochStamp)
	}
	if got := archiveTime(); !got.Equal(time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("archiveTime = %s", got)
	}

	t.Setenv("SOURCE_DATE_EPOCH", "not a number")
	if got := exportDate(); got != fallbackModified {
		t.Errorf("exportDate with a bad SOURCE_DATE_EPOCH = %s, want %s", got, fallbackModified)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "")
	if got := archiveTime(); !got.Equal(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("archiveTime without SOURCE_DATE_EPOCH = %s", got)
	}
}

func TestBaseURLOption(t *testing.T) {
	out := t.TempDir()
	o := options{BaseURL: "https://surf.example.org", Date: fallbackModified}
	if err := run(io.Discard, fixture, out, o, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{postmanFile, postmanEnvFile, insomniaFile} {
		b, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b, []byte("https://surf.example.org")) {
			t.Errorf("%s does not use the base URL", name)
		}
		if bytes.Contains(b, []byte("localhost:9876")) {
			t.Errorf("%s still holds the default base URL", name)
		}
	}
}

func TestVersionOption(t *testing.T) {
	out := t.TempDir()
	o := options{BaseURL: defaultBaseURL, Date: fallbackModified, Version: "9.9.9"}
	if err := run(io.Discard, fixture, out, o, false); err != nil {
		t.Fatal(err)
	}
	files := readTree(t, out)
	for _, name := range []string{postmanFile, insomniaFile, brunoDir + "/collection.bru"} {
		if !strings.Contains(files[name], "Mini API 9.9.9") {
			t.Errorf("%s does not carry the version", name)
		}
		if strings.Contains(files[name], "1.2.3") {
			t.Errorf("%s still has the version of the document", name)
		}
	}
	if !strings.Contains(files[postmanFile], `"version": "9.9.9"`) {
		t.Errorf("the Postman info has no version")
	}
}

func TestBadDocuments(t *testing.T) {
	cases := map[string]string{
		"not json":          `{"openapi": "3.1.0",`,
		"not a document":    `[]`,
		"swagger":           `{"swagger": "2.0", "info": {"title": "x", "version": "1"}, "paths": {}}`,
		"no title":          `{"openapi": "3.1.0", "info": {"version": "1"}, "paths": {}}`,
		"no paths":          `{"openapi": "3.1.0", "info": {"title": "x", "version": "1"}}`,
		"no operationId":    `{"openapi": "3.1.0", "info": {"title": "x", "version": "1"}, "paths": {"/a": {"get": {"summary": "A"}}}}`,
		"duplicate id":      `{"openapi": "3.1.0", "info": {"title": "x", "version": "1"}, "paths": {"/a": {"get": {"operationId": "a"}}, "/b": {"get": {"operationId": "a"}}}}`,
		"remote parameter":  `{"openapi": "3.1.0", "info": {"title": "x", "version": "1"}, "paths": {"/a": {"get": {"operationId": "a", "parameters": [{"$ref": "https://example.com/p.json"}]}}}}`,
		"missing component": `{"openapi": "3.1.0", "info": {"title": "x", "version": "1"}, "paths": {"/a": {"get": {"operationId": "a", "parameters": [{"$ref": "#/components/parameters/Nope"}]}}}}`,
		"trailing garbage":  `{"openapi": "3.1.0", "info": {"title": "x", "version": "1"}, "paths": {}} {}`,
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := loadDocument([]byte(doc)); err == nil {
				t.Error("loadDocument accepted it")
			}
		})
	}
}
