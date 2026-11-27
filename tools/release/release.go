package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"text/template"
	"unicode/utf8"
)

// maxNotes is how long the notes of a release may be, in characters. GitHub refuses a body of more than 125,000.
const maxNotes = 120_000

//go:embed notes.md.tmpl
var notesTemplate string

// readLock returns "name version" of the browser that internal/bundled/browsers.lock.json pins, the build that a
// release embeds.
func readLock(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var l struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if l.Name == "" || l.Version == "" {
		return "", fmt.Errorf("%s: no name and version of the browser", path)
	}
	return l.Name + " " + l.Version, nil
}

// checkOptions say what else to hold the changelog to.
type checkOptions struct {
	// Version, when set, is the release that is about to be tagged: its section has to be the newest one.
	Version string
	// Browser, when set, is "name version" from the lock file: the newest release has to name it.
	Browser string
}

// check returns what is wrong with the changelog, one problem per line. An empty result is a changelog that the
// release can be made from.
func (c *changelog) check(o checkOptions) []string {
	var p []string
	add := func(format string, args ...any) { p = append(p, fmt.Sprintf(format, args...)) }

	if c.Sections[0].Version != unreleased {
		add("the first section has to be [%s], found [%s]", unreleased, c.Sections[0].Version)
	}
	seen := map[string]bool{}
	var prevV *semver
	var prevS section
	for i, s := range c.Sections {
		if seen[s.Version] {
			add("[%s] is there twice", s.Version)
		}
		seen[s.Version] = true
		if s.Version == unreleased {
			if i != 0 {
				add("[%s] has to be the first section", unreleased)
			}
			if s.Date != "" {
				add("[%s] has no date, found %s", unreleased, s.Date)
			}
			continue
		}
		v, err := parseSemver(s.Version)
		if err != nil {
			add("[%s]: %v", s.Version, err)
			continue
		}
		if s.Date == "" {
			add("[%s] has no date: write the heading as \"## [%s] - YYYY-MM-DD\"", s.Version, s.Version)
		} else if !validDate(s.Date) {
			add("[%s] has the date %s, which is not a day of the calendar", s.Version, s.Date)
		}
		if strings.TrimSpace(s.withoutBrowserLine()) == "" {
			add("[%s] has no notes", s.Version)
		}
		if prevV != nil {
			if compare(v, *prevV) >= 0 {
				add("[%s] stands below [%s] but is not older: the newest release comes first", s.Version, prevS.Version)
			}
			if s.Date != "" && prevS.Date != "" && s.Date > prevS.Date {
				add("[%s] is dated %s, after [%s] (%s) which is newer", s.Version, s.Date, prevS.Version, prevS.Date)
			}
		}
		prevV, prevS = &v, s
		if line := firstLineWith(s.Body, "embedded browser:"); line != "" {
			if _, ok := s.browser(); !ok {
				add("[%s]: the line %q is not of the form \"Embedded browser: chrome-headless-shell 158.0.8127.36\"", s.Version, line)
			}
		}
	}

	released := c.released()
	if len(released) > 0 {
		newest := released[0]
		got, ok := newest.browser()
		switch {
		case !ok:
			add("[%s], the newest release, needs the line \"Embedded browser: <name> <version>\" under its heading: the release feed and \"surfmonkey upgrade --check\" read it", newest.Version)
		case o.Browser != "" && got != o.Browser:
			add("[%s] says it embeds %q, but browsers.lock.json pins %q", newest.Version, got, o.Browser)
		}
	}
	if o.Version != "" {
		if _, err := parseSemver(o.Version); err != nil {
			add("%v", err)
		} else if _, _, ok := c.find(o.Version); !ok {
			add("there is no section [%s]: run \"release prepare -version %s\" and merge the result before tagging", o.Version, o.Version)
		} else if len(released) > 0 && released[0].Version != o.Version {
			add("[%s] is not the newest release in the changelog, which is [%s]", o.Version, released[0].Version)
		}
	}
	p = append(p, c.checkLinks()...)
	return p
}

