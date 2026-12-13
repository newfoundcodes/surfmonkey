package api

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// docsPages lists the pages of the documentation that people write: the generated ones are made from
// the catalogue, and are checked by being made.
func docsPages(t *testing.T) []string {
	t.Helper()
	root := repoFile("docs", "src", "content", "docs")
	if !fileExists(root) {
		t.Skip("documentation sources not available")
	}
	// The generated pages, and the copies of the files of the repository (the changelog and the roadmap tell
	// what used to be wrong, and name a code with the status it had).
	skip := []string{"api/endpoints", "reference", "concepts/decisions"}
	copies := map[string]bool{}
	for _, name := range []string{"changelog", "contributing", "security", "code-of-conduct", "license", "roadmap", "whats-new"} {
		copies["project/"+name+".md"] = true
	}
	var pages []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			for _, s := range skip {
				if rel == s {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if (strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".mdx")) && !copies[rel] {
			pages = append(pages, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{repoFile("README.md"), repoFile("CONTRIBUTING.md")} {
		if fileExists(extra) {
			pages = append(pages, extra)
		}
	}
	adrs, _ := filepath.Glob(repoFile("docs", "adr", "*.md"))
	return append(pages, adrs...)
}

// The page about errors says, for every code of the table, the status it comes with and whether to retry.
func TestTheErrorsPageListsEveryCode(t *testing.T) {
	data, err := os.ReadFile(repoFile("docs", "src", "content", "docs", "api", "errors.md"))
	if err != nil {
		t.Skip("documentation sources not available")
	}
	_, section, ok := strings.Cut(string(data), "\n## Codes\n")
	if !ok {
		t.Fatal("the page has no Codes section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	statusRE := regexp.MustCompile(`^\d{3}`)
	listed := map[string]bool{}
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "| "), " | ")
		if len(cells) != 4 {
			t.Errorf("a row of the table has %d cells instead of 4: %s", len(cells), line)
			continue
		}
		code := strings.Trim(cells[0], "` ")
		if listed[code] {
			t.Errorf("%s: listed twice", code)
		}
		listed[code] = true
		e, ok := errorsByCode[code]
		if !ok {
			t.Errorf("%s: the page lists a code that is not in the error table", code)
			continue
		}
		if got := statusRE.FindString(cells[1]); got != strconv.Itoa(e.Status) {
			t.Errorf("%s: the page says status %q, the table %d", code, cells[1], e.Status)
		}
		if first, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(cells[3])), " "); strings.Trim(first, ",") != e.Retry {
			t.Errorf("%s: the page starts its retry advice with %q, the table says %q", code, cells[3], e.Retry)
		}
	}
	for _, e := range errorTable {
		if !listed[e.Code] {
			t.Errorf("%s: the page does not list it", e.Code)
		}
	}
}

// Wherever a page says that a request answers with a status and a code, the table says the same. The
// code `step_failed` is not held to it: it is sent with the status of the step that failed.
func TestThePagesNameTheStatusOfEachCode(t *testing.T) {
	pair := regexp.MustCompile("\\b([45]\\d\\d)\\s+`?([a-z][a-z0-9]*(?:_[a-z0-9]+)+)`?")
	var found int
	for _, page := range docsPages(t) {
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, m := range pair.FindAllStringSubmatch(line, -1) {
				found++
				status, code := m[1], m[2]
				e, ok := errorsByCode[code]
				switch {
				case !ok:
					t.Errorf("%s:%d: %s %s names a code that is not in the error table", page, i+1, status, code)
				case code != "step_failed" && status != strconv.Itoa(e.Status):
					t.Errorf("%s:%d: %s %s, and the table says %d", page, i+1, status, code, e.Status)
				}
			}
		}
	}
	if found < 20 {
		t.Fatalf("only %d mentions were found", found)
	}
}
