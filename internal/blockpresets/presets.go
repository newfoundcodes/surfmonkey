// Package blockpresets holds the named sets of requests that a page can be told to refuse: what a request for text
// has no use for (fast-text) and what exists to advertise to people and to follow them (no-trackers).
//
// A preset is what blockUrls and blockResourceTypes already take, under a name. The URL patterns are the ones
// that Network.setBlockedURLs matches inside the browser, so a blocked request never leaves it; the resource types
// become an interception rule.
package blockpresets

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"
)

//go:embed trackers.txt
var trackersFile string

// Preset is a named set of blocked requests.
type Preset struct {
	Name          string   `json:"name" doc:"Preset name, as blockPresets takes it." example:"no-trackers"`
	Description   string   `json:"description" doc:"What the preset blocks."`
	ResourceTypes []string `json:"resourceTypes,omitempty" doc:"Resource types the preset blocks on every page that uses it."`
	Hosts         []string `json:"hosts,omitempty" doc:"Hosts the preset blocks. A bare host stands for the host and its subdomains; an entry with a path stands for that path of that host."`
}

// Patterns returns the URL patterns of the preset in the syntax of blockUrls, for http and https: a bare host
// gives the host and, with a dot before it, its subdomains; an entry with a path gives that path of that host, to
// the end of the query. Every pattern starts with its scheme and not with a wildcard, so that it matches a URL that
// is addressed to the host and not one that only mentions it, and so that the browser can tell most requests apart
// from the first characters.
func (p Preset) Patterns() []string {
	out := make([]string, 0, 4*len(p.Hosts))
	for _, h := range p.Hosts {
		if strings.ContainsAny(h, "/?") {
			tail := ""
			if !strings.HasSuffix(h, "*") {
				tail = "*"
			}
			out = append(out, "https://"+h+tail, "http://"+h+tail)
			continue
		}
		out = append(out, "https://"+h+"/*", "http://"+h+"/*", "https://*."+h+"/*", "http://*."+h+"/*")
	}
	return out
}

var presets = []Preset{
	{
		Name:          "fast-text",
		Description:   "Images, media and fonts, which a request for the text of a page has no use for. Stylesheets and scripts still load, because what the text of a page is can depend on them.",
		ResourceTypes: []string{"Image", "Media", "Font"},
	},
	{
		Name:        "no-trackers",
		Description: "Advertising, analytics, tag manager, session recording and tracking pixel hosts from a list that comes with Surfmonkey. Hosts that a page needs to look right or to work (content delivery networks, fonts, maps, video, payments, captchas, consent banners, chat) are not on it.",
		Hosts:       parseHosts(trackersFile),
	},
}

// parseHosts reads the entries of a list: one a line, empty lines and lines that start with # are skipped, and so is
// a comment after an entry. It panics on an entry that is not a host (the list is part of the program and a test
// holds it to what an entry may be).
func parseHosts(list string) []string {
	var out []string
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSpace(line)
		if i := strings.Index(line, " #"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.ContainsAny(line, " \t") || strings.Contains(line, "://") || line != strings.ToLower(line) {
			panic(fmt.Sprintf("blockpresets: %q is not a host entry", line))
		}
		out = append(out, line)
	}
	return out
}

// clone returns a preset that shares nothing with the one it was made from.
func clone(p Preset) Preset {
	p.ResourceTypes = append([]string(nil), p.ResourceTypes...)
	p.Hosts = append([]string(nil), p.Hosts...)
	return p
}

// All returns every preset.
func All() []Preset {
	out := make([]Preset, len(presets))
	for i, p := range presets {
		out[i] = clone(p)
	}
	return out
}

// Names returns the names of the presets.
func Names() []string {
	out := make([]string, len(presets))
	for i, p := range presets {
		out[i] = p.Name
	}
	return out
}

// Lookup finds a preset by name, ignoring case and treating spaces and underscores as hyphens.
func Lookup(name string) (Preset, bool) {
	n := canonical(name)
	for _, p := range presets {
		if p.Name == n {
			return clone(p), true
		}
	}
	return Preset{}, false
}

func canonical(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.ReplaceAll(n, " ", "-")
	return strings.ReplaceAll(n, "_", "-")
}

// Resolve returns the presets with these names, in the order given and each once. A name that no preset has is an
// error that says which names there are.
func Resolve(names []string) ([]Preset, error) {
	var out []Preset
	seen := map[string]bool{}
	for _, n := range names {
		p, ok := Lookup(n)
		if !ok {
			avail := Names()
			sort.Strings(avail)
			return nil, fmt.Errorf("unknown block preset %q (available: %s)", n, strings.Join(avail, ", "))
		}
		if !seen[p.Name] {
			seen[p.Name] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// Normalize returns the canonical names of the presets with these names, in the order given and each once, or the
// error that Resolve gives.
func Normalize(names []string) ([]string, error) {
	ps, err := Resolve(names)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Name
	}
	return out, nil
}