// firstLineWith returns the first line of text whose lower-cased trimmed form starts with prefix.
func firstLineWith(text, prefix string) string {
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimLeft(strings.ToLower(l), " \t-*")
		t = strings.TrimPrefix(t, "**")
		if strings.HasPrefix(t, prefix) {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

// checkLinks holds the reference definitions to the sections: one for each, none without a section, all for
// one repository, and each comparing a release with the one before it.
func (c *changelog) checkLinks() []string {
	var p []string
	add := func(format string, args ...any) { p = append(p, fmt.Sprintf(format, args...)) }
	want := map[string]bool{}
	for _, s := range c.Sections {
		want[s.Version] = true
	}
	have := map[string]string{}
	for _, l := range c.Links {
		if _, dup := have[l.Label]; dup {
			add("the link [%s] is defined twice", l.Label)
		}
		have[l.Label] = l.URL
		if !want[l.Label] {
			add("the link [%s] is defined, but no section has that heading", l.Label)
		}
	}
	repo := c.repoURL()
	if _, ok := have[unreleased]; !ok {
		add("the link [%s] is missing at the end of the file", unreleased)
		return p
	}
	if repo == "" {
		add("the link [%s] has to be a /compare/ or /commits/ address of the repository", unreleased)
		return p
	}
	released := c.released()
	if len(released) == 0 {
		return p
	}
	if got, want := have[unreleased], repo+"/compare/v"+released[0].Version+"...HEAD"; got != want {
		add("the link [%s] is %s; it should compare the newest release with HEAD: %s", unreleased, got, want)
	}
	for i, s := range released {
		var want string
		if i+1 < len(released) {
			want = repo + "/compare/v" + released[i+1].Version + "...v" + s.Version
		} else {
			want = repo + "/releases/tag/v" + s.Version
		}
		got, ok := have[s.Version]
		switch {
		case !ok:
			add("the link [%s] is missing at the end of the file; it should be %s", s.Version, want)
		case got != want:
			add("the link [%s] is %s; it should be %s", s.Version, got, want)
		}
	}
	return p
}

// prepare turns the Unreleased section into the release of a version: the notes move under a new heading with
// the line that names the embedded browser, Unreleased is left empty and the links follow.
func (c *changelog) prepare(version, date, browser, repo string) error {
	v, err := parseSemver(version)
	if err != nil {
		return err
	}
	if !validDate(date) {
		return fmt.Errorf("%q is not a date written YYYY-MM-DD", date)
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9-]*\s+\d+(\.\d+){1,3}$`).MatchString(browser) {
		return fmt.Errorf("%q is not a browser written \"name version\", like chrome-headless-shell 158.0.8127.36", browser)
	}
	if _, _, ok := c.find(version); ok {
		return fmt.Errorf("[%s] is already in the changelog", version)
	}
	released := c.released()
	previous := ""
	if len(released) > 0 {
		newest, err := parseSemver(released[0].Version)
		if err != nil {
			return fmt.Errorf("[%s]: %w", released[0].Version, err)
		}
		if compare(v, newest) <= 0 {
			return fmt.Errorf("%s is not newer than the newest release, %s", version, released[0].Version)
		}
		previous = released[0].Version
	}
	idx := -1
	for i, s := range c.Sections {
		if s.Version == unreleased {
			idx = i
		}
	}
	if idx != 0 {
		return fmt.Errorf("the first section has to be [%s]", unreleased)
	}
	body := strings.TrimSpace(c.Sections[0].Body)
	if body == "" {
		return fmt.Errorf("[%s] is empty: there is nothing to release", unreleased)
	}
	if strings.TrimSpace(repo) == "" {
		repo = c.repoURL()
	}
	if repo == "" {
		return fmt.Errorf("the repository address is unknown: give it with -repo")
	}
	repo = strings.TrimRight(repo, "/")
	release := section{Version: version, Date: date, Body: "Embedded browser: " + browser + "\n\n" + body}
	c.Sections = append([]section{c.Sections[0], release}, c.Sections[1:]...)
	c.Sections[0].Body = ""
	c.setLinks(repo, version, previous)
	return nil
}

// notesOptions are what the body of a GitHub release is made of.
type notesOptions struct {
	Version string
	// Browser is "name version" from the lock file. The section of the version has to say the same.
	Browser string
	// Hashes is the Markdown table of the archives' hashes (go run ./tools/bundle hashes --format markdown).
	Hashes string
	// Commits is the list of the release's commits as Markdown (git-cliff), possibly empty.
	Commits string
	// Repo is "owner/name".
	Repo string
}

// notes renders the body of the GitHub release of a version: what the changelog says about it, the browser it
// embeds and the hashes of the archives, how to install and verify it, and the commits it is made of.
func (c *changelog) notes(o notesOptions) (string, error) {
	if _, err := parseSemver(o.Version); err != nil {
		return "", err
	}
	s, _, ok := c.find(o.Version)
	if !ok || s.Version == unreleased {
		return "", fmt.Errorf("the changelog has no section [%s]", o.Version)
	}
	got, ok := s.browser()
	if !ok {
		return "", fmt.Errorf("the [%s] section needs the line 'Embedded browser: %s', the build that browsers.lock.json pins", o.Version, o.Browser)
	}
	if got != o.Browser {
		return "", fmt.Errorf("the [%s] section needs the line 'Embedded browser: %s', the build that browsers.lock.json pins; it says %s", o.Version, o.Browser, got)
	}
	if o.Repo == "" || strings.Count(o.Repo, "/") != 1 {
		return "", fmt.Errorf("the repository is %q: give it as owner/name", o.Repo)
	}
	body := s.withoutBrowserLine()
	if body == "" {
		body = "Release v" + o.Version + ". See CHANGELOG.md for details."
	}
	tmpl, err := template.New("notes").Option("missingkey=error").Parse(notesTemplate)
	if err != nil {
		return "", err
	}
	owner := o.Repo[:strings.Index(o.Repo, "/")]
	var tail strings.Builder
	err = tmpl.Execute(&tail, map[string]string{
		"Version":    o.Version,
		"Browser":    o.Browser,
		"Hashes":     strings.TrimRight(o.Hashes, "\n"),
		"Repo":       o.Repo,
		"RepoLower":  strings.ToLower(o.Repo),
		"OwnerLower": strings.ToLower(owner),
	})
	if err != nil {
		return "", err
	}
	head := body + "\n\n" + tail.String()
	commits := strings.TrimSpace(o.Commits)
	if commits == "" {
		return head, nil
	}
	compareURL := "https://github.com/" + o.Repo + "/commits/v" + o.Version
	released := c.released()
	for i, r := range released {
		if r.Version == o.Version && i+1 < len(released) {
			compareURL = "https://github.com/" + o.Repo + "/compare/v" + released[i+1].Version + "...v" + o.Version
		}
	}
	list := head + "\n### Commits\n\n" + commits + "\n"
	if strings.Contains(compareURL, "/compare/") {
		list += "\n**Full changelog**: " + compareURL + "\n"
	}
	if utf8.RuneCountInString(list) > maxNotes {
		// The first release of a project can have more commits than a release page can hold.
		return head + "\n### Commits\n\nThis release has more commits than a release page can show. They are listed at " + compareURL + "\n", nil
	}
	return list, nil
}

// browserHeading starts the part of the release notes that no longer comes from the changelog.
const browserHeading = "\n### Embedded browser\n"

// resync gives a published release body the changelog's current words about the version: what the changelog
// wrote, everything before the "### Embedded browser" heading, is replaced, and the rest (the hashes, how to
// install and verify, the commits) stays as it was published, since only the build that made the release can
// say it.
func (c *changelog) resync(version, published string) (string, error) {
	s, _, ok := c.find(version)
	if !ok || s.Version == unreleased {
		return "", fmt.Errorf("the changelog has no section [%s]", version)
	}
	published = strings.ReplaceAll(published, "\r\n", "\n")
	i := strings.Index(published, browserHeading)
	if i < 0 {
		return "", fmt.Errorf("the published notes have no \"### Embedded browser\" heading, so they were not written by this tool")
	}
	body := s.withoutBrowserLine()
	if body == "" {
		body = "Release v" + version + ". See CHANGELOG.md for details."
	}
	return body + "\n\n" + published[i+1:], nil
}
