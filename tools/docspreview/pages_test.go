package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestWhichPageAFileIs(t *testing.T) {
	for file, want := range map[string]string{
		"docs/src/content/docs/getting-started/installation.md":   "/getting-started/installation/",
		"docs/src/content/docs/api/overview.mdx":                  "/api/overview/",
		"docs/src/content/docs/index.mdx":                         "/",
		"docs/src/content/docs/guides/index.md":                   "/guides/",
		"docs/src/content/docs/es/index.mdx":                      "/es/",
		"docs/src/content/docs/es/getting-started/quick-start.md": "/es/getting-started/quick-start/",
		"ROADMAP.md":                                "/project/roadmap/",
		"docs/adr/README.md":                        "/concepts/decisions/",
		"docs/adr/0003-sse-and-websocket.md":        "/concepts/decisions/0003-sse-and-websocket/",
		"docs/adr/template.md":                      "",
		"docs/adr/0003-Sse.md":                      "",
		"docs/adr/notes.md":                         "",
		"docs/adr/img/0001-x.md":                    "",
		"LICENSE":                                   "/project/license/",
		"docs/src/content/docs/guides/image.png":    "",
		"docs/src/content/docs/guides/a b.md":       "",
		"docs/src/content/docs/guides/a`b.md":       "",
		"docs/src/content/docs/guides/é.md":         "",
		"docs/src/content/docs/guides/[...slug].md": "",
		"docs/src/components/Header.astro":          "",
		"internal/api/server.go":                    "",
		"README.md":                                 "",
	} {
		got, ok := pageOf(file)
		if got != want || ok != (want != "") {
			t.Errorf("pageOf(%q) = %q, %v; want %q", file, got, ok, want)
		}
	}
}

// The files outside docs/ that are pages are listed here and in the script that makes them pages; a page that one list has and
// the other does not is a change that shows nowhere, or a screenshot of a page that is not there.
func TestTheMirroredFilesAreTheOnesTheGeneratorMirrors(t *testing.T) {
	src, err := os.ReadFile("../../docs/scripts/generate-api-reference.mjs")
	if err != nil {
		t.Fatal(err)
	}
	entries := regexp.MustCompile(`(?m)^\t\{ source: '([^']+)', file: '([^']+)\.md'.*$`).FindAllStringSubmatch(string(src), -1)
	if len(entries) == 0 {
		t.Fatal("PROJECT_FILES was not found in the generator")
	}
	// An entry with a derive function is a second page made from a file (alsoMade); the others are copies of it.
	generated := map[string]string{}
	derived := map[string][]string{}
	for _, m := range entries {
		page := "/project/" + m[2] + "/"
		if strings.Contains(m[0], "derive:") {
			derived[m[1]] = append(derived[m[1]], page)
			continue
		}
		generated[m[1]] = page
	}
	if len(generated) != len(mirrored) {
		t.Errorf("the generator mirrors %v, docspreview knows %v", generated, mirrored)
	}
	for source, page := range generated {
		if mirrored[source] != page {
			t.Errorf("%s is %s on the site, and docspreview thinks %q", source, page, mirrored[source])
		}
	}
	if !reflect.DeepEqual(derived, alsoMade) {
		t.Errorf("the generator derives %v, docspreview knows %v", derived, alsoMade)
	}
}

// The page a record is on the site is decided by the script that makes it; a section that moves there has to move here.
func TestTheRecordsAreWhereTheGeneratorPutsThem(t *testing.T) {
	src, err := os.ReadFile("../../docs/scripts/adr.mjs")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`export const SECTION_URL = '([^']+)'`).FindStringSubmatch(string(src))
	if m == nil {
		t.Fatal("SECTION_URL was not found in docs/scripts/adr.mjs")
	}
	if m[1] != decisionsPage {
		t.Errorf("the generator puts the records at %s, and docspreview thinks %s", m[1], decisionsPage)
	}
	if !strings.Contains(string(src), "'docs', 'adr'") {
		t.Errorf("the generator does not read %s", decisionsDir)
	}
}

func everything(string) bool { return true }

