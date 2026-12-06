package main

// reproduce and hashes: the checks behind "the embedded browser archives are
// reproducible".
//
// browsers.lock.json pins two hashes per platform and flavour: the SHA-256 of
// the Chrome for Testing download (sha256) and the SHA-256 of the archive
// that fetch builds from it (archiveSha256). reproduce downloads every pinned
// build again, repacks it in a scratch directory, never touching
// internal/bundled/assets, and compares the result with the pin. CI runs it on
// Linux amd64 and arm64, macOS and Windows, so a pin that holds on all of them
// does not depend on the machine, the operating system or the CPU
// architecture. hashes prints the pins for the release notes.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
)

// Outcomes of comparing a rebuilt archive with the lock file.
const (
	statusOK       = "ok"       // identical to the pinned archive
	statusDiffers  = "differs"  // built, but not the pinned bytes
	statusUnpinned = "unpinned" // the lock file pins no archive hash yet
)

// rebuild is the outcome for one platform of one flavour.
type rebuild struct {
	Flavor           string `json:"flavor"`
	Platform         string `json:"platform"`
	ChromeForTesting string `json:"chromeForTesting"`
	SourceSHA256     string `json:"sourceSha256"`
	ArchiveSHA256    string `json:"archiveSha256"`
	ArchiveSize      int64  `json:"archiveSize"`
	Pinned           string `json:"pinnedArchiveSha256,omitempty"`
	Status           string `json:"status"`
	Updated          bool   `json:"updated,omitempty"`
}

// rebuildReport is what reproduce --format json prints. It holds no times
// and no machine details, so the reports of different runners can be
// compared byte for byte.
type rebuildReport struct {
	Name     string    `json:"name"`
	Version  string    `json:"version"`
	Channel  string    `json:"channel"`
	Revision string    `json:"revision"`
	Level    int       `json:"zstdLevel"`
	Results  []rebuild `json:"results"`
}

func cmdReproduce(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("reproduce", flag.ExitOnError)
	lockPath := flags.String("lock", defaultLock, "lock file")
	cache := flags.String("cache", cacheDir(), "download cache directory")
	fromDir := flags.String("from-dir", os.Getenv("SURFMONKEY_BUNDLE_FROM_DIR"), "use the Chrome for Testing archives in this directory instead of downloading them: no network access (env SURFMONKEY_BUNDLE_FROM_DIR)")
	flavorList := flags.String("flavors", "", "comma separated builds to rebuild (default: every build in the lock file)")
	platformList := flags.String("platforms", "", "comma separated <goos>-<goarch> keys to rebuild (default: every platform)")
	out := flags.String("out", "", "keep the rebuilt archives in this directory (default: a scratch directory that is removed)")
	update := flags.Bool("update", false, "pin the archive hashes that the lock file does not have yet")
	onlyUnpinned := flags.Bool("only-unpinned", false, "rebuild only the entries that pin no archive hash yet (quick way to fill a fresh lock file)")
	accept := flags.Bool("accept", false, "with --update: also replace pinned hashes that differ (the packing changed on purpose)")
	format := flags.String("format", "text", "report format: text or json (json is printed on standard output, progress on standard error)")
	_ = flags.Parse(args)

	if *format != "text" && *format != "json" {
		return fmt.Errorf("unknown --format %q (text or json)", *format)
	}
	if *accept && !*update {
		return errors.New("--accept only makes sense together with --update")
	}
	// The pins are those of archives made of frames of the default size.
	frameBytes = bundled.DefaultFrameBytes
	lock, err := readLock(*lockPath)
	if err != nil {
		return err
	}
	flavors := lock.FlavorNames()
	if *flavorList != "" {
		flavors = splitList(*flavorList)
	}
	wanted := map[string]bool{}
	for _, k := range splitList(*platformList) {
		wanted[k] = true
	}

	if *format == "json" {
		previous := logw
		logw = os.Stderr
		defer func() { logw = previous }()
	}
	scratch := *out
	if scratch == "" {
		if scratch, err = os.MkdirTemp("", "surfmonkey-reproduce-"); err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(scratch) }()
	}

	src := archiveSource{cache: *cache, fromDir: *fromDir}
	report := rebuildReport{Name: lock.Name, Version: lock.Version, Channel: lock.Channel, Revision: lock.Revision, Level: defaultLevel}
	for _, flavor := range flavors {
		if err := validFlavor(flavor); err != nil {
			return err
		}
		plats, ok := lock.PlatformsFor(flavor)
		if !ok {
			return fmt.Errorf("%s has no entry for flavour %s", *lockPath, flavor)
		}
		for _, key := range sortedKeys(plats) {
			if len(wanted) > 0 && !wanted[key] {
				continue
			}
			lp := plats[key]
			if *onlyUnpinned && lp.ArchiveSHA256 != "" {
				continue
			}
			zipPath, err := src.zip(ctx, lock.Version, lp)
			if err != nil {
				return err
			}
			dest := filepath.Join(scratch, flavor, key)
			built, err := repackZip(ctx, zipPath, dest, newManifest(lock, flavor, key, lp), encoderLevel(defaultLevel))
			if err != nil {
				return fmt.Errorf("%s %s: %w", flavor, key, err)
			}
			if *out == "" {
				// One archive is 100 to 200 MB: keep only the hash.
				_ = os.RemoveAll(dest)
			}
			r := rebuild{
				Flavor: flavor, Platform: key, ChromeForTesting: lp.Platform, SourceSHA256: lp.SHA256,
				ArchiveSHA256: built.ArchiveSHA, ArchiveSize: built.ArchiveSize, Pinned: lp.ArchiveSHA256,
			}
			switch {
			case lp.ArchiveSHA256 == "":
				r.Status = statusUnpinned
			case strings.EqualFold(lp.ArchiveSHA256, built.ArchiveSHA):
				r.Status = statusOK
			default:
				r.Status = statusDiffers
			}
			logf("%-22s %-14s %s  %4d MB  %s\n", flavor, key, built.ArchiveSHA[:12], built.ArchiveSize>>20, r.Status)
			if *update && (r.Status == statusUnpinned || (r.Status == statusDiffers && *accept)) {
				lp.ArchiveSHA256, lp.ArchiveSize = built.ArchiveSHA, built.ArchiveSize
				plats[key] = lp
				r.Updated = true
			}
			report.Results = append(report.Results, r)
		}
	}
	if len(report.Results) == 0 {
		if *onlyUnpinned {
			logln("every selected archive is pinned already")
			return nil
		}
		return errors.New("nothing to rebuild: check --flavors and --platforms")
	}

	updated := 0
	for _, r := range report.Results {
		if r.Updated {
			updated++
		}
	}
	if updated > 0 {
		if err := writeLock(*lockPath, lock); err != nil {
			return err
		}
		logf("pinned %d archive hash(es) in %s\n", updated, *lockPath)
	}
	if *format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return err
		}
	}

	var differs, unpinned int
	for _, r := range report.Results {
		switch {
		case r.Updated:
		case r.Status == statusDiffers:
			differs++
		case r.Status == statusUnpinned:
			unpinned++
		}
	}
	switch {
	case differs > 0:
		return fmt.Errorf("%d archive(s) differ from the hash pinned in %s: the build is not reproducible here (a different Go or zstd version?), or the packing changed on purpose (then run: go run ./tools/bundle reproduce --update --accept)", differs, *lockPath)
	case unpinned > 0:
		return fmt.Errorf("%d archive(s) have no pinned hash in %s: run go run ./tools/bundle reproduce --update", unpinned, *lockPath)
	}
	logf("%d archive(s) rebuilt from scratch, every one identical to the pin\n", len(report.Results))
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// hashes

