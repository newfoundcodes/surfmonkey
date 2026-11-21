package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

var headingRE = regexp.MustCompile(`(?m)^#{1,6}\s+(.+?)\s*$`)

// headingSlug turns a heading into the anchor Starlight gives it.
func headingSlug(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = regexp.MustCompile("`([^`]*)`").ReplaceAllString(h, "$1")
	h = regexp.MustCompile(`[^\p{L}\p{N}\s-]`).ReplaceAllString(h, "")
	return strings.Join(strings.Fields(h), "-")
}

// docsPage reads a documentation page by its URL path (guides/jobs) and
// returns its heading anchors; ok is false when the page does not exist.
func docsPage(docs, path string) (anchors map[string]bool, ok bool) {
	path = strings.Trim(path, "/")
	data, err := os.ReadFile(filepath.Join(docs, path+".md"))
	if err != nil {
		if data, err = os.ReadFile(filepath.Join(docs, path, "index.md")); err != nil {
			return nil, false
		}
	}
	anchors = map[string]bool{}
	for _, m := range headingRE.FindAllStringSubmatch(string(data), -1) {
		anchors[headingSlug(m[1])] = true
	}
	return anchors, true
}

// TestErrorRunbooksResolve checks that every error code has retry advice
// and a runbook, and that each runbook link points at a page and heading
// that exist in the documentation sources.
func TestErrorRunbooksResolve(t *testing.T) {
	docs := filepath.Join("..", "..", "docs", "src", "content", "docs")
	if _, err := os.Stat(docs); err != nil {
		t.Skip("documentation sources not available")
	}
	seen := map[string]bool{}
	for _, c := range decorateErrorCodes(errorCodes) {
		if c.Retry == "" || c.Runbook == "" {
			t.Errorf("%s: missing retry advice or runbook", c.Code)
			continue
		}
		if _, ok := runbooks[c.Code]; !ok {
			t.Errorf("%s: no runbook entry", c.Code)
			continue
		}
		if seen[c.Code] {
			t.Errorf("%s listed twice", c.Code)
		}
		seen[c.Code] = true
		rel := strings.TrimPrefix(c.Runbook, docsSite)
		path, anchor, _ := strings.Cut(rel, "#")
		anchors, ok := docsPage(docs, path)
		if !ok {
			t.Errorf("%s: runbook page %s does not exist", c.Code, path)
			continue
		}
		if anchor != "" && !anchors[anchor] {
			t.Errorf("%s: anchor #%s not found in %s", c.Code, anchor, path)
		}
	}
	for code := range runbooks {
		if !seen[code] {
			t.Errorf("runbook for unknown code %s", code)
		}
	}
	if runbookFor("rate_limited") == "" || runbookFor("nope") != "" {
		t.Fatal("runbookFor")
	}
}

// TestProblemCarriesRunbook checks that problem documents link the runbook
// of their code, and that the error catalogue endpoint lists retry advice.
func TestProblemCarriesRunbook(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Jobs.Enabled = false
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Config: cfg, Engine: eng, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	rec := do(t, h, "GET", "/api/v1/sessions/s_missing", "", nil)
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	if p.Code != "not_found" || p.Runbook != docsSite+"/guides/sessions/#lifecycle-and-cleanup" {
		t.Fatalf("problem = %+v", p)
	}
	rec = do(t, h, "GET", "/api/v1/reference/error-codes", "", nil)
	var codes ErrorCodesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &codes); err != nil {
		t.Fatal(err)
	}
	for _, c := range codes.Codes {
		if c.Retry == "" || !strings.HasPrefix(c.Runbook, docsSite) {
			t.Errorf("%s: retry %q runbook %q", c.Code, c.Retry, c.Runbook)
		}
	}
}
