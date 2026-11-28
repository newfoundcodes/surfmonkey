package main

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Unpack limits. The site of this repository is about fifty megabytes in some three thousand files.
const (
	defaultMaxBytes = 512 << 20
	defaultMaxFiles = 50000
)

// unpack writes the tar that upload-pages-artifact made of a site into out, which is empty or does not exist yet.
//
// The tar is the work of the pull request: the Docs run that made it is the workflow of the pull request, so what is in it can be
// anything. A site is files in folders, and that is all this takes: a name that leaves out (an absolute one, or one with "..")
// is refused, and so is every entry that is not a file or a folder (links, which are how a name is made to point somewhere
// else, and devices), a file that is there twice, and more than the limits. Nothing in the tar chooses a permission.
func unpack(r io.Reader, out string, maxBytes int64, maxFiles int) (files int, total int64, err error) {
	if entries, rerr := os.ReadDir(out); rerr == nil && len(entries) > 0 {
		return 0, 0, fmt.Errorf("%s is not empty", out)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return 0, 0, err
	}
	root, err := os.OpenRoot(out) // whatever a name does, nothing is written outside out
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = root.Close() }()

	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return files, total, fmt.Errorf("the archive is not a tar: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if name == "." {
			continue // the folder itself
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) || strings.ContainsRune(name, 0) {
			return files, total, fmt.Errorf("the archive has the name %q, which is not inside the site", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(filepath.FromSlash(name), 0o755); err != nil {
				return files, total, err
			}
		case tar.TypeReg:
			files++
			if files > maxFiles {
				return files, total, fmt.Errorf("the archive has more than %d files", maxFiles)
			}
			if h.Size < 0 || h.Size > maxBytes-total {
				return files, total, fmt.Errorf("the archive is more than %d bytes", maxBytes)
			}
			n, err := writeFile(root, name, tr, h.Size)
			total += n
			if err != nil {
				return files, total, err
			}
		default:
			return files, total, fmt.Errorf("the archive has %q, which is neither a file nor a folder (type %q)", h.Name, string(h.Typeflag))
		}
	}
	if info, err := root.Stat("index.html"); err != nil || !info.Mode().IsRegular() {
		return files, total, errors.New("the archive has no index.html at its root: it is not a site")
	}
	return files, total, nil
}

// writeFile writes one file of the site, which must not be there yet.
func writeFile(root *os.Root, name string, r io.Reader, size int64) (int64, error) {
	local := filepath.FromSlash(name)
	if dir := filepath.Dir(local); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return 0, fmt.Errorf("%s: mkdir: %w", name, err)
		}
	}
	f, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	n, err := io.Copy(f, io.LimitReader(r, size))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, fmt.Errorf("%s: %w", name, err)
	}
	return n, nil
}