func cmdHashes(args []string) error { return runHashes(os.Stdout, args) }

func runHashes(w io.Writer, args []string) error {
	flags := flag.NewFlagSet("hashes", flag.ExitOnError)
	lockPath := flags.String("lock", defaultLock, "lock file")
	flavor := flags.String("flavor", "", `build to list (default: the lock file's default build; "all" lists every build)`)
	format := flags.String("format", "text", "output format: text or markdown")
	_ = flags.Parse(args)

	lock, err := readLock(*lockPath)
	if err != nil {
		return err
	}
	var flavors []string
	switch *flavor {
	case "":
		flavors = []string{lock.Name}
	case "all":
		flavors = lock.FlavorNames()
	default:
		flavors = []string{*flavor}
	}
	for _, f := range flavors {
		plats, ok := lock.PlatformsFor(f)
		if !ok {
			return fmt.Errorf("%s has no entry for flavour %s", *lockPath, f)
		}
		for _, key := range sortedKeys(plats) {
			if plats[key].ArchiveSHA256 == "" {
				return fmt.Errorf("%s %s has no pinned archive hash: run go run ./tools/bundle reproduce --update", f, key)
			}
		}
	}
	switch *format {
	case "text":
		for _, f := range flavors {
			plats, _ := lock.PlatformsFor(f)
			fmt.Fprintf(w, "%s %s\n", f, lock.Version)
			for _, key := range sortedKeys(plats) {
				p := plats[key]
				fmt.Fprintf(w, "  %-14s download %s\n  %-14s archive  %s  %d bytes\n", key, p.SHA256, "", p.ArchiveSHA256, p.ArchiveSize)
			}
		}
	case "markdown":
		for i, f := range flavors {
			plats, _ := lock.PlatformsFor(f)
			if i > 0 {
				fmt.Fprintln(w)
			}
			if len(flavors) > 1 {
				fmt.Fprintf(w, "**%s %s**\n\n", f, lock.Version)
			}
			fmt.Fprintln(w, "| Platform | Chrome for Testing download (SHA-256) | Embedded archive `bundle.tar.zst` (SHA-256) |")
			fmt.Fprintln(w, "| --- | --- | --- |")
			for _, key := range sortedKeys(plats) {
				p := plats[key]
				name := "`" + key + "`"
				if p.Emulated {
					name += " (x64 build, runs through emulation)"
				}
				fmt.Fprintf(w, "| %s | `%s` | `%s` (%d MB) |\n", name, p.SHA256, p.ArchiveSHA256, p.ArchiveSize>>20)
			}
		}
	default:
		return fmt.Errorf("unknown --format %q (text or markdown)", *format)
	}
	return nil
}
