package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// unreleased is the name of the section that collects the changes that no release has shipped yet.
const unreleased = "Unreleased"

var (
	// headingRE is the heading of a section: "## [1.2.3] - 2026-01-02" or "## [Unreleased]". The docs site's
	// feed (docs/src/pages/feed.xml.ts) reads the same shape.
	headingRE = regexp.MustCompile(`^## \[([^\]]+)\](?: - (\d{4}-\d{2}-\d{2}))?\s*$`)
	// linkRE is a reference definition such as "[1.2.3]: https://github.com/o/r/compare/v1.2.2...v1.2.3".
	linkRE = regexp.MustCompile(`^\[([^\]]+)\]:[ \t]+(\S+)[ \t]*$`)
	// browserRE is the line that names the browser a release embeds. It is the one the feed and
	// "surfmonkey upgrade --check" read, so it has to match what feed.xml.ts accepts.
	browserRE = regexp.MustCompile(`(?im)^[ \t]*(?:[-*][ \t]+)?(?:\*\*)?Embedded browser:(?:\*\*)?[ \t]*` + "`?" + `([a-z][a-z0-9-]*[ \t]+\d+(?:\.\d+){1,3})` + "`?" + `[ \t]*$`)
	// semverRE is Semantic Versioning 2.0.0 without build metadata, which tags do not carry.
	semverRE = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?$`)
)

// section is one "## [version] - date" part of the changelog.
type section struct {
	Version string
	Date    string
	// Body is what stands under the heading, without the blank lines around it.
	Body string
}

// link is a reference definition at the end of the file.
type link struct {
	Label string
	URL   string
}

// changelog is a parsed CHANGELOG.md. Rendering a parsed file gives the text back when the file keeps to the
// layout that this tool writes (one blank line between parts), so a release changes nothing but what it has to.
type changelog struct {
	// Preamble is everything before the first section heading, ending with a newline.
	Preamble string
	Sections []section
	Links    []link
}

// parse reads a changelog. It fails when there is no section at all.
func parse(text string) (*changelog, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")

	// The reference definitions are the lines at the very end, set off by a blank line.
	linkStart := len(lines)
	for linkStart > 0 && linkRE.MatchString(lines[linkStart-1]) {
		linkStart--
	}
	if linkStart == len(lines) || (linkStart > 0 && strings.TrimSpace(lines[linkStart-1]) != "") {
		linkStart = len(lines)
	}
	c := &changelog{}
	for _, l := range lines[linkStart:] {
		m := linkRE.FindStringSubmatch(l)
		c.Links = append(c.Links, link{Label: m[1], URL: m[2]})
	}
	content := lines[:linkStart]

	var cur *section
	var body []string
	var pre []string
	flush := func() {
		if cur != nil {
			cur.Body = strings.Trim(strings.Join(body, "\n"), "\n")
			c.Sections = append(c.Sections, *cur)
		}
		body = nil
	}
	for _, l := range content {
		if m := headingRE.FindStringSubmatch(l); m != nil {
			flush()
			cur = &section{Version: m[1], Date: m[2]}
			continue
		}
		if cur == nil {
			pre = append(pre, l)
		} else {
			body = append(body, l)
		}
	}
	flush()
	if len(c.Sections) == 0 {
		return nil, fmt.Errorf("no section found: a changelog needs at least a heading like \"## [Unreleased]\"")
	}
	c.Preamble = strings.Join(pre, "\n")
	if c.Preamble != "" {
		c.Preamble += "\n"
	}
	return c, nil
}

// render writes the changelog in the layout that parse reads.
func (c *changelog) render() string {
	var b strings.Builder
	b.WriteString(c.Preamble)
	for _, s := range c.Sections {
		b.WriteString("## [" + s.Version + "]")
		if s.Date != "" {
			b.WriteString(" - " + s.Date)
		}
		b.WriteString("\n\n")
		if s.Body != "" {
			b.WriteString(s.Body + "\n\n")
		}
	}
	for _, l := range c.Links {
		b.WriteString("[" + l.Label + "]: " + l.URL + "\n")
	}
	out := b.String()
	if len(c.Links) == 0 {
		out = strings.TrimRight(out, "\n") + "\n"
	}
	return out
}

// find returns the section of a version.
func (c *changelog) find(version string) (section, int, bool) {
	for i, s := range c.Sections {
		if s.Version == version {
			return s, i, true
		}
	}
	return section{}, -1, false
}

// released lists the sections that carry a version, newest first as the file has them.
func (c *changelog) released() []section {
	var out []section
	for _, s := range c.Sections {
		if s.Version != unreleased {
			out = append(out, s)
		}
	}
	return out
}

// browser returns the "name version" that a section says it embeds, and whether it says so.
func (s section) browser() (string, bool) {
	m := browserRE.FindStringSubmatch(s.Body)
	if m == nil {
		return "", false
	}
	return strings.Join(strings.Fields(m[1]), " "), true
}

// withoutBrowserLine is the body of a section without the line that names the browser. The release notes give
// the browser a section of its own.
func (s section) withoutBrowserLine() string {
	var out []string
	for _, l := range strings.Split(s.Body, "\n") {
		if browserRE.MatchString(l) {
			continue
		}
		out = append(out, l)
	}
	return strings.Trim(strings.Join(out, "\n"), "\n")
}

// semver is a parsed version.
type semver struct {
	Major, Minor, Patch int
	Pre                 []string
}

// parseSemver reads "1.2.3" or "1.2.3-rc.1". A leading "v" is not part of a version.
func parseSemver(s string) (semver, error) {
	m := semverRE.FindStringSubmatch(s)
	if m == nil {
		return semver{}, fmt.Errorf("%q is not a Semantic Version such as 1.2.3 or 1.2.3-rc.1", s)
	}
	v := semver{}
	v.Major, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	if m[4] != "" {
		v.Pre = strings.Split(m[4], ".")
	}
	return v, nil
}

// compare orders versions by Semantic Versioning's precedence rules: the numbers first, a version with a
// pre-release part below the same version without one, and pre-release identifiers one by one (numbers as
// numbers and below words, a shorter list below a longer one that starts the same).
func compare(a, b semver) int {
	for _, d := range [][2]int{{a.Major, b.Major}, {a.Minor, b.Minor}, {a.Patch, b.Patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a.Pre) == 0 && len(b.Pre) == 0:
		return 0
	case len(a.Pre) == 0:
		return 1
	case len(b.Pre) == 0:
		return -1
	}
	for i := 0; i < len(a.Pre) && i < len(b.Pre); i++ {
		x, y := a.Pre[i], b.Pre[i]
		xn, xe := strconv.Atoi(x)
		yn, ye := strconv.Atoi(y)
		switch {
		case xe == nil && ye == nil:
			if xn != yn {
				if xn < yn {
					return -1
				}
				return 1
			}
		case xe == nil:
			return -1
		case ye == nil:
			return 1
		default:
			if x != y {
				if x < y {
					return -1
				}
				return 1
			}
		}
	}
	switch {
	case len(a.Pre) < len(b.Pre):
		return -1
	case len(a.Pre) > len(b.Pre):
		return 1
	}
	return 0
}

// validDate reports whether s is a calendar date written YYYY-MM-DD.
func validDate(s string) bool {
	t, err := time.Parse("2006-01-02", s)
	return err == nil && t.Format("2006-01-02") == s
}

// repoURL is the address of the repository, read from the link of the Unreleased section.
func (c *changelog) repoURL() string {
	for _, l := range c.Links {
		if l.Label == unreleased {
			if i := strings.Index(l.URL, "/compare/"); i > 0 {
				return l.URL[:i]
			}
			if i := strings.Index(l.URL, "/commits/"); i > 0 {
				return l.URL[:i]
			}
		}
	}
	return ""
}

// setLinks rewrites the reference definitions after a release: Unreleased compares the new tag with HEAD, the
// new version compares with the one before it (or points at its tag when it is the first), and the others stay.
func (c *changelog) setLinks(repo, version, previous string) {
	var out []link
	out = append(out, link{unreleased, repo + "/compare/v" + version + "...HEAD"})
	if previous == "" {
		out = append(out, link{version, repo + "/releases/tag/v" + version})
	} else {
		out = append(out, link{version, repo + "/compare/v" + previous + "...v" + version})
	}
	for _, l := range c.Links {
		if l.Label != unreleased && l.Label != version {
			out = append(out, l)
		}
	}
	c.Links = out
}
