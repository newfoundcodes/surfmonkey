package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/upgrade"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// exitUpgradeAvailable is the exit status of "upgrade --check" when a newer
// release exists, so a script can tell it from an error (1) and from being up
// to date (0).
const exitUpgradeAvailable = 3

// upgradeHost is what "upgrade" knows about the running copy; the tests
// replace it.
type upgradeHost struct {
	Version   string // installed version
	Commit    string
	Browser   string // the embedded browser, "chrome-headless-shell 158.0.8127.36", or ""
	Exe       string // resolved path of the executable
	GOOS      string
	Container bool
}

var currentUpgradeHost = func() upgradeHost {
	info := version.Get()
	h := upgradeHost{Version: info.Version, Commit: info.Commit, GOOS: runtime.GOOS}
	if m, err := bundled.Get(); err == nil {
		h.Browser = m.Name + " " + m.Version
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		h.Exe = exe
	}
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			h.Container = true
		}
	}
	return h
}

// upgradeReport is the JSON document of "upgrade --check --json".
type upgradeReport struct {
	Installed upgradeInstalled  `json:"installed"`
	Status    upgrade.Status    `json:"status"`
	Latest    *upgrade.Release  `json:"latest,omitempty"`
	Behind    []upgrade.Release `json:"behind,omitempty"`
	HowTo     string            `json:"howTo,omitempty"`
	Feed      string            `json:"feed"`
}

type upgradeInstalled struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Browser string `json:"browser,omitempty"`
}

func cmdUpgrade(args []string, stdout, stderr io.Writer) int {
	c := lookupCommand("upgrade")
	fs, bind := newFlagSet("upgrade", stderr)
	var check, pre, asJSON bool
	var feed string
	var timeout time.Duration
	bind.Bool(&check, "check")
	bind.String(&feed, "feed")
	bind.Duration(&timeout, "timeout")
	bind.Bool(&pre, "pre")
	bind.Bool(&asJSON, "json")
	operands, err := parseInterspersed(fs, args)
	if err != nil {
		if isHelp(err) {
			return 0
		}
		return 2
	}
	if len(operands) > 0 {
		fmt.Fprintf(stderr, "upgrade: unexpected argument %q\n\n%s", operands[0], helpText(c, nil))
		return 2
	}
	if !check {
		fmt.Fprint(stderr, "upgrade: Surfmonkey does not replace its own binary; run \"surfmonkey upgrade --check\" to see whether a newer release exists, then update the way it was installed\n\n"+helpText(c, nil))
		return 2
	}
	if timeout <= 0 {
		fmt.Fprintln(stderr, "upgrade: --timeout must be positive")
		return 2
	}
	feed = strings.TrimSpace(feed)
	if feed == "" {
		fmt.Fprintln(stderr, "upgrade: --feed needs an address or a file")
		return 2
	}
	host := currentUpgradeHost()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	data, err := upgrade.Fetch(ctx, &http.Client{}, feed, "Surfmonkey/"+host.Version)
	if err != nil {
		fmt.Fprintf(stderr, "upgrade: %v\n", err)
		return 1
	}
	releases, err := upgrade.ParseFeed(data)
	if err != nil {
		fmt.Fprintf(stderr, "upgrade: %s: %v\n", feed, err)
		return 1
	}
	res := upgrade.Compare(host.Version, releases, pre)
	report := upgradeReport{
		Installed: upgradeInstalled{Version: host.Version, Commit: host.Commit, Browser: host.Browser},
		Status:    res.Status,
		Latest:    res.Latest,
		Behind:    res.Behind,
		Feed:      feed,
	}
	if res.Status == upgrade.Available {
		report.HowTo = upgrade.Hint(host.Exe, host.GOOS, host.Container)
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	} else {
		printUpgradeReport(stdout, report)
	}
	if res.Status == upgrade.Available {
		return exitUpgradeAvailable
	}
	return 0
}

func printUpgradeReport(w io.Writer, r upgradeReport) {
	browser := func(name string) string {
		if name == "" {
			return ""
		}
		return ", embedded browser " + name
	}
	installed := r.Installed.Browser
	if installed == "" {
		installed = "none, it uses a system installation"
	}
	fmt.Fprintf(w, "installed  surfmonkey %s, embedded browser %s\n", shownVersion(r.Installed.Version), installed)
	if r.Latest != nil {
		date := ""
		if r.Latest.Date != "" {
			date = " (" + r.Latest.Date + ")"
		}
		fmt.Fprintf(w, "latest     surfmonkey %s%s%s\n", shownVersion(r.Latest.Version), date, browser(r.Latest.Browser))
		if r.Latest.URL != "" {
			fmt.Fprintf(w, "           %s\n", r.Latest.URL)
		}
	}
	fmt.Fprintln(w)
	switch r.Status {
	case upgrade.Current:
		fmt.Fprintln(w, "surfmonkey is up to date.")
	case upgrade.Ahead:
		fmt.Fprintln(w, "The installed version is newer than the latest release in the feed.")
	case upgrade.Development:
		fmt.Fprintf(w, "This is a build without a release version (%s), so there is nothing to compare.\n", shownVersion(r.Installed.Version))
	case upgrade.None:
		fmt.Fprintln(w, "The release feed lists no release yet.")
	case upgrade.Available:
		versions := make([]string, len(r.Behind))
		for i, b := range r.Behind {
			versions[i] = shownVersion(b.Version)
		}
		if len(r.Behind) == 1 {
			fmt.Fprintln(w, "A newer release is available.")
		} else {
			fmt.Fprintf(w, "A newer release is available; this copy is %d releases behind (%s).\n", len(r.Behind), strings.Join(versions, ", "))
		}
		fmt.Fprintf(w, "To update: %s\n", r.HowTo)
	}
}

// shownVersion is a version as people write it in a sentence: 1.2.3, without
// the v that "go install" and Go pseudo-versions put in front.
func shownVersion(v string) string {
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}
