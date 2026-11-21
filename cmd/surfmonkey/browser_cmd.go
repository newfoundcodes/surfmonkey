package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

const browserUsage = `usage: surfmonkey browser <command> [flags]

Manage the Chromium build embedded in this binary.

commands:
  info      Describe the embedded browser, where it is unpacked and which browser would run
  install   Unpack the embedded browser now (done automatically on first start)
  path      Print the browser executable that serve would use (unpacking it if needed)
  verify    Hash the embedded archive and check the unpacked installation
  clean     Remove unpacked browsers of other versions and leftover temporary files
  lock      Print the pinned browser versions (browsers.lock.json)
  flags     Print the Chromium switches of the hardening profile (browser.hardened)

flags accepted by every command:
  --config <path>                 Configuration file
  --browser.bundle-dir <dir>      Where the browser is unpacked (default: user cache directory)
  --json                          Machine readable output (info, verify, path, lock, flags)
  --force                         install: unpack again even when the installation is valid
  --warm                          install: start the browser once afterwards so font and
                                  shader caches are built now instead of on the first request
`

// browserInfo is the JSON shape of `surfmonkey browser info`.
type browserInfo struct {
	Embedded      bool                 `json:"embedded"`
	Manifest      *bundled.Manifest    `json:"manifest,omitempty"`
	ArchiveBytes  int64                `json:"archiveBytes,omitempty"`
	InstallDir    string               `json:"installDir"`
	Installed     bool                 `json:"installed"`
	Executable    string               `json:"executable,omitempty"`
	Source        string               `json:"source"`
	SystemBrowser string               `json:"systemBrowser,omitempty"`
	Configured    string               `json:"configuredPath,omitempty"`
	Lock          *bundled.Lock        `json:"lock,omitempty"`
	Installations []bundled.Marker     `json:"installations,omitempty"`
	Build         version.Info         `json:"build"`
	Error         string               `json:"error,omitempty"`
	Verified      bool                 `json:"verified"`
	VerifiedAt    *time.Time           `json:"verifiedAt,omitempty"`
	Platform      string               `json:"platform"`
	Notes         []string             `json:"notes,omitempty"`
	Runtime       *browser.RuntimeInfo `json:"-"`
}

