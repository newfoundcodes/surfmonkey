package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestStripComments(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"a line comment", "x = 1; // one\ny = 2;", "x = 1;\ny = 2;"},
		{"a comment on its own line", "// about x\nx = 1;", "x = 1;"},
		{"a block comment", "/* about x */\nx = 1;", "x = 1;"},
		{"a block comment of several lines", "/*\n * about x\n */\nx = 1;", "x = 1;"},
		{"a block comment between two tokens keeps them apart", "a/**/b", "a b"},
		{"slashes in a string", `s = "http://x"; // c`, `s = "http://x";`},
		{"the start of a comment in a string", `s = "/* not a comment */"; // real`, `s = "/* not a comment */";`},
		{"a quote that is escaped", `s = "a \" // b"; // c`, `s = "a \" // b";`},
		{"single quotes", `s = 'it\'s // here'; // c`, `s = 'it\'s // here';`},
		{"slashes in a regular expression", `r = /\/\//.test(s); // c`, `r = /\/\//.test(s);`},
		{"a slash in the class of a regular expression", `r = /[/]x/.test(s); // c`, `r = /[/]x/.test(s);`},
		{"a quote in a regular expression", `r = /"/g; // c`, `r = /"/g;`},
		{"a regular expression after return", "return /x\\//.test(y); // c", `return /x\//.test(y);`},
		{"a division", "a = b / c; // d", "a = b / c;"},
		{"two divisions", "a = b / c / d; // e", "a = b / c / d;"},
		{"a division after a bracket", "x = (a + b) / 2; // half", "x = (a + b) / 2;"},
		{"a division after an index", "x = a[0] / 2; // half", "x = a[0] / 2;"},
		{"a division after a postfix operator", "x = i++ / 2; y = j-- / 3; // c", "x = i++ / 2; y = j-- / 3;"},
		{"indentation and empty lines go", "function f() {\n\n    return 1;\n\n}\n", "function f() {\nreturn 1;\n}"},
		{"a comment at the very end", "x = 1; // no newline", "x = 1;"},
		{"nothing to do", "x = 1;", "x = 1;"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := stripComments(c.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("stripComments(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestStripCommentsRefuses(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"a template literal", "x = `a`;", "template literals"},
		{"a string that does not end", "x = 1;\ny = \"abc;", "line 2: a string that does not end"},
		{"a string that goes on to the next line", "x = \"abc\\\ndef\";", "continues on the next line"},
		{"a regular expression that does not end", "x = 1;\ny = /abc;", "line 2: a regular expression that does not end"},
		{"a comment that does not end", "x = 1; /* abc", "a comment that does not end"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := stripComments(c.in)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("stripComments(%q) = %q, %v; want an error with %q", c.in, got, err, c.want)
			}
		})
	}
}

