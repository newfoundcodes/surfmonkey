package upgrade

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSemverOrder(t *testing.T) {
	// In increasing order, as semver.org lists them.
	ordered := []string{"0.0.1", "0.9.0", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.2.0", "1.10.0", "2.0.0"}
	for i, a := range ordered {
		av, ok := parseSemver(a)
		if !ok {
			t.Fatalf("%s does not parse", a)
		}
		for j, b := range ordered {
			bv, _ := parseSemver(b)
			want := 0
			switch {
			case i < j:
				want = -1
			case i > j:
				want = 1
			}
			if got := av.compare(bv); got != want {
				t.Errorf("compare(%s, %s) = %d, want %d", a, b, got, want)
			}
		}
	}
}

func TestSemverParse(t *testing.T) {
	for _, tc := range []struct {
		in                  string
		major, minor, patch uint64
		pre                 string
	}{
		{"1.2.3", 1, 2, 3, ""},
		{"v1.2.3", 1, 2, 3, ""},
		{"V1.2.3", 1, 2, 3, ""},
		{" 1.2.3 ", 1, 2, 3, ""},
		{"1.2.3+build.5", 1, 2, 3, ""},
		{"1.2.3-rc.1+b", 1, 2, 3, "rc.1"},
		{"0.0.0-dev", 0, 0, 0, "dev"},
		{"10.20.30-alpha-1.0", 10, 20, 30, "alpha-1.0"},
	} {
		v, ok := parseSemver(tc.in)
		if !ok {
			t.Errorf("%q should parse", tc.in)
			continue
		}
		if v.major != tc.major || v.minor != tc.minor || v.patch != tc.patch || strings.Join(v.pre, ".") != tc.pre {
			t.Errorf("%q parsed as %+v", tc.in, v)
		}
	}
	for _, in := range []string{"", "1", "1.2", "1.2.3.4", "01.2.3", "1.02.3", "a.b.c", "1.2.x", "1.2.3-", "1.2.3-a..b", "1.2.3-é", "-1.2.3", "dev", "(devel)", "18446744073709551616.0.0"} {
		if _, ok := parseSemver(in); ok {
			t.Errorf("%q must not parse", in)
		}
	}
	a, _ := parseSemver("1.2.3+one")
	b, _ := parseSemver("1.2.3+two")
	if a.compare(b) != 0 {
		t.Error("build metadata takes no part in comparisons")
	}
}

// siteFeed is what docs/src/pages/feed.xml.ts writes: the newest release
// first, the browser as an Atom category.
const siteFeed = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Surfmonkey releases</title>
  <id>https://surfmonkey.newfoundcodes.com/feed.xml</id>
  <updated>2026-12-01T00:00:00Z</updated>
  <entry>
    <title>Surfmonkey 1.1.0</title>
    <id>https://surfmonkey.newfoundcodes.com/releases/1.1.0</id>
    <link href="https://surfmonkey.newfoundcodes.com/project/changelog/#110-2026-12-01"/>
    <updated>2026-12-01T00:00:00Z</updated>
    <category scheme="https://surfmonkey.newfoundcodes.com/embedded-browser" term="chrome-headless-shell 159.0.8200.4"/>
    <content type="text">notes</content>
  </entry>
  <entry>
    <title>Surfmonkey 1.1.0-rc.1</title>
    <id>https://surfmonkey.newfoundcodes.com/releases/1.1.0-rc.1</id>
    <link href="https://surfmonkey.newfoundcodes.com/project/changelog/#110-rc1-2026-11-28"/>
    <updated>2026-11-28T00:00:00Z</updated>
    <content type="text">notes</content>
  </entry>
  <entry>
    <title>Surfmonkey 1.0.0</title>
    <id>https://surfmonkey.newfoundcodes.com/releases/1.0.0</id>
    <link href="https://surfmonkey.newfoundcodes.com/project/changelog/#100-2026-11-21"/>
    <updated>2026-11-21T00:00:00Z</updated>
    <category scheme="https://surfmonkey.newfoundcodes.com/embedded-browser" term="chrome-headless-shell 158.0.8127.36"/>
    <content type="text">notes</content>
  </entry>
</feed>`

// githubFeed is the shape of https://github.com/<owner>/<repo>/releases.atom:
// tag ids, v-prefixed titles and the notes as escaped HTML.
const githubFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en-US">
  <id>tag:github.com,2008:https://github.com/newfoundcodes/surfmonkey/releases</id>
  <title>Release notes from surfmonkey</title>
  <entry>
    <id>tag:github.com,2008:Repository/1/v0.2.0</id>
    <updated>2026-12-02T10:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/newfoundcodes/surfmonkey/releases/tag/v0.2.0"/>
    <title>Surfmonkey v0.2.0</title>
    <content type="html">&lt;h3&gt;Embedded browser&lt;/h3&gt;&lt;p&gt;Every binary embeds Chrome for Testing &lt;code&gt;chrome-headless-shell 160.0.8300.1&lt;/code&gt;; no installation is required.&lt;/p&gt;</content>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/1/v0.1.0</id>
    <updated>2026-11-30T10:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/newfoundcodes/surfmonkey/releases/tag/v0.1.0"/>
    <title>First release</title>
    <content type="html">&lt;p&gt;Nothing about a browser here.&lt;/p&gt;</content>
  </entry>
</feed>`

func TestParseFeedOfTheSite(t *testing.T) {
	rs, err := ParseFeed([]byte(siteFeed))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(rs))
	for _, r := range rs {
		got = append(got, r.Version)
	}
	if strings.Join(got, " ") != "1.1.0 1.1.0-rc.1 1.0.0" {
		t.Fatalf("versions, newest first: %v", got)
	}
	latest := rs[0]
	if latest.Date != "2026-12-01" || latest.Browser != "chrome-headless-shell 159.0.8200.4" || latest.Prerelease || !strings.Contains(latest.URL, "#110-2026-12-01") || latest.Title != "Surfmonkey 1.1.0" {
		t.Errorf("latest: %+v", latest)
	}
	if !rs[1].Prerelease || rs[1].Browser != "" {
		t.Errorf("the release candidate is a pre-release without a browser: %+v", rs[1])
	}
	if rs[2].Browser != "chrome-headless-shell 158.0.8127.36" {
		t.Errorf("1.0.0 browser: %q", rs[2].Browser)
	}
}