func cmdBrowser(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, browserUsage)
		return 0
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("browser "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "machine readable output")
	force := fs.Bool("force", false, "install: unpack again even when the installation is valid")
	warm := fs.Bool("warm", false, "install: launch the browser once afterwards to build its caches")
	cfg, _, err := loadConfig(fs, rest)
	if err != nil {
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	dir := bundled.Dir(cfg.Browser.BundleDir)
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	switch sub {
	case "info", "status":
		info := collectBrowserInfo(dir, cfg.Browser.Path)
		if *asJSON {
			return printJSON(stdout, info)
		}
		printBrowserInfo(stdout, info)
		return 0

	case "install", "unpack", "extract":
		if !bundled.Available() {
			fmt.Fprintln(stderr, bundled.ErrNotBundled)
			return 1
		}
		var inst *bundled.Installation
		if *force {
			inst, err = bundled.Reinstall(ctx, dir, logger)
		} else {
			inst, err = bundled.Install(ctx, dir, logger)
		}
		if err != nil {
			fmt.Fprintf(stderr, "install: %v\n", err)
			return 1
		}
		var warmErr error
		var warmTook time.Duration
		if *warm {
			start := time.Now()
			warmErr = browser.WarmUp(ctx, inst.Executable, cfg.Browser.NoSandbox)
			warmTook = time.Since(start).Round(time.Millisecond)
		}
		if *asJSON {
			out := map[string]any{"installation": inst}
			if *warm {
				out["warmedUp"] = warmErr == nil
				out["warmUpMs"] = warmTook.Milliseconds()
				if warmErr != nil {
					out["warmUpError"] = warmErr.Error()
				}
			}
			return printJSON(stdout, out)
		}
		state := "already installed"
		if inst.Extracted {
			state = fmt.Sprintf("unpacked in %s", inst.Duration.Round(time.Millisecond))
		}
		fmt.Fprintf(stdout, "%s %s (%s): %s\n%s\n", inst.Manifest.Name, inst.Manifest.Version, inst.Manifest.Platform, state, inst.Executable)
		if *warm {
			if warmErr != nil {
				fmt.Fprintf(stderr, "warm up failed: %v\n", warmErr)
				return 1
			}
			fmt.Fprintf(stdout, "warmed up in %s\n", warmTook)
		}
		return 0

	case "flags", "hardened":
		if *asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(map[string]any{"hardened": cfg.Browser.Hardened, "switches": browser.HardenedSwitches()})
			return 0
		}
		state := "off"
		if cfg.Browser.Hardened {
			state = "on"
		}
		fmt.Fprintf(stdout, "hardening profile: %s (browser.hardened)\n", state)
		fmt.Fprintln(stdout, "switches added to Chromium's command line when it is on:")
		for _, s := range browser.HardenedSwitches() {
			fmt.Fprintln(stdout, "  "+s)
		}
		return 0

	case "path", "which":
		p, source, _, err := browser.ResolveExecutable(ctx, cfg.Browser, logger)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *asJSON {
			return printJSON(stdout, map[string]string{"executable": p, "source": source})
		}
		fmt.Fprintln(stdout, p)
		return 0

	case "verify", "check":
		result := map[string]any{"embedded": bundled.Available()}
		code := 0
		m, err := bundled.Verify()
		switch {
		case errors.Is(err, bundled.ErrNotBundled):
			result["archive"] = "not embedded"
		case err != nil:
			result["archive"] = err.Error()
			code = 1
		default:
			result["archive"] = "ok"
			result["version"] = m.Version
			inst, ok, lerr := bundled.Locate(dir)
			switch {
			case lerr != nil:
				result["installation"] = lerr.Error()
				code = 1
			case !ok:
				result["installation"] = "not unpacked yet"
			default:
				result["installation"] = "ok"
				result["executable"] = inst.Executable
				// Remember the successful check so `browser info` can report it
				// without hashing the archive again.
				if err := bundled.RecordVerification(dir); err == nil {
					result["verifiedAt"] = time.Now().UTC().Format(time.RFC3339)
				}
			}
		}
		if *asJSON {
			_ = printJSON(stdout, result)
		} else {
			for _, k := range []string{"embedded", "archive", "version", "installation", "executable"} {
				if v, ok := result[k]; ok {
					fmt.Fprintf(stdout, "%-13s %v\n", k, v)
				}
			}
		}
		return code

	case "clean", "prune":
		removed, err := bundled.Clean(dir)
		if err != nil {
			fmt.Fprintf(stderr, "clean: %v\n", err)
			return 1
		}
		if *asJSON {
			return printJSON(stdout, map[string]any{"removed": removed})
		}
		if len(removed) == 0 {
			fmt.Fprintf(stdout, "nothing to remove in %s\n", dir)
			return 0
		}
		for _, p := range removed {
			fmt.Fprintf(stdout, "removed %s\n", p)
		}
		return 0

	case "lock", "versions":
		if *asJSON {
			_, _ = stdout.Write(bundled.LockJSON())
			return 0
		}
		lock, err := bundled.ReadLock()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s %s (%s channel, revision %s, pinned %s)\n", lock.Name, lock.Version, lock.Channel, lock.Revision, lock.UpdatedAt.Format("2006-01-02"))
		for _, k := range lock.Keys() {
			p := lock.Platforms[k]
			note := ""
			if p.Emulated {
				note = "  (x64 build, runs through emulation)"
			}
			fmt.Fprintf(stdout, "  %-14s %-12s %4d MB  sha256:%s%s\n", k, p.Platform, p.Size>>20, p.SHA256[:12], note)
		}
		return 0
	}
	fmt.Fprintf(stderr, "unknown browser command %q\n\n%s", sub, browserUsage)
	return 2
}