// The scripts are written so that the bookmarklet can be made of them; these
// are the rules that make it so, kept by the tests and not by luck.
func TestScriptsAreWrittenForABookmarklet(t *testing.T) {
	for _, name := range []string{"js/core.js", "js/ui.js", "extension/content.js", "extension/background.js", "extension/options.js"} {
		src, err := readAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, b := range src {
			if b >= 0x80 {
				t.Errorf("%s: byte %d is not ASCII", name, i)
				break
			}
		}
	}
	for _, name := range []string{"js/core.js", "js/ui.js"} {
		src, err := readAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		stripped, err := stripComments(string(src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		code := blankStrings(stripped)
		for _, rule := range []struct{ pattern, why string }{
			{`=>`, "an arrow function"},
			{`\b(let|const)\b`, "ES2015 declarations"},
			{`\.\.\.`, "spread syntax"},
			{`\\u[0-9a-fA-F]{4}`, "a \\u escape, which the Write tool and some bookmark managers would change"},
		} {
			if m := regexp.MustCompile(rule.pattern).FindString(code); m != "" {
				t.Errorf("%s: %s (%q)", name, rule.why, m)
			}
		}
		// A statement that ends with a line break would not, once the lines
		// are joined. The tests that run the bookmarklet are what finds those
		// out; this finds the usual one early: a line that starts with ( or [
		// continues the one before it when the lines are joined, unless that
		// one ends in something that is not finished.
		lines := strings.Split(stripped, "\n")
		for n := 1; n < len(lines); n++ {
			if !strings.HasPrefix(lines[n], "(") && !strings.HasPrefix(lines[n], "[") {
				continue
			}
			open := false
			for _, end := range []string{";", "{", "}", ",", "(", "[", "?", ":", "||", "&&", "+", "="} {
				if strings.HasSuffix(lines[n-1], end) {
					open = true
					break
				}
			}
			if !open {
				t.Errorf("%s: %q follows %q, and would continue it", name, lines[n], lines[n-1])
			}
		}
	}
}

// blankStrings replaces what is inside the strings of a script with spaces, so
// that a rule can look at its code and not at its words.
func blankStrings(src string) string {
	out := []byte(src)
	for i := 0; i < len(src); i++ {
		if src[i] != '"' && src[i] != '\'' {
			continue
		}
		end, err := scanString(src, i)
		if err != nil {
			return src
		}
		for j := i + 1; j < end-1; j++ {
			out[j] = ' '
		}
		i = end - 1
	}
	return string(out)
}

func TestBookmarklet(t *testing.T) {
	code, err := bookmarkletSource()
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(code, "\n\r") {
		t.Error("the code of the bookmarklet is not on one line")
	}
	if !strings.HasSuffix(code, "void 0;") {
		t.Errorf("a javascript: URL that ends in a value replaces the page with it; the code ends %q", code[len(code)-40:])
	}
	if !strings.HasSuffix(strings.TrimSuffix(code, " void 0;"), "window.__surfmonkeyPicker.start(); })();") {
		t.Errorf("the code does not start the picker last: %q", code[len(code)-100:])
	}
	if strings.Contains(code, "/*") {
		t.Error("a comment is left in the bookmarklet")
	}
	href := bookmarkletURL(code)
	if !strings.HasPrefix(href, "javascript:") {
		t.Fatalf("not a javascript: URL: %.40s", href)
	}
	rest := strings.TrimPrefix(href, "javascript:")
	if strings.ContainsAny(rest, " \"#<>\\`\t\n\r") {
		t.Errorf("the URL has a character that a link or a bookmark would mangle: %q", strings.Map(func(r rune) rune {
			if strings.ContainsRune(" \"#<>\\`\t\n\r", r) {
				return r
			}
			return -1
		}, rest))
	}
	// Every % starts an escape, so that nothing is decoded into something else.
	if bad := regexp.MustCompile(`%([^0-9A-F]|.[^0-9A-F])`).FindString(rest); bad != "" {
		t.Errorf("a percent sign that does not start an escape: %q", bad)
	}
	back, err := decodeBookmarklet(href)
	if err != nil || back != code {
		t.Errorf("the URL does not decode to the code it was made of (%v)", err)
	}
	if _, err := url.Parse(href); err != nil {
		t.Errorf("the URL does not parse: %v", err)
	}
	if _, err := decodeBookmarklet("https://example.com/"); err == nil {
		t.Error("decodeBookmarklet accepted a URL that is not a javascript: URL")
	}
	// Firefox keeps no bookmark of more than 65,536 characters. The picker has
	// to leave room, or it stops being something to bookmark.
	const budget = 60000
	if len(href) > budget {
		t.Errorf("the bookmarklet is %d characters; Firefox stops at 65,536 and the budget is %d: make the scripts smaller", len(href), budget)
	}
}

func TestBookmarkletURLEscapes(t *testing.T) {
	got := bookmarkletURL("a = \"b\" + '#' ; 100 % 7 < 8 > 1 \\ `")
	want := "javascript:a%20=%20%22b%22%20+%20'%23'%20;%20100%20%25%207%20%3C%208%20%3E%201%20%5C%20%60"
	if got != want {
		t.Errorf("bookmarkletURL = %s\nwant %s", got, want)
	}
	if got := bookmarkletURL("café"); got != "javascript:caf%C3%A9" {
		t.Errorf("bookmarkletURL(non-ASCII) = %s", got)
	}
	back, err := decodeBookmarklet(want)
	if err != nil || back != "a = \"b\" + '#' ; 100 % 7 < 8 > 1 \\ `" {
		t.Errorf("decodeBookmarklet = %q, %v", back, err)
	}
}

func TestReadableBookmarkletKeepsItsComments(t *testing.T) {
	code, err := readableBookmarklet()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(code, "Surfmonkey element picker") || !strings.HasSuffix(code, "void 0;\n") {
		t.Errorf("the readable bookmarklet does not read as the scripts do, or does not end the way a bookmarklet must")
	}
}

func TestManifestVersion(t *testing.T) {
	good := []struct{ in, number, name string }{
		{"1.2.3", "1.2.3", "1.2.3"},
		{"v1.2.3", "1.2.3", "1.2.3"},
		{"v1.2.3-rc.1", "1.2.3", "1.2.3-rc.1"},
		{"1.2", "1.2", "1.2"},
		{"2.0.0+build5", "2.0.0", "2.0.0+build5"},
		{"65535.0.0", "65535.0.0", "65535.0.0"},
	}
	for _, c := range good {
		number, name, err := manifestVersion(c.in)
		if err != nil || number != c.number || name != c.name {
			t.Errorf("manifestVersion(%q) = %q, %q, %v; want %q, %q", c.in, number, name, err, c.number, c.name)
		}
	}
	for _, in := range []string{"", "abc", "1.2.3.4.5", "65536.0.0", "1..2", "v", "1.2.3-", " "} {
		if number, _, err := manifestVersion(in); err == nil {
			t.Errorf("manifestVersion(%q) = %q, want an error", in, number)
		}
	}
}

// manifestOf builds and decodes the manifest of a browser's build.
func manifestOf(t *testing.T, browser, version string) map[string]any {
	t.Helper()
	data, err := manifest(browser, version)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s: %v\n%s", browser, err, data)
	}
	return m
}

func TestManifests(t *testing.T) {
	chrome := manifestOf(t, "chrome", "")
	firefox := manifestOf(t, "firefox", "")

	if chrome["manifest_version"] != float64(3) || firefox["manifest_version"] != float64(3) {
		t.Error("both are Manifest V3")
	}
	if bg, _ := chrome["background"].(map[string]any); bg["service_worker"] != "background.js" || bg["scripts"] != nil {
		t.Errorf("chrome background = %v", chrome["background"])
	}
	if bg, _ := firefox["background"].(map[string]any); bg["service_worker"] != nil || !sameJSON(bg["scripts"], []any{"background.js"}) {
		t.Errorf("firefox background = %v", firefox["background"])
	}
	if chrome["minimum_chrome_version"] == nil || firefox["minimum_chrome_version"] != nil {
		t.Error("the Chrome version is for Chrome")
	}
	gecko, _ := firefox["browser_specific_settings"].(map[string]any)["gecko"].(map[string]any)
	if gecko["id"] != geckoID || gecko["strict_min_version"] == nil {
		t.Errorf("firefox gecko settings = %v", gecko)
	}
	if chrome["browser_specific_settings"] != nil {
		t.Error("the Firefox settings are for Firefox")
	}
	// The permissions are the same: what the extension may do does not depend
	// on the browser.
	for _, key := range []string{"permissions", "optional_host_permissions", "action", "options_ui", "icons", "name", "description", "homepage_url"} {
		if !sameJSON(chrome[key], firefox[key]) {
			t.Errorf("%s differs: chrome %v, firefox %v", key, chrome[key], firefox[key])
		}
	}
	// Reaching a page is by the click on the button (activeTab) and reaching
	// the server is something the person grants from the options; there is
	// no permission for every site at install.
	if chrome["host_permissions"] != nil || chrome["content_scripts"] != nil {
		t.Error("the extension asks for the pages that it never reads, or runs in all of them")
	}
	if perms, _ := chrome["permissions"].([]any); !sameJSON(perms, []any{"activeTab", "scripting", "storage"}) {
		t.Errorf("permissions = %v", perms)
	}
	if !strings.HasPrefix(chrome["homepage_url"].(string), "https://surfmonkey.newfoundcodes.com/") {
		t.Errorf("homepage_url = %v", chrome["homepage_url"])
	}
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func TestManifestVersions(t *testing.T) {
	chrome := manifestOf(t, "chrome", "v1.4.0-rc.2")
	if chrome["version"] != "1.4.0" || chrome["version_name"] != "1.4.0-rc.2" {
		t.Errorf("chrome version = %v, %v", chrome["version"], chrome["version_name"])
	}
	firefox := manifestOf(t, "firefox", "v1.4.0-rc.2")
	if firefox["version"] != "1.4.0" || firefox["version_name"] != nil {
		t.Errorf("firefox version = %v, %v", firefox["version"], firefox["version_name"])
	}
	// A release is a number and nothing more.
	if m := manifestOf(t, "chrome", "2.0.1"); m["version"] != "2.0.1" || m["version_name"] != nil {
		t.Errorf("version = %v, %v", m["version"], m["version_name"])
	}
	// Without a version, the one the source has.
	if m := manifestOf(t, "chrome", ""); m["version"] != "1.0.0" {
		t.Errorf("version = %v", m["version"])
	}
	if _, err := manifest("chrome", "banana"); err == nil {
		t.Error("manifest accepted a version that is not one")
	}
	if _, err := manifest("opera", ""); err == nil {
		t.Error("manifest made one for a browser it does not know")
	}
}

// The manifest keeps its members in the order of the source, so that a diff of
// two builds shows what changed and not a reshuffle.
func TestManifestKeepsTheOrderOfTheSource(t *testing.T) {
	data, err := manifest("chrome", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	base, err := readAsset("extension/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	keys := func(raw []byte) []string {
		ms, err := parseObject(raw)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(ms))
		for _, m := range ms {
			out = append(out, m.key)
		}
		return out
	}
	if got, want := keys(data), keys(base); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("members = %v, source = %v", got, want)
	}
	if !bytes.HasSuffix(data, []byte("}\n")) {
		t.Error("the manifest does not end with a newline")
	}
}

func TestParseObject(t *testing.T) {
	if _, err := parseObject([]byte(`[1]`)); err == nil {
		t.Error("an array is not an object")
	}
	if _, err := parseObject([]byte(`{"a":`)); err == nil {
		t.Error("a truncated object was accepted")
	}
	ms, err := parseObject([]byte(`{"b": 1, "a": {"x": [1, 2]}}`))
	if err != nil || len(ms) != 2 || ms[0].key != "b" || ms[1].key != "a" {
		t.Fatalf("members = %v, %v", ms, err)
	}
	ms = setMember(ms, "b", 2)
	ms = setMember(ms, "c", "new")
	ms = dropMember(ms, "a")
	out, err := writeObject(ms)
	if err != nil || strings.Join(strings.Fields(string(out)), "") != `{"b":2,"c":"new"}` {
		t.Errorf("writeObject = %s, %v", out, err)
	}
}

// Everything the extension names is in the archive: an extension that points
// at a file it does not have fails when somebody installs it, not here.
func TestExtensionsAreComplete(t *testing.T) {
	for _, browser := range []string{"chrome", "firefox"} {
		t.Run(browser, func(t *testing.T) {
			files, err := extensionFiles(browser, "")
			if err != nil {
				t.Fatal(err)
			}
			names := make([]string, 0, len(files))
			for n := range files {
				names = append(names, n)
			}
			sort.Strings(names)
			want := []string{"background.js", "content.js", "core.js", "icons/128.png", "icons/16.png", "icons/32.png", "icons/48.png", "manifest.json", "options.html", "options.js", "ui.js"}
			if strings.Join(names, ",") != strings.Join(want, ",") {
				t.Fatalf("files = %v\nwant    %v", names, want)
			}
			var m map[string]any
			if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
				t.Fatal(err)
			}
			refs := []string{}
			for _, v := range m["icons"].(map[string]any) {
				refs = append(refs, v.(string))
			}
			for _, v := range m["action"].(map[string]any)["default_icon"].(map[string]any) {
				refs = append(refs, v.(string))
			}
			refs = append(refs, m["options_ui"].(map[string]any)["page"].(string))
			bg := m["background"].(map[string]any)
			if sw, ok := bg["service_worker"].(string); ok {
				refs = append(refs, sw)
			}
			refs = append(refs, asStrings(bg["scripts"])...)
			// What the background script puts into a page, and what the
			// options page loads.
			inject := regexp.MustCompile(`files:\s*\[([^\]]*)\]`).FindSubmatch(files["background.js"])
			if inject == nil {
				t.Fatal("background.js does not say which files it puts into a page")
			}
			for _, q := range regexp.MustCompile(`"([^"]+)"`).FindAllSubmatch(inject[1], -1) {
				refs = append(refs, string(q[1]))
			}
			for _, q := range regexp.MustCompile(`<script src="([^"]+)"`).FindAllSubmatch(files["options.html"], -1) {
				refs = append(refs, string(q[1]))
			}
			if len(refs) < 12 {
				t.Fatalf("found only %d references: %v", len(refs), refs)
			}
			for _, r := range refs {
				if _, ok := files[r]; !ok {
					t.Errorf("%s is named but is not in the archive", r)
				}
			}
			// The scripts of the bookmarklet are the ones of the extension.
			for _, n := range []string{"core.js", "ui.js"} {
				src, _ := readAsset("js/" + n)
				if !bytes.Equal(files[n], src) {
					t.Errorf("%s of the extension is not the one of the bookmarklet", n)
				}
			}
			// The icons are PNG files of the sizes they are named for.
			for _, size := range []string{"16", "32", "48", "128"} {
				b := files["icons/"+size+".png"]
				if len(b) < 8 || string(b[1:4]) != "PNG" {
					t.Errorf("icons/%s.png is not a PNG file", size)
				}
			}
		})
	}
}

