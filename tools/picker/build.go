package main

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed js extension
var assets embed.FS

// The names of what is written.
const (
	bookmarkletFile = "bookmarklet.txt"
	readableFile    = "surfmonkey-picker.js"
	chromeZip       = "surfmonkey-picker-chrome.zip"
	firefoxZip      = "surfmonkey-picker-firefox.zip"
)

// geckoID identifies the extension to Firefox, which wants one.
const geckoID = "surfmonkey-picker@newfoundcodes.com"

func readAsset(name string) ([]byte, error) {
	return assets.ReadFile(name)
}

// scripts returns the two scripts that the bookmarklet and the extension
// share, in the order they load.
func scripts() (core, ui string, err error) {
	c, err := readAsset("js/core.js")
	if err != nil {
		return "", "", err
	}
	u, err := readAsset("js/ui.js")
	if err != nil {
		return "", "", err
	}
	return string(c), string(u), nil
}

// readableBookmarklet is the code of the bookmarklet with its comments: the
// scripts, then the call that starts the picker, in a function of their own
// so that nothing but the picker's own name is left in the page.
func readableBookmarklet() (string, error) {
	core, ui, err := scripts()
	if err != nil {
		return "", err
	}
	return wrap(core, ui), nil
}

func wrap(core, ui string) string {
	// void 0 last: a javascript: URL that ends in a value replaces the page
	// with it.
	return "(function () {\n" + core + "\n;\n" + ui + "\n;\nwindow.__surfmonkeyPicker.start();\n})();\nvoid 0;\n"
}

// bookmarkletSource is the code that goes into the URL: the readable one
// without comments, on one line. Nothing may depend on a line break for it to
// mean what it says, which the scripts keep to by ending every statement with
// a semicolon; the tests run this very text.
func bookmarkletSource() (string, error) {
	core, ui, err := scripts()
	if err != nil {
		return "", err
	}
	c, err := stripComments(core)
	if err != nil {
		return "", fmt.Errorf("core.js: %w", err)
	}
	u, err := stripComments(ui)
	if err != nil {
		return "", fmt.Errorf("ui.js: %w", err)
	}
	return oneLine(wrap(c, u)), nil
}

// oneLine joins the lines of a script with a space.
func oneLine(code string) string {
	var lines []string
	for _, l := range strings.Split(code, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, " ")
}

// bookmarkletURL turns the code into a javascript: URL. What a URL, an HTML
// attribute or a pasted link could trip over is percent-encoded: a space, a
// quote, a # (which would end the code, as the start of the fragment), a % (the
// browser decodes the rest before it runs it), < and >, the backslash, and
// anything that is not ASCII. The rest is left as it is, which keeps the URL
// small: Firefox does not keep a bookmark of more than 65,536 characters.
func bookmarkletURL(code string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.WriteString("javascript:")
	for i := 0; i < len(code); i++ {
		c := code[i]
		if c <= 0x20 || c >= 0x7f || strings.IndexByte(`"#%<>\`+"`", c) >= 0 {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// decodeBookmarklet is the reverse, for the tests and for anybody who wants
// to read what a bookmarklet holds.
func decodeBookmarklet(u string) (string, error) {
	rest, ok := strings.CutPrefix(u, "javascript:")
	if !ok {
		return "", errors.New("not a javascript: URL")
	}
	return url.PathUnescape(rest)
}

// ---------------------------------------------------------------------
// The extension.

// member is a member of a JSON object, in the order it was written in.
type member struct {
	key   string
	value json.RawMessage
}

func parseObject(data []byte) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var out []member
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, member{key: tok.(string), value: v})
	}
	return out, nil
}