func collectBrowserInfo(dir, configuredPath string) browserInfo {
	info := browserInfo{InstallDir: dir, Build: version.Get(), Platform: runtime.GOOS + "/" + runtime.GOARCH, Configured: configuredPath}
	if lock, err := bundled.ReadLock(); err == nil {
		info.Lock = lock
	}
	if list, err := bundled.Installed(dir); err == nil {
		info.Installations = list
	}
	if sys, err := browser.FindExecutable(configuredPath); err == nil {
		info.SystemBrowser = sys
	}
	if !bundled.Available() {
		info.Source = "system"
		if info.SystemBrowser == "" {
			info.Source = "none"
		}
		if info.Lock != nil {
			info.Notes = append(info.Notes, fmt.Sprintf("this build has no embedded browser; release builds embed %s %s (build with -tags bundled after `go run ./tools/bundle fetch`)", info.Lock.Name, info.Lock.Version))
		}
		return info
	}
	info.Embedded = true
	info.ArchiveBytes = bundled.ArchiveSize()
	// Cheap check: size against the manifest plus the verification stamp
	// written at unpack time. `surfmonkey browser verify` hashes the archive.
	integrity, err := bundled.Check(dir)
	if err != nil {
		info.Error = err.Error()
	}
	info.Manifest = integrity.Manifest
	info.Verified = integrity.Verified
	if integrity.Verified && !integrity.VerifiedAt.IsZero() {
		t := integrity.VerifiedAt
		info.VerifiedAt = &t
	}
	inst, ok, err := bundled.Locate(dir)
	if err == nil {
		info.Installed = ok
		info.Executable = inst.Executable
	}
	switch {
	case configuredPath != "":
		info.Source = "system"
		info.Notes = append(info.Notes, "browser.path is set, so the system browser is used instead of the embedded one")
	default:
		info.Source = "bundled"
	}
	if info.Manifest != nil && info.Manifest.Emulated {
		info.Notes = append(info.Notes, "no native build exists for this architecture; the x64 browser runs through the operating system's emulation layer")
	}
	return info
}

func printBrowserInfo(w io.Writer, info browserInfo) {
	fmt.Fprintf(w, "surfmonkey %s (%s)\n", info.Build.Version, info.Platform)
	if info.Embedded && info.Manifest != nil {
		m := info.Manifest
		fmt.Fprintf(w, "embedded browser  %s %s (%s, %s channel)\n", m.Name, m.Version, m.Platform, strings.ToLower(m.Channel))
		fmt.Fprintf(w, "archive           %d MB compressed, %d MB unpacked, %d files\n", info.ArchiveBytes>>20, m.UnpackedSize>>20, m.Files)
		if m.Source != "" {
			fmt.Fprintf(w, "source            %s\n", m.Source)
		}
	} else {
		fmt.Fprintln(w, "embedded browser  none")
	}
	switch {
	case info.Error != "":
		fmt.Fprintf(w, "integrity         FAILED: %s\n", info.Error)
	case info.Embedded && info.Verified && info.VerifiedAt != nil:
		fmt.Fprintf(w, "integrity         ok (checksum verified %s; run `surfmonkey browser verify` to check again)\n", info.VerifiedAt.Local().Format("2006-01-02 15:04"))
	case info.Embedded:
		fmt.Fprintln(w, "integrity         size ok, checksum not verified yet (verified at first unpack or by `surfmonkey browser verify`)")
	}
	fmt.Fprintf(w, "install dir       %s\n", info.InstallDir)
	if info.Embedded {
		state := "not unpacked yet (happens on first start or with `surfmonkey browser install`)"
		if info.Installed {
			state = "unpacked at " + info.Executable
		}
		fmt.Fprintf(w, "installation      %s\n", state)
	}
	if info.SystemBrowser != "" {
		fmt.Fprintf(w, "system browser    %s\n", info.SystemBrowser)
	} else {
		fmt.Fprintln(w, "system browser    none detected")
	}
	fmt.Fprintf(w, "serve would use   %s\n", info.Source)
	for _, n := range info.Notes {
		fmt.Fprintf(w, "note              %s\n", n)
	}
	if len(info.Installations) > 1 {
		fmt.Fprintf(w, "other versions    %d unpacked (run `surfmonkey browser clean` to remove them)\n", len(info.Installations)-1)
	}
}

func printJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
