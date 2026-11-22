package openapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// The README, the roadmap and a few pages of the documentation say how many operations,
// paths and groups the API has, and what the server prints when it starts.
// They are written by hand, and they went stale together when the API grew. This
// reads the committed document, which `make openapi-check` keeps equal to what
// the code generates, and holds those sentences to it.
func TestTheDocumentationStatesTheRealCounts(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "public", "openapi.json"))
	if err != nil {
		t.Skipf("no committed document: %v", err)
	}
	var doc struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
		Tags []json.RawMessage `json:"tags"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	methods := map[string]bool{"get": true, "put": true, "post": true, "delete": true, "patch": true, "options": true, "head": true, "trace": true}
	operations := 0
	for _, item := range doc.Paths {
		for key := range item {
			if methods[key] {
				operations++
			}
		}
	}
	counts := map[string]int{"operations": operations, "paths": len(doc.Paths), "schemas": len(doc.Components.Schemas), "groups": len(doc.Tags)}

	// Every sentence names the counts it states, in the order of its capture groups.
	sentences := []struct {
		file    string
		pattern string
		counts  []string
	}{
		{"README.md", `operations=(\d+)`, []string{"operations"}},
		{"README.md", `(\d+) operations across (\d+) paths`, []string{"operations", "paths"}},
		{"ROADMAP.md", `(\d+) operations on (\d+) paths`, []string{"operations", "paths"}},
		{"docs/src/content/docs/api/overview.md", `consists of (\d+) operations on (\d+) paths`, []string{"operations", "paths"}},
		{"docs/src/content/docs/api/overview.md", `the (\d+) groups of operations`, []string{"groups"}},
		{"docs/src/content/docs/concepts/openapi-generation.md", `has (\d+) operations and (\d+) schemas`, []string{"operations", "schemas"}},
		{"docs/src/content/docs/getting-started/introduction.md", `(\d+) operations across (\d+) groups`, []string{"operations", "groups"}},
		{"docs/src/content/docs/getting-started/quick-start.md", `operations=(\d+)`, []string{"operations"}},
	}
	for _, s := range sentences {
		text, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(s.file)))
		if err != nil {
			t.Errorf("%s: %v", s.file, err)
			continue
		}
		matches := regexp.MustCompile(s.pattern).FindAllStringSubmatch(string(text), -1)
		if len(matches) == 0 {
			t.Errorf("%s no longer has a sentence that matches %q: change the pattern of this test with the wording", s.file, s.pattern)
		}
		for _, m := range matches {
			for i, name := range s.counts {
				got, _ := strconv.Atoi(m[i+1])
				if got != counts[name] {
					t.Errorf("%s says %s %d, the document has %d (%q)", s.file, name, got, counts[name], m[0])
				}
			}
		}
	}
}
