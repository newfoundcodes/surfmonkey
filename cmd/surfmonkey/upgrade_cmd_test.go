package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/upgrade"
)

// releaseFeed is what the site publishes: a release, a release candidate that
// leads to the next one, and the first release.
const releaseFeed = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Surfmonkey releases</title>
  <id>https://newfoundcodes.github.io/surfmonkey/feed.xml</id>
  <updated>2026-12-01T00:00:00Z</updated>
  <entry>
    <title>Surfmonkey 1.2.0-rc.1</title>
    <id>https://newfoundcodes.github.io/surfmonkey/releases/1.2.0-rc.1</id>
    <link href="https://example.test/changelog/#120-rc1"/>
    <updated>2026-12-10T00:00:00Z</updated>
    <category scheme="https://newfoundcodes.github.io/surfmonkey/embedded-browser" term="chrome-headless-shell 160.0.1.1"/>
    <content type="text">notes</content>
  </entry>
  <entry>
    <title>Surfmonkey 1.1.0</title>
    <id>https://newfoundcodes.github.io/surfmonkey/releases/1.1.0</id>
    <link href="https://example.test/changelog/#110"/>
    <updated>2026-12-01T00:00:00Z</updated>
    <category scheme="https://newfoundcodes.github.io/surfmonkey/embedded-browser" term="chrome-headless-shell 159.0.8200.4"/>
    <content type="text">notes</content>
  </entry>
  <entry>
    <title>Surfmonkey 1.0.1</title>
    <id>https://newfoundcodes.github.io/surfmonkey/releases/1.0.1</id>
    <link href="https://example.test/changelog/#101"/>
    <updated>2026-11-25T00:00:00Z</updated>
    <content type="text">notes</content>
  </entry>
  <entry>
    <title>Surfmonkey 1.0.0</title>
    <id>https://newfoundcodes.github.io/surfmonkey/releases/1.0.0</id>
    <link href="https://example.test/changelog/#100"/>
    <updated>2026-11-21T00:00:00Z</updated>
    <category scheme="https://newfoundcodes.github.io/surfmonkey/embedded-browser" term="chrome-headless-shell 158.0.8127.36"/>
    <content type="text">notes</content>
  </entry>
