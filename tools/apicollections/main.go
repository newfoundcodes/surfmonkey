// Command apicollections turns Surfmonkey's OpenAPI document into collections
// for the API clients people reach for first: a Postman collection and
// environment, an Insomnia export and a Bruno collection.
//
//	go run ./tools/apicollections -spec docs/public/openapi.json -out dist/collections
//
// The collections are made from the document, never edited by hand, so they
// list every operation the server has and CI can rebuild them on every change
// (the Collections workflow does, and a release attaches the result). Each
// request carries the example body of the document where it has one and
// otherwise a body made from the schema's required properties and examples.
// Requests use {{baseUrl}}, {{apiKey}} and the identifiers a session needs as
// variables, and the ones that create a session or a page store its identifier
// for the requests after them (Postman and Bruno; Insomnia has no scripts).
//
// The output is deterministic: the same document gives the same bytes, so a
// release's collections can be compared with the ones built from its tag.
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// options are the settings the writers share.
type options struct {
	BaseURL string
	Date    string
	// Version replaces the version of the document when it is not empty. The
	// committed document says 0.0.0-dev; a release's collections say the release.
	Version string
}

const (
	postmanFile      = "surfmonkey.postman_collection.json"
	postmanEnvFile   = "surfmonkey.postman_environment.json"
	insomniaFile     = "surfmonkey.insomnia.json"
	brunoDir         = "surfmonkey-bruno"
	brunoZip         = "surfmonkey-bruno.zip"
	defaultBaseURL   = "http://localhost:9876"
	fallbackModified = "1970-01-01T00:00:00.000Z"
)

func main() {
	spec := flag.String("spec", "docs/public/openapi.json", "the OpenAPI document")
	out := flag.String("out", "", "directory to write the collections to")
	base := flag.String("base-url", defaultBaseURL, "the default value of the baseUrl variable")
	version := flag.String("version", "", "the version to put on the collections (default: the document's)")
	zipOnly := flag.Bool("zip-only", false, "write the Bruno collection as an archive only, not as a directory")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "usage: apicollections -spec openapi.json -out dir [-base-url URL] [-version X.Y.Z] [-zip-only]")
		os.Exit(2)
	}
	if err := run(os.Stdout, *spec, *out, options{BaseURL: *base, Date: exportDate(), Version: *version}, *zipOnly); err != nil {
		fmt.Fprintln(os.Stderr, "apicollections:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, specPath, out string, o options, zipOnly bool) error {
	data, err := os.ReadFile(specPath)
	if err != nil {
		return err
	}
	doc, err := loadDocument(data)
	if err != nil {
		return err
	}
	if o.Version != "" {
		doc.Version = o.Version
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}

	col, env := postman(doc, o)
	if err := writeJSON(filepath.Join(out, postmanFile), col); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(out, postmanEnvFile), env); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(out, insomniaFile), insomnia(doc, o)); err != nil {
		return err
	}

	files := bruno(doc, o)
	if err := writeZip(filepath.Join(out, brunoZip), brunoDir, files); err != nil {
		return err
	}
	if !zipOnly {
		for _, name := range sortedKeys(files) {
			p := filepath.Join(out, brunoDir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(files[name]), 0o644); err != nil {
				return err
			}
		}
	}
	folders := map[string]bool{}
	for _, op := range doc.Ops {
		folders[op.Tag] = true
	}
	fmt.Fprintf(w, "%s %s: %d requests in %d folders\n", doc.Title, doc.Version, len(doc.Ops), len(folders))
	fmt.Fprintln(w, "  Postman  ", filepath.Join(out, postmanFile), "and", postmanEnvFile)
	fmt.Fprintln(w, "  Insomnia ", filepath.Join(out, insomniaFile))
	fmt.Fprintln(w, "  Bruno    ", filepath.Join(out, brunoZip))
	return nil
}

func writeJSON(path string, v any) error {
	s, err := pretty(v, "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(s+"\n"), 0o644)
}

// writeZip writes files below root in a zip archive, in name order and with
// one modification time, so the archive is the same on every run.
func writeZip(path, root string, files map[string]string) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	zw := zip.NewWriter(f)
	mod := archiveTime()
	for _, name := range sortedKeys(files) {
		h := &zip.FileHeader{Name: root + "/" + name, Method: zip.Deflate, Modified: mod}
		h.SetMode(0o644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(files[name])); err != nil {
			return err
		}
	}
	return zw.Close()
}

// archiveTime is SOURCE_DATE_EPOCH, as reproducible builds ask, or the start of
// the zip epoch.
func archiveTime() time.Time {
	if t, ok := sourceDate(); ok {
		return t
	}
	return time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
}

func exportDate() string {
	if t, ok := sourceDate(); ok {
		return t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return fallbackModified
}

func sourceDate() (time.Time, bool) {
	s := os.Getenv("SOURCE_DATE_EPOCH")
	if s == "" {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(n, 0).UTC(), true
}

// shortID is a stable 32 digit identifier for a name. Nothing here is a secret:
// the identifiers only have to be the same on every run and different from
// each other.
func shortID(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])[:32]
}

// uuidFor is a stable UUID (version 8, the one for names a project makes up
// itself) for a name.
func uuidFor(name string) string {
	sum := sha256.Sum256([]byte(name))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
