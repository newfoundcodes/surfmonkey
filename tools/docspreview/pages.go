package main

import (
	"path"
	"regexp"
	"strings"
)

// contentRoot is where the pages that people write are.
const contentRoot = "docs/src/content/docs/"

// mirrored are the files outside docs/ that the site shows as pages (PROJECT_FILES in docs/scripts/generate-api-reference.mjs).
var mirrored = map[string]string{
	"CHANGELOG.md":       "/project/changelog/",
	"CONTRIBUTING.md":    "/project/contributing/",
	"SECURITY.md":        "/project/security/",
	"CODE_OF_CONDUCT.md": "/project/code-of-conduct/",
	"LICENSE":            "/project/license/",
	"ROADMAP.md":         "/project/roadmap/",
}

// alsoMade are the pages that a file makes besides the one that pageOf names: the highlights of CHANGELOG.md are the page
// "What's new" (docs/scripts/whats-new.mjs), so a change to the changelog can change both.
var alsoMade = map[string][]string{
	"CHANGELOG.md": {"/project/whats-new/"},
}

// The architecture decision records are files of docs/adr/ that docs/scripts/adr.mjs makes pages of the Concepts section, under
// decisionsPage: a record NNNN-name.md is decisionsPage + "NNNN-name/", and the README is the index.
const (
	decisionsDir  = "docs/adr/"
	decisionsPage = "/concepts/decisions/"
)

var recordFile = regexp.MustCompile(`^(\d{4}-[a-z0-9]+(?:-[a-z0-9]+)*)\.md$`)

// What every page is made of: a change to one of these shows on the pages that stand for the rest.
var (
	lookPrefixes = []string{"docs/src/components/", "docs/src/styles/", "docs/src/plugins/", "docs/src/pages/", "docs/src/assets/", "docs/src/integrations/", "docs/src/shortcuts/", "docs/src/content/i18n/", "docs/public/"}
	lookFiles    = []string{"docs/astro.config.mjs", "docs/src/routeData.ts", "docs/src/site.ts", "docs/src/i18n.mjs", "docs/src/glossary.mjs", "docs/src/content.config.ts"}
	// samples are one page of each kind: the front page, a guide, a page of the API reference.
	samples = []string{"/", "/getting-started/quick-start/", "/api/overview/"}
)

// pageOf is the address of the page that a file of the repository is, when it is one.
func pageOf(file string) (string, bool) {
	if p, ok := mirrored[file]; ok {
		return p, true
	}
	if name, ok := strings.CutPrefix(file, decisionsDir); ok {
		if name == "README.md" {
			return decisionsPage, true
		}
		if m := recordFile.FindStringSubmatch(name); m != nil {
			return decisionsPage + m[1] + "/", true
		}
		return "", false
	}
	rel, ok := strings.CutPrefix(file, contentRoot)
	if !ok {
		return "", false
	}
	ext := path.Ext(rel)
	if ext != ".md" && ext != ".mdx" {
		return "", false
	}
	rel = strings.TrimSuffix(rel, ext)
	if rel == "index" {
		return "/", true
	}
	rel = strings.TrimSuffix(rel, "/index")
	// What is written in a summary and in a comment is only what an address is made of, whatever the file is called.
	if page := "/" + rel + "/"; pagePath.MatchString(page) {
		return page, true
	}
	return "", false
}

// looksLikeEverything reports whether a file changes how pages look, or what the pages that are made from other files say.
func looksLikeEverything(file string) bool {
	for _, p := range lookPrefixes {
		if strings.HasPrefix(file, p) {
			return true
		}
	}
	for _, f := range lookFiles {
		if file == f {
			return true
		}
	}
	return strings.HasPrefix(file, "docs/scripts/") && strings.HasSuffix(file, ".mjs") && !strings.HasSuffix(file, ".test.mjs")
}

// selection is what to render: the pages, and how many that changed were left out.
type selection struct {
	Pages []string
	More  int
}

// selectPages picks the pages to render for the files that a pull request changes. The pages that changed come first, in the
// order of the files; a change to what every page is made of, or to a file that a page is made from, adds one page of each kind
// (samples) when there is room. exists says whether the built site has the page, since a file that is a page of the site's
// sources may not be one of its output. At most max pages are chosen.
func selectPages(files []string, exists func(page string) bool, max int) selection {
	var sel selection
	seen := map[string]bool{}
	add := func(p string) bool {
		if seen[p] || !exists(p) {
			return false
		}
		seen[p] = true
		return true
	}
	look := false
	for _, f := range files {
		f = path.Clean(strings.ReplaceAll(f, "\\", "/"))
		if p, ok := pageOf(f); ok {
			for _, page := range append([]string{p}, alsoMade[f]...) {
				if add(page) {
					if len(sel.Pages) < max {
						sel.Pages = append(sel.Pages, page)
					} else {
						sel.More++
					}
				}
			}
			continue
		}
		look = look || looksLikeEverything(f)
	}
	if look || (len(sel.Pages) == 0 && sel.More == 0 && touchesDocs(files)) {
		for _, p := range samples {
			if len(sel.Pages) < max && add(p) {
				sel.Pages = append(sel.Pages, p)
			}
		}
	}
	return sel
}

// touchesDocs reports whether any file is part of the documentation or what it is made from.
func touchesDocs(files []string) bool {
	for _, f := range files {
		if strings.HasPrefix(f, "docs/") || strings.HasPrefix(f, "examples/") || f == "internal/api/openapi.json" {
			return true
		}
	}
	return false
}