func writeObject(ms []member) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(m.key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	var out bytes.Buffer
	if err := json.Indent(&out, b.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func setMember(ms []member, key string, value any) []member {
	raw, _ := json.Marshal(value)
	for i := range ms {
		if ms[i].key == key {
			ms[i].value = raw
			return ms
		}
	}
	return append(ms, member{key: key, value: raw})
}

func dropMember(ms []member, key string) []member {
	var out []member
	for _, m := range ms {
		if m.key != key {
			out = append(out, m)
		}
	}
	return out
}

var (
	versionPattern = regexp.MustCompile(`^v?(\d+(?:\.\d+){0,3})(?:[-+][0-9A-Za-z.+-]+)?$`)
)

// manifestVersion turns a release version (v1.2.3, 1.2.3-rc.1) into what a
// manifest takes: the number, which both browsers insist on being up to four
// integers, and the version as it was written, which they show.
func manifestVersion(v string) (number, name string, err error) {
	m := versionPattern.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return "", "", fmt.Errorf("%q is not a version: want 1.2.3, optionally with a - suffix", v)
	}
	for _, part := range strings.Split(m[1], ".") {
		n, err := strconv.Atoi(part)
		if err != nil || n > 65535 {
			return "", "", fmt.Errorf("%q: %s is not an integer below 65536", v, part)
		}
	}
	return m[1], strings.TrimPrefix(strings.TrimSpace(v), "v"), nil
}

// manifest returns the manifest.json of a browser's build. The one in the
// source is Chrome's (Edge and the other Chromium browsers read it too);
// Firefox wants its scripts listed instead of a service worker and an id, and
// it has no use for the Chrome version.
func manifest(browser, version string) ([]byte, error) {
	base, err := readAsset("extension/manifest.json")
	if err != nil {
		return nil, err
	}
	ms, err := parseObject(base)
	if err != nil {
		return nil, fmt.Errorf("manifest.json: %w", err)
	}
	if version != "" {
		number, name, err := manifestVersion(version)
		if err != nil {
			return nil, err
		}
		ms = setMember(ms, "version", number)
		// Chrome shows the version as it was written (1.2.0-rc.1) beside the
		// number; Firefox has no such name.
		if name != number && browser == "chrome" {
			ms = setMember(ms, "version_name", name)
		}
	}
	switch browser {
	case "chrome":
	case "firefox":
		ms = setMember(ms, "background", map[string]any{"scripts": []string{"background.js"}})
		ms = dropMember(ms, "minimum_chrome_version")
		// data_collection_permissions, which Firefox asks every new extension
		// to say, is read from 140 on the desktop and from 142 on Android.
		ms = setMember(ms, "browser_specific_settings", map[string]any{
			"gecko": map[string]any{
				"id":                          geckoID,
				"strict_min_version":          "140.0",
				"data_collection_permissions": map[string]any{"required": []string{"none"}},
			},
			"gecko_android": map[string]any{"strict_min_version": "142.0"},
		})
	default:
		return nil, fmt.Errorf("unknown browser %q", browser)
	}
	return writeObject(ms)
}

// extensionFiles are the files of an extension's build: the scripts it shares
// with the bookmarklet at its root, its own files, its icons and its manifest.
func extensionFiles(browser, version string) (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, name := range []string{"core.js", "ui.js"} {
		b, err := readAsset("js/" + name)
		if err != nil {
			return nil, err
		}
		files[name] = b
	}
	err := fs.WalkDir(assets, "extension", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, "extension/")
		if rel == "manifest.json" {
			return nil
		}
		b, err := readAsset(p)
		if err != nil {
			return err
		}
		files[rel] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	m, err := manifest(browser, version)
	if err != nil {
		return nil, err
	}
	files["manifest.json"] = m
	return files, nil
}

// zipFiles writes the files as an archive that is the same every time it is
// made from the same files: in name order, with one modification time.
func zipFiles(files map[string][]byte, modified time.Time) ([]byte, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		h := &zip.FileHeader{Name: n, Method: zip.Deflate, Modified: modified}
		h.SetMode(0o644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(files[n]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// built is what the command writes: the files of the output directory and the
// two extensions as trees of files.
type built struct {
	files map[string][]byte
	trees map[string]map[string][]byte
}

// build makes everything that the command writes.
func build(version string, modified time.Time) (*built, error) {
	code, err := bookmarkletSource()
	if err != nil {
		return nil, err
	}
	readable, err := readableBookmarklet()
	if err != nil {
		return nil, err
	}
	b := &built{
		files: map[string][]byte{
			bookmarkletFile: []byte(bookmarkletURL(code) + "\n"),
			readableFile:    []byte(readable),
		},
		trees: map[string]map[string][]byte{},
	}
	for _, e := range []struct{ browser, archive string }{{"chrome", chromeZip}, {"firefox", firefoxZip}} {
		files, err := extensionFiles(e.browser, version)
		if err != nil {
			return nil, err
		}
		data, err := zipFiles(files, modified)
		if err != nil {
			return nil, err
		}
		b.files[e.archive] = data
		b.trees[e.browser] = files
	}
	return b, nil
}
