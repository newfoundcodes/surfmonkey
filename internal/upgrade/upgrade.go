// Package upgrade compares the installed Surfmonkey with the releases listed
// in the project's release feed. It only reads: nothing is downloaded or
// installed, and nothing is sent beyond one request for the feed.
package upgrade

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultFeed is the Atom feed of releases the documentation site publishes,
// built from CHANGELOG.md.
const DefaultFeed = "https://surfmonkey.newfoundcodes.com/feed.xml"

// ReleasesPage is where the release assets are.
const ReleasesPage = "https://github.com/newfoundcodes/surfmonkey/releases"

// maxFeedBytes bounds what is read from a feed.
const maxFeedBytes = 4 << 20

// Status says how the installed version stands against the releases.
type Status string

const (
	// Current: the installed version is the latest release.
	Current Status = "current"
	// Available: a newer release exists.
	Available Status = "available"
	// Ahead: the installed version is newer than every release in the feed.
	Ahead Status = "ahead"
	// Development: the build carries no release version (a build from source).
	Development Status = "development"
	// None: the feed lists no release.
	None Status = "none"
)

// Result is what Compare finds.
type Result struct {
	Installed string    `json:"installed"`
	Status    Status    `json:"status"`
	Latest    *Release  `json:"latest,omitempty"`
	Behind    []Release `json:"behind,omitempty"` // releases newer than the installed one, oldest first
}

// Compare says how installed stands against releases (newest first, as
// ParseFeed returns them). Pre-releases are left out unless includePre is set
// or the installed version is one itself.
func Compare(installed string, releases []Release, includePre bool) Result {
	res := Result{Installed: installed}
	iv, valid := parseSemver(installed)
	if !valid || iv.zero() {
		res.Status = Development
	}
	// A release candidate looks at release candidates, so that it learns of
	// the next one; everybody else sees them only when they ask.
	installedIsPre := valid && iv.prerelease() && !iv.zero()
	candidates := make([]Release, 0, len(releases))
	for _, r := range releases {
		if r.Prerelease && !includePre && !installedIsPre {
			continue
		}
		candidates = append(candidates, r)
	}
	if len(candidates) == 0 {
		if res.Status == "" {
			res.Status = None
		}
		return res
	}
	latest := candidates[0]
	res.Latest = &latest
	if res.Status == Development {
		return res
	}
	switch c := iv.compare(latest.v); {
	case c == 0:
		res.Status = Current
	case c > 0:
		res.Status = Ahead
	default:
		res.Status = Available
		for i := len(candidates) - 1; i >= 0; i-- {
			if iv.compare(candidates[i].v) < 0 {
				res.Behind = append(res.Behind, candidates[i])
			}
		}
	}
	return res
}

// Fetch reads a feed from an http(s) URL or a file (a path or a file:// URL).
// A feed that cannot be reached is an error that says where it looked.
func Fetch(ctx context.Context, client *http.Client, source, userAgent string) ([]byte, error) {
	u, err := url.Parse(source)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		return fetchHTTP(ctx, client, source, userAgent)
	}
	path := source
	if err == nil && u.Scheme == "file" {
		path = filePath(u)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read feed %s: %w", source, err)
	}
	defer func() { _ = f.Close() }()
	return readLimited(f, source)
}

// filePath is the path of the file that a file URL names. On Windows the drive
// is part of it, whether it is written file:///C:/dir/feed.json or, as people
// also do, file://C:/dir/feed.json.
func filePath(u *url.URL) string {
	if filepath.VolumeName(u.Host) != "" {
		return u.Host + u.Path
	}
	if rest := strings.TrimPrefix(u.Path, "/"); filepath.VolumeName(rest) != "" {
		return rest
	}
	return u.Path
}

func fetchHTTP(ctx context.Context, client *http.Client, source, userAgent string) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, fmt.Errorf("feed address %q: %w", source, err)
	}
	req.Header.Set("Accept", "application/atom+xml, application/xml;q=0.9, */*;q=0.1")
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch feed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch feed %s: %s", source, resp.Status)
	}
	return readLimited(resp.Body, source)
}

func readLimited(r io.Reader, source string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxFeedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read feed %s: %w", source, err)
	}
	if len(data) > maxFeedBytes {
		return nil, fmt.Errorf("feed %s is larger than %d MiB", source, maxFeedBytes>>20)
	}
	return data, nil
}

// Hint says how to install a newer release given where the running binary
// lives. exe is the resolved path of the executable, goos the operating
// system and container whether the process runs in a container.
func Hint(exe, goos string, container bool) string {
	p := strings.ReplaceAll(exe, "\\", "/")
	lower := strings.ToLower(p)
	switch {
	case container:
		return "pull the newer image (docker pull ghcr.io/newfoundcodes/surfmonkey:latest) and recreate the container"
	case goos == "darwin" && (strings.Contains(p, "/Cellar/") || strings.HasPrefix(p, "/opt/homebrew/") || strings.Contains(p, "/homebrew/")):
		return "brew upgrade surfmonkey"
	case strings.Contains(p, "/go/bin/") || strings.Contains(lower, "/gobin/"):
		return "go install github.com/newfoundcodes/surfmonkey/cmd/surfmonkey@latest"
	case goos == "windows" && strings.Contains(lower, "/program files"):
		return "download the .msi of the new release (" + ReleasesPage + ") and run it; the service is stopped and started by the installer"
	case goos == "linux" && (strings.HasPrefix(p, "/usr/bin/") || strings.HasPrefix(p, "/usr/sbin/")):
		return "sudo apt install --only-upgrade surfmonkey (Debian, Ubuntu) or sudo dnf upgrade surfmonkey (Fedora, RHEL), after fetching the new package from " + ReleasesPage
	case goos == "darwin" && strings.HasPrefix(p, "/usr/local/bin/"):
		return "download the .pkg of the new release (" + ReleasesPage + ") and run it with sudo installer -pkg <file> -target /"
	}
	return "download the archive of the new release for this platform from " + ReleasesPage + " and replace the binary"
}