</feed>`

// asHost makes "upgrade" see a copy of the program with the given properties.
func asHost(t *testing.T, h upgradeHost) {
	t.Helper()
	old := currentUpgradeHost
	currentUpgradeHost = func() upgradeHost { return h }
	t.Cleanup(func() { currentUpgradeHost = old })
}

func runUpgrade(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return runConfig(t, nil, append([]string{"upgrade"}, args...)...)
}

// feedServer serves the feed and records the User-Agent of the requests.
func feedServer(t *testing.T) (string, func() string) {
	t.Helper()
	var mu sync.Mutex
	agent := ""
	mux := http.NewServeMux()
	mux.HandleFunc("/feed.xml", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		agent = r.UserAgent()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = w.Write([]byte(releaseFeed))
	})
	mux.HandleFunc("/portal", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Sign in to the Wi-Fi</body></html>"))
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, func() string { mu.Lock(); defer mu.Unlock(); return agent }
}

var linuxPackage = upgradeHost{
	Version: "1.0.0",
	Commit:  "abc123",
	Browser: "chrome-headless-shell 158.0.8127.36",
	Exe:     "/usr/bin/surfmonkey",
	GOOS:    "linux",
}

func TestUpgradeCheckSaysWhenANewerReleaseExists(t *testing.T) {
	base, agent := feedServer(t)
	asHost(t, linuxPackage)

	code, out, errOut := runUpgrade(t, "--check", "--feed", base+"/feed.xml")
	if code != 3 {
		t.Fatalf("exit %d, want 3 (a newer release exists)\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"installed  surfmonkey 1.0.0, embedded browser chrome-headless-shell 158.0.8127.36\n",
		"latest     surfmonkey 1.1.0 (2026-12-01), embedded browser chrome-headless-shell 159.0.8200.4\n",
		"           https://example.test/changelog/#110\n",
		"A newer release is available; this copy is 2 releases behind (1.0.1, 1.1.0).\n",
		"To update: sudo apt install --only-upgrade surfmonkey",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "1.2.0") {
		t.Errorf("a release candidate is not offered unless asked for:\n%s", out)
	}
	if errOut != "" {
		t.Errorf("nothing on standard error, got %q", errOut)
	}
	if got := agent(); got != "Surfmonkey/1.0.0" {
		t.Errorf("User-Agent %q", got)
	}
}

func TestUpgradeCheckIsQuietWhenCurrent(t *testing.T) {
	base, _ := feedServer(t)
	h := linuxPackage
	h.Version = "1.1.0"
	h.Browser = "chrome-headless-shell 159.0.8200.4"
	asHost(t, h)

	code, out, _ := runUpgrade(t, "--check", "--feed", base+"/feed.xml")
	if code != 0 || !strings.Contains(out, "surfmonkey is up to date.") || strings.Contains(out, "To update") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestUpgradeCheckStatuses(t *testing.T) {
	base, _ := feedServer(t)
	for _, tc := range []struct {
		name    string
		version string
		args    []string
		code    int
		status  string
		say     string
	}{
		{"go install build", "v1.1.0", nil, 0, "current", "up to date"},
		{"ahead", "1.3.0", nil, 0, "ahead", "newer than the latest release"},
		{"development build", "0.0.0-dev", nil, 0, "development", "build without a release version (0.0.0-dev)"},
		{"pseudo-version", "v0.0.0-20261121195740-401b1ef946a4+dirty", nil, 0, "development", "nothing to compare"},
		{"release candidates on request", "1.1.0", []string{"--pre"}, 3, "available", "newer release is available"},
		{"a candidate follows candidates", "1.2.0-rc.0", nil, 3, "available", "newer release is available"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := linuxPackage
			h.Version = tc.version
			asHost(t, h)
			args := append([]string{"--check", "--json", "--feed", base + "/feed.xml"}, tc.args...)
			code, out, errOut := runUpgrade(t, args...)
			if code != tc.code {
				t.Fatalf("exit %d, want %d\n%s%s", code, tc.code, out, errOut)
			}
			var got upgradeReport
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("not JSON: %v\n%s", err, out)
			}
			if string(got.Status) != tc.status {
				t.Errorf("status %q, want %q", got.Status, tc.status)
			}
			if got.Installed.Version != tc.version {
				t.Errorf("installed version %q is not what the binary reports (%q)", got.Installed.Version, tc.version)
			}
			if got.Feed != base+"/feed.xml" {
				t.Errorf("feed %q", got.Feed)
			}
			_, text, _ := runUpgrade(t, append([]string{"--check", "--feed", base + "/feed.xml"}, tc.args...)...)
			if !strings.Contains(text, tc.say) {
				t.Errorf("the text report lacks %q:\n%s", tc.say, text)
			}
		})
	}
}

func TestUpgradeCheckJSON(t *testing.T) {
	base, _ := feedServer(t)
	asHost(t, linuxPackage)

	code, out, _ := runUpgrade(t, "--check", "--json", "--feed", base+"/feed.xml")
	if code != 3 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	var got upgradeReport
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != upgrade.Available || got.Installed.Browser != "chrome-headless-shell 158.0.8127.36" || got.Installed.Commit != "abc123" {
		t.Errorf("installed: %+v", got)
	}
	if got.Latest == nil || got.Latest.Version != "1.1.0" || got.Latest.Browser != "chrome-headless-shell 159.0.8200.4" || got.Latest.Date != "2026-12-01" {
		t.Errorf("latest: %+v", got.Latest)
	}
	if len(got.Behind) != 2 || got.Behind[0].Version != "1.0.1" || got.Behind[1].Version != "1.1.0" {
		t.Errorf("behind, oldest first: %+v", got.Behind)
	}
	if !strings.Contains(got.HowTo, "apt install") {
		t.Errorf("howTo: %q", got.HowTo)
	}

	// Up to date: no instructions, no list of releases.
	h := linuxPackage
	h.Version = "1.1.0"
	asHost(t, h)
	_, out, _ = runUpgrade(t, "--check", "--json", "--feed", base+"/feed.xml")
	for _, key := range []string{`"howTo"`, `"behind"`} {
		if strings.Contains(out, key) {
			t.Errorf("a current copy has no %s:\n%s", key, out)
		}
	}
}

func TestUpgradeCheckWithoutAnEmbeddedBrowser(t *testing.T) {
	base, _ := feedServer(t)
	h := linuxPackage
	h.Browser = ""
	asHost(t, h)
	_, out, _ := runUpgrade(t, "--check", "--feed", base+"/feed.xml")
	if !strings.Contains(out, "embedded browser none, it uses a system installation") {
		t.Errorf("a build without a browser says so:\n%s", out)
	}
}

func TestUpgradeCheckReadsAFile(t *testing.T) {
	asHost(t, linuxPackage)
	path := filepath.Join(t.TempDir(), "feed.xml")
	if err := os.WriteFile(path, []byte(releaseFeed), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runUpgrade(t, "--check", "--feed", path)
	if code != 3 || !strings.Contains(out, "latest     surfmonkey 1.1.0") {
		t.Errorf("exit %d:\n%s%s", code, out, errOut)
	}
}

func TestUpgradeCheckFeedProblemsExitWithOne(t *testing.T) {
	base, _ := feedServer(t)
	asHost(t, linuxPackage)
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	for _, tc := range []struct {
		name string
		feed string
		args []string
		want string
	}{
		{"not found", base + "/nowhere.xml", nil, "404"},
		{"a login page", base + "/portal", nil, "starts with <html>"},
		{"nobody listening", closedURL + "/feed.xml", nil, "fetch feed"},
		{"missing file", filepath.Join(t.TempDir(), "absent.xml"), nil, "absent.xml"},
		{"too slow", base + "/slow", []string{"--timeout", "150ms"}, "deadline exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			code, out, errOut := runUpgrade(t, append([]string{"--check", "--feed", tc.feed}, tc.args...)...)
			if code != 1 {
				t.Fatalf("exit %d, want 1\n%s%s", code, out, errOut)
			}
			if out != "" {
				t.Errorf("an unreadable feed prints nothing on standard output: %q", out)
			}
			if !strings.HasPrefix(errOut, "upgrade: ") || !strings.Contains(errOut, tc.want) {
				t.Errorf("standard error %q should start with \"upgrade: \" and contain %q", errOut, tc.want)
			}
			if time.Since(start) > 3*time.Second {
				t.Errorf("took %v: the timeout did not apply", time.Since(start))
			}
		})
	}
}

func TestUpgradeUsageErrorsExitWithTwo(t *testing.T) {
	asHost(t, linuxPackage)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no --check", nil, "does not replace its own binary"},
		{"an operand", []string{"--check", "now"}, `unexpected argument "now"`},
		{"an unknown flag", []string{"--check", "--bogus"}, "not defined"},
		{"a zero timeout", []string{"--check", "--timeout", "0s"}, "--timeout must be positive"},
		{"an empty feed", []string{"--check", "--feed", " "}, "--feed needs an address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runUpgrade(t, tc.args...)
			if code != 2 || out != "" || !strings.Contains(errOut, tc.want) {
				t.Errorf("exit %d, stdout %q, stderr %q; want exit 2 and %q", code, out, errOut, tc.want)
			}
		})
	}
	// -h shows the help and succeeds.
	code, _, errOut := runUpgrade(t, "-h")
	if code != 0 || !strings.Contains(errOut, "Usage: surfmonkey upgrade --check") {
		t.Errorf("-h: exit %d, stderr %q", code, errOut)
	}
}

func TestShownVersion(t *testing.T) {
	for in, want := range map[string]string{
		"1.2.3":        "1.2.3",
		"v1.2.3":       "1.2.3",
		"V1.2.3":       "1.2.3",
		"0.0.0-dev":    "0.0.0-dev",
		"v0.0.0-2026+": "0.0.0-2026+",
		"(devel)":      "(devel)",
		"vendor":       "vendor",
		"v":            "v",
		"":             "",
	} {
		if got := shownVersion(in); got != want {
			t.Errorf("shownVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

// The real host reports what the binary is; with the bundled tag the browser
// is the one in the manifest.
func TestCurrentUpgradeHost(t *testing.T) {
	h := currentUpgradeHost()
	if h.Version == "" || h.GOOS == "" || h.Exe == "" {
		t.Errorf("host: %+v", h)
	}
}
