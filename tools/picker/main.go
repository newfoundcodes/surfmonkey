// Command picker builds the element picker: a bookmarklet and a browser
// extension (Chrome and the other Chromium browsers, Firefox) that turn the
// elements somebody clicks on a page into the request of POST /api/v1/extract
// and into the commands that send it.
//
// The picker is two scripts, js/core.js (selectors, requests, commands) and
// js/ui.js (the panel), that the bookmarklet and the extension share. This
// command builds from them what the documentation site offers and a release
// attaches:
//
//	bookmarklet.txt             the javascript: URL to bookmark
//	surfmonkey-picker.js        the same code with its comments, to read
//	surfmonkey-picker-chrome.zip, surfmonkey-picker-firefox.zip
//	                            the extension, unsigned
//
// The archives are the same every time they are made from the same files; the
// modification time of their entries is SOURCE_DATE_EPOCH, when it is set.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func main() {
	out := flag.String("out", "", "directory to write to")
	version := flag.String("version", "", "version of the extension, 1.2.3 or v1.2.3-rc.1 (default: the one in its manifest)")
	unpacked := flag.Bool("unpacked", false, "also write the extensions as directories, chrome and firefox, to load from the browser while developing")
	flag.Parse()
	if *out == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: picker -out dir [-version X.Y.Z] [-unpacked]")
		os.Exit(2)
	}
	if err := run(*out, *version, *unpacked, modTime()); err != nil {
		fmt.Fprintln(os.Stderr, "picker:", err)
		os.Exit(1)
	}
}

// modTime is the modification time of the entries of the archives.
func modTime() time.Time {
	if s := os.Getenv("SOURCE_DATE_EPOCH"); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return time.Unix(n, 0).UTC()
		}
	}
	return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
}

func run(out, version string, unpacked bool, modified time.Time) error {
	// Everything is made before anything is written, so that a version that
	// is not one leaves nothing behind.
	built, err := build(version, modified)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for name, data := range built.files {
		if err := os.WriteFile(filepath.Join(out, name), data, 0o644); err != nil {
			return err
		}
	}
	if !unpacked {
		return nil
	}
	for browser, files := range built.trees {
		for name, content := range files {
			p := filepath.Join(out, browser, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, content, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