func TestWhichPagesToRender(t *testing.T) {
	except := func(missing ...string) func(string) bool {
		return func(p string) bool {
			for _, m := range missing {
				if p == m {
					return false
				}
			}
			return true
		}
	}
	for _, c := range []struct {
		name     string
		files    []string
		exists   func(string) bool
		max      int
		want     string
		wantMore int
	}{
		{"the pages that changed, in their order", []string{"docs/src/content/docs/b.md", "internal/x.go", "docs/src/content/docs/a/index.mdx"}, everything, 10, "/b/ /a/", 0},
		{"the same page twice", []string{"docs/src/content/docs/b.md", "docs/src/content/docs/b.md"}, everything, 10, "/b/", 0},
		{"a page that the site does not have", []string{"docs/src/content/docs/gone.md", "docs/src/content/docs/b.md"}, except("/gone/"), 10, "/b/", 0},
		{"more pages than there is room for", []string{"docs/src/content/docs/a.md", "docs/src/content/docs/b.md", "docs/src/content/docs/c.md"}, everything, 2, "/a/ /b/", 1},
		{"a file that a page is made from", []string{"SECURITY.md"}, everything, 10, "/project/security/", 0},
		{"a file that two pages are made from", []string{"CHANGELOG.md"}, everything, 10, "/project/changelog/ /project/whats-new/", 0},
		{"the second page of a file that the site does not have", []string{"CHANGELOG.md"}, except("/project/whats-new/"), 10, "/project/changelog/", 0},
		{"the second page of a file, with room for one", []string{"CHANGELOG.md"}, everything, 1, "/project/changelog/", 1},
		{"what every page is made of, and the pages that changed", []string{"docs/src/styles/custom.css", "docs/src/content/docs/a.md"}, everything, 10, "/a/ / /getting-started/quick-start/ /api/overview/", 0},
		{"what every page is made of, with room for one", []string{"docs/astro.config.mjs", "docs/src/content/docs/a.md"}, everything, 2, "/a/ /", 0},
		{"a change to the site that no page is", []string{"docs/package.json"}, everything, 10, "/ /getting-started/quick-start/ /api/overview/", 0},
		{"the words of the components in a language", []string{"docs/src/content/i18n/es.json"}, everything, 10, "/ /getting-started/quick-start/ /api/overview/", 0},
		{"the languages of the site", []string{"docs/src/i18n.mjs", "docs/src/content/docs/es/index.mdx"}, everything, 10, "/es/ / /getting-started/quick-start/ /api/overview/", 0},
		{"the keyboard shortcuts", []string{"docs/src/shortcuts/mount.js"}, everything, 10, "/ /getting-started/quick-start/ /api/overview/", 0},
		{"the terms of the glossary, which every page links", []string{"docs/src/glossary.mjs"}, everything, 10, "/ /getting-started/quick-start/ /api/overview/", 0},
		{"the generator of the pages", []string{"docs/scripts/generate-cookbook.mjs"}, everything, 10, "/ /getting-started/quick-start/ /api/overview/", 0},
		{"a test of the generator", []string{"docs/scripts/generate-cookbook.test.mjs"}, everything, 10, "/ /getting-started/quick-start/ /api/overview/", 0}, // docs/ is touched and no page is, so the samples
		{"an example, which the cookbook is made from", []string{"examples/screenshot.sh"}, everything, 10, "/ /getting-started/quick-start/ /api/overview/", 0},
		{"samples the site does not have", []string{"docs/src/styles/custom.css"}, except("/api/overview/"), 10, "/ /getting-started/quick-start/", 0},
		{"nothing about the docs", []string{"internal/api/server.go", "Makefile"}, everything, 10, "", 0},
		{"no files", nil, everything, 10, "", 0},
		{"paths written the Windows way", []string{`docs\src\content\docs\b.md`}, everything, 10, "/b/", 0},
	} {
		got := selectPages(c.files, c.exists, c.max)
		if strings.Join(got.Pages, " ") != c.want || got.More != c.wantMore {
			t.Errorf("%s: pages %v, more %d; want %q, %d", c.name, got.Pages, got.More, c.want, c.wantMore)
		}
	}
}

func TestThePagesCommand(t *testing.T) {
	site := t.TempDir()
	for _, p := range []string{"index.html", "getting-started/quick-start/index.html", "api/overview/index.html", "guides/sessions/index.html"} {
		path := filepath.Join(site, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("<html></html>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	changed := "docs/src/content/docs/guides/sessions.md\ndocs/src/content/docs/guides/missing.md\n\n  \ninternal/api/x.go\n"

	var out bytes.Buffer
	if err := cmdPages([]string{"-site", site}, strings.NewReader(changed), &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var got pagesFile
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || strings.Join(got.Pages, " ") != "/guides/sessions/" || got.More != 0 {
		t.Errorf("from standard input: %+v, %v\n%s", got, err, out.String())
	}

	file := filepath.Join(t.TempDir(), "files.txt")
	if err := os.WriteFile(file, []byte("Makefile\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := cmdPages([]string{"-site", site, "-files", file, "-max", "3"}, strings.NewReader(""), &out, &bytes.Buffer{}); err != nil || !strings.Contains(out.String(), `"pages": []`) {
		t.Errorf("a file with nothing in it for the docs: %v\n%s", err, out.String())
	}

	if err := cmdPages(nil, strings.NewReader(""), &out, &bytes.Buffer{}); err == nil {
		t.Error("no site was accepted")
	}
	if err := cmdPages([]string{"-site", site, "-files", filepath.Join(t.TempDir(), "none")}, strings.NewReader(""), &out, &bytes.Buffer{}); err == nil {
		t.Error("a file that is not there was accepted")
	}
}
