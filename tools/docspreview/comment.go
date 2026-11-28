package main

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// commentMarker is what makes a comment the comment of the preview, for the run that comes after to find and rewrite.
const commentMarker = "<!-- surfmonkey-docs-preview -->"

var (
	pagePath = regexp.MustCompile(`^/(?:[A-Za-z0-9._~-]+/)*$`)
	viewName = regexp.MustCompile(`^[a-z0-9-]{1,20}$`)
	pngName  = regexp.MustCompile(`^[a-z0-9-]{1,200}\.png$`)
)

const maxManifestBytes = 1 << 20

// readManifest reads the manifest of a run that rendered a site that a pull request built, so nothing in it is believed: the
// paths, the names and the sizes are checked, and what a view says when it failed is not kept at all.
func readManifest(r io.Reader) (Manifest, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxManifestBytes+1))
	if err != nil {
		return Manifest{}, err
	}
	if len(data) > maxManifestBytes {
		return Manifest{}, fmt.Errorf("the manifest is more than %d bytes", maxManifestBytes)
	}
	var in Manifest
	if err := json.Unmarshal(data, &in); err != nil {
		return Manifest{}, fmt.Errorf("the manifest is not JSON of the expected kind: %w", err)
	}
	if in.Version != manifestVersion {
		return Manifest{}, fmt.Errorf("the manifest is version %d, not %d", in.Version, manifestVersion)
	}
	if len(in.Pages) > 100 {
		return Manifest{}, fmt.Errorf("the manifest has %d pages", len(in.Pages))
	}
	out := Manifest{Version: manifestVersion, More: max(0, min(in.More, 100000))}
	for _, p := range in.Pages {
		if !pagePath.MatchString(p.Path) || len(p.Path) > 200 || len(p.Shots) > 8 {
			continue
		}
		page := Page{Path: p.Path}
		for _, s := range p.Shots {
			if !viewName.MatchString(s.Name) {
				continue
			}
			shot := Shot{Name: s.Name}
			if pngName.MatchString(s.File) && s.Width > 0 && s.Height > 0 && s.Width <= 100000 && s.Height <= 1000000 && s.Bytes > 0 {
				shot.File, shot.Width, shot.Height, shot.Bytes = s.File, s.Width, s.Height, s.Bytes
				shot.Cut = max(0, min(s.Cut, 100000))
			} else {
				shot.Error = "failed" // the words of the error are not repeated on the pull request
			}
			page.Shots = append(page.Shots, shot)
		}
		out.Pages = append(out.Pages, page)
	}
	return out, nil
}

// renderComment is what the pull request is told. A manifest with no page is the correction of a comment that an earlier commit
// of the pull request got, when this one changes no page.
func renderComment(m Manifest, sha, runURL, siteURL string) string {
	var b strings.Builder
	b.WriteString(commentMarker + "\n")
	commit := ""
	if len(sha) > 12 {
		sha = sha[:12]
	}
	if sha != "" {
		commit = " (commit `" + sha + "`)"
	}
	if len(m.Pages) == 0 {
		fmt.Fprintf(&b, "### Documentation preview\n\nThe latest commit%s changes no page that the site builds, so there is nothing to show; what was here no longer holds.\n", commit)
		return b.String()
	}
	fmt.Fprintf(&b, "### Documentation preview\n\nSurfmonkey rendered the pages that this pull request changes from the site that it builds%s: a desktop (1280 px wide) in the light theme, and a phone (390 px) in the dark one.\n\n", commit)
	b.WriteString("| Page | Desktop | Phone |\n|---|---|---|\n")
	for _, p := range m.Pages {
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", p.Path, cell(p, "desktop"), cell(p, "mobile"))
	}
	if m.cut() {
		fmt.Fprintf(&b, "\nA page too tall for one image is shown from its top, as far as %d px; its size says (top).\n", maxHeight)
	}
	if m.More > 0 {
		fmt.Fprintf(&b, "\n%d more changed pages are not shown.\n", m.More)
	}
	b.WriteString("\nThe screenshots, and a gallery to open (`index.html`), are in the artifact **docs-preview**")
	if runURL != "" {
		fmt.Fprintf(&b, " of [this run](%s)", runURL)
	}
	b.WriteString(". The built site is the artifact **github-pages** of the Docs run")
	if siteURL != "" {
		fmt.Fprintf(&b, " ([here](%s))", siteURL)
	}
	b.WriteString("; unpack it and serve the folder with any static server (`python3 -m http.server`) to click through it.\n")
	return b.String()
}

// cell says what became of one view of a page.
func cell(p Page, view string) string {
	for _, s := range p.Shots {
		if s.Name == view {
			if s.File == "" {
				return "failed"
			}
			if s.Cut > 0 {
				return fmt.Sprintf("%d × %d (top)", s.Width, s.Height)
			}
			return fmt.Sprintf("%d × %d", s.Width, s.Height)
		}
	}
	return "-"
}
