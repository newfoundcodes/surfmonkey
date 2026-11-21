package upgrade

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
)

// atomNS is the namespace of every Atom document.
const atomNS = "http://www.w3.org/2005/Atom"

// Release is one entry of the release feed.
type Release struct {
	Version    string `json:"version"`
	Title      string `json:"title,omitempty"`
	Date       string `json:"date,omitempty"` // YYYY-MM-DD
	URL        string `json:"url,omitempty"`
	Browser    string `json:"browser,omitempty"` // the embedded browser, such as "chrome-headless-shell 158.0.8127.36"
	Prerelease bool   `json:"prerelease,omitempty"`

	v semver
}

type atomFeed struct {
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title      string         `xml:"title"`
	ID         string         `xml:"id"`
	Updated    string         `xml:"updated"`
	Published  string         `xml:"published"`
	Content    string         `xml:"content"`
	Summary    string         `xml:"summary"`
	Links      []atomLink     `xml:"link"`
	Categories []atomCategory `xml:"category"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

type atomCategory struct {
	Term   string `xml:"term,attr"`
	Scheme string `xml:"scheme,attr"`
	Label  string `xml:"label,attr"`
}

// browserSchemeSuffix ends the scheme of the Atom category that names the
// browser a release embeds (<site>/embedded-browser). The site's feed, built
// from CHANGELOG.md, writes one for every release whose section has an
// "Embedded browser:" line; only the end of the scheme is compared so that a
// feed built for a fork or a mirror is read the same way.
const browserSchemeSuffix = "/embedded-browser"

var (
	versionRe = regexp.MustCompile(`(?i)\bv?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)`)
	// The notes of a release name the browser as "Embedded browser: chrome-headless-shell 158.0.8127.36"
	// (the changelog) or "embeds Chrome for Testing `chrome-headless-shell 158.0.8127.36`" (the GitHub release).
	browserRe = regexp.MustCompile(`(?i)(?:embedded browser:?|chrome for testing)\s*[` + "`" + `"']?\s*(chrome(?:-headless-shell)?)\s+(\d+\.\d+\.\d+\.\d+)`)
	tagRe     = regexp.MustCompile(`<[^>]*>`)
	dateRe    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
)

// ParseFeed reads an Atom feed of releases. Entries that name no version are
// skipped. The releases come back newest first. A document that is not an
// Atom feed (an HTML page from a captive portal or an error page that was
// answered with a 200) is an error, so it is never mistaken for a feed with
// no releases.
func ParseFeed(data []byte) ([]Release, error) {
	root, err := rootElement(data)
	if err != nil {
		return nil, errors.New("not an Atom feed: the document is not XML")
	}
	if root.Local != "feed" || root.Space != atomNS {
		return nil, fmt.Errorf("not an Atom feed: the document starts with <%s>", root.Local)
	}
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("not a valid Atom feed: %w", err)
	}
	var out []Release
	for _, e := range feed.Entries {
		r, ok := entryRelease(e)
		if ok {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].v.compare(out[j].v) > 0 })
	return out, nil
}

// rootElement is the name of the first element of an XML document.
func rootElement(data []byte) (xml.Name, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return xml.Name{}, err
		}
		if start, ok := tok.(xml.StartElement); ok {
			return start.Name, nil
		}
	}
}

func entryRelease(e atomEntry) (Release, bool) {
	var v semver
	var text string
	for _, candidate := range []string{e.Title, e.ID, firstLink(e)} {
		if m := versionRe.FindStringSubmatch(candidate); m != nil {
			if parsed, ok := parseSemver(m[1]); ok {
				v, text = parsed, m[1]
				break
			}
		}
	}
	if text == "" {
		return Release{}, false
	}
	r := Release{Version: text, Title: strings.TrimSpace(e.Title), URL: firstLink(e), Prerelease: v.prerelease(), v: v}
	for _, d := range []string{e.Published, e.Updated} {
		if m := dateRe.FindString(strings.TrimSpace(d)); m != "" {
			r.Date = m
			break
		}
	}
	for _, c := range e.Categories {
		if strings.HasSuffix(c.Scheme, browserSchemeSuffix) {
			r.Browser = strings.Join(strings.Fields(firstNonEmpty(c.Term, c.Label)), " ")
		}
	}
	if r.Browser == "" {
		notes := html.UnescapeString(tagRe.ReplaceAllString(html.UnescapeString(e.Content+" "+e.Summary), " "))
		if m := browserRe.FindStringSubmatch(notes); m != nil {
			r.Browser = m[1] + " " + m[2]
		}
	}
	return r, true
}

// firstLink prefers the alternate link of an entry.
func firstLink(e atomEntry) string {
	for _, l := range e.Links {
		if l.Rel == "" || l.Rel == "alternate" {
			return l.Href
		}
	}
	if len(e.Links) > 0 {
		return e.Links[0].Href
	}
	return ""
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