func TestParseFeedOfGitHub(t *testing.T) {
	rs, err := ParseFeed([]byte(githubFeed))
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || rs[0].Version != "0.2.0" || rs[1].Version != "0.1.0" {
		t.Fatalf("%+v", rs)
	}
	if rs[0].Browser != "chrome-headless-shell 160.0.8300.1" {
		t.Errorf("the browser is read from the notes: %q", rs[0].Browser)
	}
	if rs[1].Browser != "" {
		t.Errorf("a release that names no browser has none: %q", rs[1].Browser)
	}
	if rs[0].URL != "https://github.com/newfoundcodes/surfmonkey/releases/tag/v0.2.0" || rs[0].Date != "2026-12-02" {
		t.Errorf("url and date: %+v", rs[0])
	}
	// The version of the second entry is in its link, not in its title.
	if rs[1].Title != "First release" {
		t.Errorf("title %q", rs[1].Title)
	}
}

func TestParseFeedSkipsEntriesWithoutAVersionAndRejectsOtherDocuments(t *testing.T) {
	rs, err := ParseFeed([]byte(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><title>Hello</title><id>x</id></entry></feed>`))
	if err != nil || len(rs) != 0 {
		t.Errorf("an entry without a version is skipped: %v %v", rs, err)
	}
	rs, err = ParseFeed([]byte(`<feed xmlns="http://www.w3.org/2005/Atom"><title>No releases yet</title></feed>`))
	if err != nil || len(rs) != 0 {
		t.Errorf("a feed without entries is a feed with no releases: %v %v", rs, err)
	}
	for _, tc := range []struct{ name, doc, want string }{
		{"json", `{"json": true}`, "document is not XML"},
		{"empty", ``, "document is not XML"},
		{"html", "<!DOCTYPE html><html><body>Sign in to the Wi-Fi</body></html>", "starts with <html>"},
		{"rss", `<rss version="2.0"><channel><item><title>Surfmonkey 1.0.0</title></item></channel></rss>`, "starts with <rss>"},
		{"feed in another namespace", `<feed xmlns="urn:other"><entry><title>Surfmonkey 1.0.0</title></entry></feed>`, "starts with <feed>"},
		{"truncated", `<feed xmlns="http://www.w3.org/2005/Atom"><entry><title>Surfmonkey 1.0.0</title>`, "not a valid Atom feed"},
	} {
		if _, err := ParseFeed([]byte(tc.doc)); err == nil || !strings.Contains(err.Error(), "not a") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want an error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}

func release(version string) Release {
	v, _ := parseSemver(version)
	return Release{Version: version, Prerelease: v.prerelease(), v: v}
}

func releases(versions ...string) []Release {
	out := make([]Release, len(versions))
	for i, v := range versions {
		out[i] = release(v)
	}
	return out
}

func TestCompare(t *testing.T) {
	feed := releases("1.2.0", "1.1.1", "1.1.0", "1.0.0") // newest first
	for _, tc := range []struct {
		name      string
		installed string
		releases  []Release
		pre       bool
		status    Status
		latest    string
		behind    string
	}{
		{"current", "1.2.0", feed, false, Current, "1.2.0", ""},
		{"current with a v and build metadata", "v1.2.0+abc", feed, false, Current, "1.2.0", ""},
		{"one behind", "1.1.1", feed, false, Available, "1.2.0", "1.2.0"},
		{"three behind, oldest first", "1.0.0", feed, false, Available, "1.2.0", "1.1.0 1.1.1 1.2.0"},
		{"ahead of the feed", "1.3.0", feed, false, Ahead, "1.2.0", ""},
		{"development build", "0.0.0-dev", feed, false, Development, "1.2.0", ""},
		{"go pseudo-version", "0.0.0-20261121120000-abcdef123456", feed, false, Development, "1.2.0", ""},
		{"unreadable version", "(devel)", feed, false, Development, "1.2.0", ""},
		{"no releases", "1.0.0", nil, false, None, "", ""},
		{"no releases, development build", "0.0.0-dev", nil, false, Development, "", ""},
		{"pre-releases are left out", "1.0.0", releases("1.1.0-rc.1", "1.0.0"), false, Current, "1.0.0", ""},
		{"pre-releases on request", "1.0.0", releases("1.1.0-rc.1", "1.0.0"), true, Available, "1.1.0-rc.1", "1.1.0-rc.1"},
		{"a pre-release looks at pre-releases", "1.1.0-rc.1", releases("1.1.0-rc.2", "1.0.0"), false, Available, "1.1.0-rc.2", "1.1.0-rc.2"},
		{"a pre-release is behind the release it leads to", "1.1.0-rc.2", releases("1.1.0", "1.0.0"), false, Available, "1.1.0", "1.1.0"},
		{"only pre-releases and not asked", "1.0.0", releases("1.1.0-rc.1"), false, None, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Compare(tc.installed, tc.releases, tc.pre)
			if got.Status != tc.status {
				t.Errorf("status %q, want %q", got.Status, tc.status)
			}
			latest := ""
			if got.Latest != nil {
				latest = got.Latest.Version
			}
			if latest != tc.latest {
				t.Errorf("latest %q, want %q", latest, tc.latest)
			}
			behind := make([]string, 0, len(got.Behind))
			for _, r := range got.Behind {
				behind = append(behind, r.Version)
			}
			if strings.Join(behind, " ") != tc.behind {
				t.Errorf("behind %v, want %q", behind, tc.behind)
			}
			if got.Installed != tc.installed {
				t.Errorf("installed %q", got.Installed)
			}
		})
	}
}

func TestFetchHTTP(t *testing.T) {
	var gotAgent, gotAccept string
	mux := http.NewServeMux()
	mux.HandleFunc("/feed.xml", func(w http.ResponseWriter, r *http.Request) {
		gotAgent, gotAccept = r.UserAgent(), r.Header.Get("Accept")
		_, _ = w.Write([]byte(siteFeed))
	})
	mux.HandleFunc("/moved.xml", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/feed.xml", http.StatusFound) })
	mux.HandleFunc("/missing.xml", http.NotFound)
	mux.HandleFunc("/huge.xml", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", maxFeedBytes+10)))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	data, err := Fetch(context.Background(), srv.Client(), srv.URL+"/feed.xml", "surfmonkey/1.0.0")
	if err != nil || string(data) != siteFeed {
		t.Fatalf("fetch: %v", err)
	}
	if gotAgent != "surfmonkey/1.0.0" || !strings.Contains(gotAccept, "application/atom+xml") {
		t.Errorf("request: agent %q accept %q", gotAgent, gotAccept)
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/moved.xml", ""); err != nil {
		t.Errorf("a redirect is followed: %v", err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/missing.xml", ""); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a 404 is an error that names the status: %v", err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/huge.xml", ""); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("a huge feed is refused: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/feed.xml", ""); err == nil {
		t.Error("a cancelled context stops the request")
	}
}

func TestFetchFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "feed.xml")
	if err := os.WriteFile(path, []byte(githubFeed), 0o600); err != nil {
		t.Fatal(err)
	}
	slashed := filepath.ToSlash(path)
	for _, source := range []string{path, "file://" + slashed, "file:///" + strings.TrimPrefix(slashed, "/")} {
		data, err := Fetch(context.Background(), nil, source, "")
		if err != nil || string(data) != githubFeed {
			t.Errorf("%s: %v", source, err)
		}
	}
	if _, err := Fetch(context.Background(), nil, filepath.Join(t.TempDir(), "absent.xml"), ""); err == nil || !strings.Contains(err.Error(), "absent.xml") {
		t.Errorf("a missing file names itself: %v", err)
	}
}

func TestHint(t *testing.T) {
	for _, tc := range []struct {
		exe       string
		goos      string
		container bool
		want      string
	}{
		{"/usr/bin/surfmonkey", "linux", true, "docker pull"},
		{"/usr/bin/surfmonkey", "linux", false, "apt install --only-upgrade surfmonkey"},
		{"/usr/bin/surfmonkey", "linux", false, "dnf upgrade surfmonkey"},
		{"/opt/homebrew/bin/surfmonkey", "darwin", false, "brew upgrade surfmonkey"},
		{"/usr/local/Cellar/surfmonkey/1.0.0/bin/surfmonkey", "darwin", false, "brew upgrade surfmonkey"},
		{"/usr/local/bin/surfmonkey", "darwin", false, "installer -pkg"},
		{`C:\Program Files\Surfmonkey\surfmonkey.exe`, "windows", false, ".msi"},
		{"/home/ann/go/bin/surfmonkey", "linux", false, "go install github.com/newfoundcodes/surfmonkey/cmd/surfmonkey@latest"},
		{"/srv/tools/surfmonkey", "linux", false, "replace the binary"},
		{`D:\tools\surfmonkey.exe`, "windows", false, "replace the binary"},
	} {
		if got := Hint(tc.exe, tc.goos, tc.container); !strings.Contains(got, tc.want) {
			t.Errorf("Hint(%q, %s, %v) = %q, want it to contain %q", tc.exe, tc.goos, tc.container, got, tc.want)
		}
	}
}
