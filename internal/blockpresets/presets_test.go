package blockpresets

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// groups returns the entries of the embedded list, one slice for every run of lines between comments and blank lines.
func groups(t *testing.T) [][]string {
	t.Helper()
	var out [][]string
	var cur []string
	for _, line := range strings.Split(trackersFile, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			if len(cur) > 0 {
				out = append(out, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

var hostEntry = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(/[^\s]*|\?[^\s]*)?$`)

func hostOf(entry string) string {
	if i := strings.IndexAny(entry, "/?"); i >= 0 {
		return entry[:i]
	}
	return entry
}

func TestListIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	var bare []string
	total := 0
	for _, g := range groups(t) {
		if !sort.StringsAreSorted(g) {
			t.Errorf("a group of the list is not in order: %v", g)
		}
		for _, e := range g {
			total++
			if !hostEntry.MatchString(e) {
				t.Errorf("%q is not a host or a host with a path", e)
			}
			if seen[e] {
				t.Errorf("%q is on the list twice", e)
			}
			seen[e] = true
			if e == hostOf(e) {
				bare = append(bare, e)
			}
		}
	}
	if total < 150 {
		t.Errorf("the list has %d entries, which is fewer than it should", total)
	}
	// An entry that a shorter one already covers does nothing but make the pattern list longer, which every
	// request on every page pays for.
	for _, e := range slices.Concat(bare) {
		for _, other := range bare {
			if e != other && strings.HasSuffix(e, "."+other) {
				t.Errorf("%q is covered by %q", e, other)
			}
		}
	}
	for e := range seen {
		if e == hostOf(e) {
			continue
		}
		for _, other := range bare {
			if h := hostOf(e); h == other || strings.HasSuffix(h, "."+other) {
				t.Errorf("%q is covered by %q", e, other)
			}
		}
	}
}

// What the list must leave alone however much it tracks: a page that loses these does not look right or work, and
// a navigation to the site itself would be refused. An entry may be a subdomain of one of them (the tracking host
// of a company) or a path on a host of one of them, but never the domain itself or something above it.
func TestListLeavesTheRestOfTheWebAlone(t *testing.T) {
	protected := []string{
		"google.com", "gstatic.com", "googleapis.com", "googleusercontent.com", "youtube.com", "ytimg.com",
		"facebook.com", "facebook.net", "fbcdn.net", "twitter.com", "twimg.com", "x.com", "linkedin.com", "licdn.com",
		"cloudflare.com", "cloudflare.net", "cloudfront.net", "akamaihd.net", "akamai.net", "fastly.net", "jsdelivr.net",
		"unpkg.com", "bootstrapcdn.com", "fontawesome.com", "typekit.net", "paypal.com", "stripe.com", "recaptcha.net",
		"hcaptcha.com", "vimeo.com", "wp.com", "wordpress.com", "github.com", "githubusercontent.com", "microsoft.com",
		"bing.com", "live.com", "apple.com", "amazon.com", "amazonaws.com", "yahoo.com", "mail.ru", "yandex.ru",
		"yandex.com", "baidu.com", "pinterest.com", "pinimg.com", "reddit.com", "redditstatic.com", "tiktok.com",
		"snapchat.com", "quora.com", "hubspot.com", "marketo.net", "klaviyo.com", "optimizely.com", "segment.com",
		"mixpanel.com", "amplitude.com", "hotjar.com", "fullstory.com", "newrelic.com", "criteo.com", "taboola.com",
		"outbrain.com", "doubleverify.com", "permutive.com", "sharethis.com", "statcounter.com", "chartbeat.com",
		"parsely.com", "abtasty.com", "pardot.com", "doubleclick.com", "adobe.com", "oracle.com", "salesforce.com",
	}
	for _, g := range groups(t) {
		for _, e := range g {
			h := hostOf(e)
			for _, p := range protected {
				if e == h && (h == p || strings.HasSuffix(p, "."+h)) {
					t.Errorf("%q would block %q itself", e, p)
				}
			}
		}
	}
}

// match is the wildcard matching of Chromium's URL blocking: * stands for any run of characters and ? for one.
func match(pattern, s string) bool {
	if pattern == "" {
		return s == ""
	}
	switch pattern[0] {
	case '*':
		for i := 0; i <= len(s); i++ {
			if match(pattern[1:], s[i:]) {
				return true
			}
		}
		return false
	case '?':
		return s != "" && match(pattern[1:], s[1:])
	}
	return s != "" && s[0] == pattern[0] && match(pattern[1:], s[1:])
}

func blocked(patterns []string, url string) bool {
	for _, p := range patterns {
		if match(p, url) {
			return true
		}
	}
	return false
}

func TestPatterns(t *testing.T) {
	p, ok := Lookup("no-trackers")
	if !ok {
		t.Fatal("no no-trackers preset")
	}
	patterns := p.Patterns()
	for _, want := range []string{"https://doubleclick.net/*", "http://doubleclick.net/*", "https://*.doubleclick.net/*", "http://*.doubleclick.net/*"} {
		if !slices.Contains(patterns, want) {
			t.Errorf("a host should give the host and its subdomains, for http and https; %q is missing", want)
		}
	}
	for _, want := range []string{"https://connect.facebook.net/*/fbevents.js*", "http://connect.facebook.net/*/fbevents.js*"} {
		if !slices.Contains(patterns, want) {
			t.Errorf("an entry with a path should give that path of that host, to the end of the query; %q is missing", want)
		}
	}
	if !slices.Contains(patterns, "https://www.facebook.com/tr?id=*") || !slices.Contains(patterns, "https://www.facebook.com/tr/*") {
		t.Error("an entry that ends in a wildcard should be left as it is")
	}
	for _, pat := range patterns {
		if !strings.HasPrefix(pat, "https://") && !strings.HasPrefix(pat, "http://") {
			t.Errorf("%q does not start with its scheme", pat)
		}
	}
	for _, c := range []struct {
		url  string
		want bool
	}{
		{"https://www.google-analytics.com/g/collect?v=2&tid=G-1", true},
		{"https://google-analytics.com/analytics.js", true},
		{"http://ad.doubleclick.net/ddm/trackimp/N1234.5;sz=1x1", true},
		{"https://stats.g.doubleclick.net/j/collect", true},
		{"https://connect.facebook.net/en_US/fbevents.js?v=2.9", true},
		{"https://www.facebook.com/tr/?id=1&ev=PageView", true},
		{"https://www.facebook.com/tr?id=1&ev=PageView", true},
		{"https://s.pinimg.com/ct/core.js", true},
		{"https://rs.fullstory.com/rec/page", true},
		{"https://analytics.google.com/g/collect?v=2", true},
		{"https://example.com/", false},
		{"https://notgoogle-analytics.com/", false},
		{"https://example.com/?next=https://google-analytics.com/", false},
		{"https://example.com/analytics.js?host=doubleclick.net", false},
		{"https://www.facebook.com/", false},
		{"https://www.facebook.com/trending", false},
		{"https://connect.facebook.net/en_US/sdk.js", false},
		{"https://s.pinimg.com/images/logo.png", false},
		{"https://analytics.google.com/analytics/web/", false},
		{"https://fonts.googleapis.com/css?family=Inter", false},
		{"https://www.gstatic.com/charts/loader.js", false},
		{"https://cdn.jsdelivr.net/npm/vue", false},
		{"https://mixpanel.com/", false},
		{"https://www.hotjar.com/", false},
	} {
		if got := blocked(patterns, c.url); got != c.want {
			t.Errorf("%s: blocked is %v, want %v", c.url, got, c.want)
		}
	}
}

func TestFastTextBlocksOnlyWhatTheTextDoesNotNeed(t *testing.T) {
	p, ok := Lookup("fast-text")
	if !ok {
		t.Fatal("no fast-text preset")
	}
	if !slices.Equal(p.ResourceTypes, []string{"Image", "Media", "Font"}) {
		t.Errorf("fast-text blocks %v; stylesheets and scripts decide what the text of a page is and stay", p.ResourceTypes)
	}
	if len(p.Hosts) != 0 || len(p.Patterns()) != 0 {
		t.Error("fast-text blocks by type and not by host")
	}
}

func TestLookupAndResolve(t *testing.T) {
	for _, name := range []string{"no-trackers", "No Trackers", " NO_TRACKERS ", "no_trackers"} {
		if p, ok := Lookup(name); !ok || p.Name != "no-trackers" {
			t.Errorf("Lookup(%q) = %q, %v", name, p.Name, ok)
		}
	}
	if _, ok := Lookup("no-ads"); ok {
		t.Error("a preset nobody wrote was found")
	}
	got, err := Normalize([]string{"No Trackers", "fast-text", "no_trackers"})
	if err != nil || !slices.Equal(got, []string{"no-trackers", "fast-text"}) {
		t.Errorf("Normalize = %v, %v; want each once, in the order given", got, err)
	}
	if got, err := Normalize(nil); err != nil || len(got) != 0 {
		t.Errorf("Normalize(nil) = %v, %v", got, err)
	}
	_, err = Resolve([]string{"fast-text", "ads"})
	if err == nil || !strings.Contains(err.Error(), `"ads"`) || !strings.Contains(err.Error(), "fast-text, no-trackers") {
		t.Errorf("an unknown name should be named together with the names there are: %v", err)
	}
}

func TestResultsAreCopies(t *testing.T) {
	a := All()
	a[0].Name = "changed"
	a[1].Hosts[0] = "changed.example"
	a[0].ResourceTypes[0] = "Script"
	if b := All(); b[0].Name != "fast-text" || b[1].Hosts[0] == "changed.example" || b[0].ResourceTypes[0] != "Image" {
		t.Error("changing what All returned changed the presets")
	}
	p, _ := Lookup("no-trackers")
	p.Hosts[0] = "changed.example"
	if q, _ := Lookup("no-trackers"); q.Hosts[0] == "changed.example" {
		t.Error("changing what Lookup returned changed the preset")
	}
}

func TestParseHosts(t *testing.T) {
	got := parseHosts("# a comment\n\nexample.test\nads.example.test/x/* # and a comment after it\n  spaced.test  \n")
	if want := []string{"example.test", "ads.example.test/x/*", "spaced.test"}; !slices.Equal(got, want) {
		t.Errorf("parseHosts = %v, want %v", got, want)
	}
	for _, bad := range []string{"Example.test", "https://example.test", "two words"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%q was taken for an entry", bad)
				}
			}()
			parseHosts(bad)
		}()
	}
}
