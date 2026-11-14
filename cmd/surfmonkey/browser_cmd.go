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
  verify    Check the embedded archive and the unpacked installation
  clean     Remove unpacked browsers of other versions and leftover temporary files
  lock      Print the pinned browser versions (browsers.lock.json)

flags accepted by every command:
  --config <path>                 Configuration file
  --browser.bundle-dir <dir>      Where the browser is unpacked (default: user cache directory)
  --json                          Machine readable output (info, verify, path, lock)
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
		if *asJSON {
			return printJSON(stdout, inst)
		}
		state := "already installed"
		if inst.Extracted {
			state = fmt.Sprintf("unpacked in %s", inst.Duration.Round(time.Millisecond))
		}
		fmt.Fprintf(stdout, "%s %s (%s): %s\n%s\n", inst.Manifest.Name, inst.Manifest.Version, inst.Manifest.Platform, state, inst.Executable)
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
	m, err := bundled.Verify()
	if err != nil {
		info.Error = err.Error()
	}
	info.Manifest = m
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
	if m != nil && m.Emulated {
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
	if info.Error != "" {
		fmt.Fprintf(w, "integrity         FAILED: %s\n", info.Error)
	} else if info.Embedded {
		fmt.Fprintln(w, "integrity         ok")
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