func asStrings(v any) []string {
	var out []string
	if list, ok := v.([]any); ok {
		for _, e := range list {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func readZip(t *testing.T, data []byte) (names []string, files map[string][]byte, headers map[string]*zip.FileHeader) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files = map[string][]byte{}
	headers = map[string]*zip.FileHeader{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, f.Name)
		files[f.Name] = b
		headers[f.Name] = &f.FileHeader
	}
	return names, files, headers
}

func TestArchivesAreTheSameEveryTime(t *testing.T) {
	when := time.Date(2026, 11, 23, 1, 2, 4, 0, time.UTC)
	a, err := build("1.2.3", when)
	if err != nil {
		t.Fatal(err)
	}
	b, err := build("1.2.3", when)
	if err != nil {
		t.Fatal(err)
	}
	for name := range a.files {
		if !bytes.Equal(a.files[name], b.files[name]) {
			t.Errorf("%s is not the same when it is made again", name)
		}
	}
	for _, name := range []string{chromeZip, firefoxZip} {
		names, files, headers := readZip(t, a.files[name])
		if !sort.StringsAreSorted(names) {
			t.Errorf("%s: entries are not in order: %v", name, names)
		}
		for _, n := range names {
			if !headers[n].Modified.Equal(when) {
				t.Errorf("%s: %s is dated %v, want %v", name, n, headers[n].Modified, when)
			}
			if headers[n].Mode().Perm() != 0o644 {
				t.Errorf("%s: %s has mode %v", name, n, headers[n].Mode())
			}
			if strings.HasPrefix(n, "/") || strings.Contains(n, "..") || strings.Contains(n, "\\") {
				t.Errorf("%s: %q is not a plain relative name", name, n)
			}
		}
		if len(files["manifest.json"]) == 0 {
			t.Errorf("%s has no manifest", name)
		}
	}
	// A different day makes a different archive and nothing else changes.
	c, err := build("1.2.3", when.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a.files[chromeZip], c.files[chromeZip]) {
		t.Error("the date of the entries is not the one that was given")
	}
	if !bytes.Equal(a.files[bookmarkletFile], c.files[bookmarkletFile]) {
		t.Error("the bookmarklet depends on the date")
	}
}

func TestBuildStopsOnABadVersion(t *testing.T) {
	if _, err := build("not-a-version", time.Now()); err == nil {
		t.Error("build accepted a version that is not one")
	}
}

func TestRunWritesTheFiles(t *testing.T) {
	out := filepath.Join(t.TempDir(), "nested", "out")
	when := time.Date(2026, 11, 23, 1, 2, 4, 0, time.UTC)
	if err := run(out, "1.2.3", true, when); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{bookmarkletFile, readableFile, chromeZip, firefoxZip, "chrome/manifest.json", "firefox/manifest.json", "chrome/icons/16.png", "firefox/ui.js"} {
		if st, err := os.Stat(filepath.Join(out, filepath.FromSlash(name))); err != nil || st.Size() == 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The directory of an extension is what its archive holds.
	data, err := os.ReadFile(filepath.Join(out, chromeZip))
	if err != nil {
		t.Fatal(err)
	}
	names, files, _ := readZip(t, data)
	for _, n := range names {
		onDisk, err := os.ReadFile(filepath.Join(out, "chrome", filepath.FromSlash(n)))
		if err != nil || !bytes.Equal(onDisk, files[n]) {
			t.Errorf("chrome/%s is not what the archive holds (%v)", n, err)
		}
	}
	// And a build without the directories writes none.
	plain := t.TempDir()
	if err := run(plain, "", false, when); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(plain, "chrome")); err == nil {
		t.Error("the unpacked extension was written without being asked for")
	}
	// A bad version leaves nothing behind.
	none := filepath.Join(t.TempDir(), "none")
	if err := run(none, "banana", true, when); err == nil {
		t.Error("run accepted a version that is not one")
	}
	if _, err := os.Stat(none); err == nil {
		t.Error("a build that failed left its directory")
	}
}

func TestModTime(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1795395724")
	if got := modTime(); got.Unix() != 1795395724 || got.Location() != time.UTC {
		t.Errorf("modTime() = %v", got)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "not a number")
	if got := modTime(); got.Year() != 2000 {
		t.Errorf("modTime() with a bad epoch = %v", got)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "")
	if got := modTime(); got.Year() != 2000 {
		t.Errorf("modTime() without an epoch = %v", got)
	}
}

// What the picker shows comes from the page it is in: class names, texts,
// addresses. It is shown as text and never read as HTML or run, which is
// what keeps a page from reaching the panel, and with the extension the
// server and the key that are set in it.
// The picker reads the page and says what it found. It asks no server for
// anything and loads nothing: what leaves the page is the text that Copy puts
// on the clipboard and, in the extension, the message that Run sends to the
// background script, which is the one that makes the request (and is looked at
// in extension_test.go). The documentation says so.
func TestThePickerOfThePageMakesNoRequests(t *testing.T) {
	rules := []struct{ pattern, why string }{
		{`\bfetch\s*\(`, "calls fetch"},
		{`XMLHttpRequest`, "uses XMLHttpRequest"},
		{`sendBeacon`, "uses sendBeacon"},
		{`\bWebSocket\b`, "opens a WebSocket"},
		{`\bEventSource\b`, "opens an EventSource"},
		{`\bnew\s+Image\b`, "makes an image, which loads an address"},
		{`importScripts`, "imports a script"},
		{`(createElement|\bel)\s*\(\s*(doc(ument)?\s*,\s*)?["'](script|iframe|frame|img|link|embed|object|audio|video|source|track)["']`, "makes an element that loads an address"},
		{`\.(src|href|action|poster|data)\s*=[^=]`, "sets an address"},
		{`setAttribute\(\s*["'](src|href|action|poster|data|srcset|ping)["']`, "sets an address"},
		{`\bwindow\s*\.\s*open\b`, "opens a window"},
		{`\blocation\s*\.\s*(assign|replace)\s*\(`, "navigates"},
		{`\blocation\s*(\.\s*href\s*)?=[^=]`, "navigates"},
		{`\bpostMessage\b`, "posts a message to a window"},
	}
	for _, name := range []string{"js/core.js", "js/ui.js", "extension/content.js"} {
		src, err := readAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		code, err := stripComments(string(src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, r := range rules {
			if m := regexp.MustCompile(r.pattern).FindString(code); m != "" {
				t.Errorf("%s %s: %q", name, r.why, m)
			}
		}
	}
	// What the background script sends goes to the address that was set in the
	// options and nowhere else: its only fetch takes it from the settings.
	src, err := readAsset("extension/background.js")
	if err != nil {
		t.Fatal(err)
	}
	code, err := stripComments(string(src))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(regexp.MustCompile(`\bfetch\s*\(`).FindAllString(code, -1)); n != 1 {
		t.Errorf("background.js calls fetch %d times, want 1", n)
	}
	if !regexp.MustCompile(`fetch\(\s*cfg\.server\.replace\(`).MatchString(code) {
		t.Error("background.js sends to something other than the server of the settings")
	}
}

func TestScriptsNeverTurnTheirInputIntoCode(t *testing.T) {
	rules := []struct{ pattern, why string }{
		{`\.innerHTML\s*[-+]?=[^=]`, "sets innerHTML"},
		{`\.outerHTML\s*[-+]?=[^=]`, "sets outerHTML"},
		{`insertAdjacentHTML`, "uses insertAdjacentHTML"},
		{`document\s*\.\s*write`, "uses document.write"},
		{`\beval\s*\(`, "uses eval"},
		{`\bnew\s+Function\b`, "builds a function from text"},
		{`\bFunction\s*\(`, "builds a function from text"},
		{`setAttribute\(\s*["']on`, "sets an event handler attribute"},
		{`["']javascript:`, "writes a javascript: URL"},
		{`\bsetTimeout\s*\(\s*["']`, "runs a string with a timer"},
		{`\.srcdoc\b`, "writes a document"},
	}
	for _, name := range []string{"js/core.js", "js/ui.js", "extension/content.js", "extension/background.js", "extension/options.js"} {
		src, err := readAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		code, err := stripComments(string(src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, r := range rules {
			if m := regexp.MustCompile(r.pattern).FindString(code); m != "" {
				t.Errorf("%s %s: %q", name, r.why, m)
			}
		}
	}
	// The page of the options has no script of its own and no handlers, which
	// an extension page would not be allowed to run.
	html, err := readAsset("extension/options.html")
	if err != nil {
		t.Fatal(err)
	}
	scripts := regexp.MustCompile(`(?is)<script([^>]*)>(.*?)</script>`).FindAllStringSubmatch(string(html), -1)
	if len(scripts) == 0 {
		t.Error("options.html loads no script")
	}
	for _, m := range scripts {
		if !strings.Contains(m[1], "src=") || strings.TrimSpace(m[2]) != "" {
			t.Errorf("options.html has a script of its own: %q", m[0])
		}
	}
	if m := regexp.MustCompile(`(?i)\son[a-z]+\s*=`).FindString(string(html)); m != "" {
		t.Errorf("options.html has an event handler: %q", m)
	}
	// And the manifest does not loosen what the browser sets for extensions.
	m := manifestOf(t, "chrome", "")
	for _, key := range []string{"content_security_policy", "web_accessible_resources", "externally_connectable", "host_permissions", "content_scripts", "commands", "omnibox", "devtools_page"} {
		if m[key] != nil {
			t.Errorf("the manifest has %s: %v", key, m[key])
		}
	}
}
