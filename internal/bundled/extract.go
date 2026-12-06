package bundled

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// extractStats summarises an extraction.
type extractStats struct {
	files  int
	bytes  int64
	frames int // independent frames the archive was decoded in, 0 for a plain zstd stream
}

// extractArchive unpacks a zstd compressed tar archive into dir while
// verifying its checksum. Entries are confined to dir: absolute names, parent
// references and symbolic links pointing outside the tree are rejected.
//
// Nothing is written before the checksum has matched. The archive is hashed
// on one core while the first frames are decoded on the others, so the check
// costs no time of its own, and the decoded data stays in memory until the
// hash is known.
func extractArchive(ctx context.Context, data []byte, dir string, m *Manifest) (extractStats, error) {
	var stats extractStats
	limit := m.UnpackedSize*2 + 64<<20 // generous bound against corrupt archives
	hashed := make(chan string, 1)
	go func() {
		sum := sha256.Sum256(data)
		hashed <- hex.EncodeToString(sum[:])
	}()
	dec, frames, openErr := openArchive(data, limit)
	if dec != nil {
		defer func() { _ = dec.Close() }()
	}
	// The data lives in the binary's read-only segment, so a mismatch means a
	// corrupt or tampered executable. It is reported before anything the
	// archive's own structure may say, which a corrupt archive can get wrong.
	select {
	case got := <-hashed:
		if !strings.EqualFold(got, m.ArchiveSHA) {
			return stats, fmt.Errorf("%w: sha256 %s, manifest says %s", ErrCorrupt, got, m.ArchiveSHA)
		}
	case <-ctx.Done():
		return stats, ctx.Err()
	}
	if openErr != nil {
		return stats, openErr
	}
	stats.frames = frames

	tr := tar.NewReader(dec)
	type pendingLink struct{ name, target string }
	var links []pendingLink
	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return stats, fmt.Errorf("read tar: %w", err)
		}
		rel, err := safeRelPath(hdr.Name)
		if err != nil {
			return stats, err
		}
		if rel == "." {
			continue
		}
		dest := filepath.Join(dir, filepath.FromSlash(rel))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return stats, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return stats, err
			}
			mode := os.FileMode(hdr.Mode & 0o777)
			if mode == 0 {
				mode = 0o644
			}
			// Keep owner permissions sane: readable always, executable when the
			// archive says so. Group/other bits are reduced to read/execute.
			mode = (mode | 0o600) &^ 0o022
			n, err := writeFile(dest, tr, mode, limit-stats.bytes)
			stats.bytes += n
			stats.files++
			if err != nil {
				return stats, err
			}
		case tar.TypeSymlink:
			if err := safeLinkTarget(rel, hdr.Linkname); err != nil {
				return stats, err
			}
			links = append(links, pendingLink{name: dest, target: filepath.FromSlash(hdr.Linkname)})
		case tar.TypeLink:
			srcRel, err := safeRelPath(hdr.Linkname)
			if err != nil {
				return stats, err
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return stats, err
			}
			if err := os.Link(filepath.Join(dir, filepath.FromSlash(srcRel)), dest); err != nil {
				return stats, fmt.Errorf("hard link %s: %w", rel, err)
			}
			stats.files++
		default:
			// Character devices, FIFOs and friends never belong in a browser
			// distribution; refuse rather than silently skip.
			return stats, fmt.Errorf("unsupported tar entry type %q for %s", hdr.Typeflag, rel)
		}
	}
	// Create symbolic links last so their targets exist (Windows needs the
	// target type when linking directories).
	for _, l := range links {
		if err := os.MkdirAll(filepath.Dir(l.name), 0o755); err != nil {
			return stats, err
		}
		_ = os.Remove(l.name)
		if err := os.Symlink(l.target, l.name); err != nil {
			if runtime.GOOS == "windows" {
				// Symlink creation needs a privilege on Windows; fall back to
				// copying the target. Browser archives for Windows contain no
				// links, so this is purely defensive.
				if cerr := copyPath(filepath.Join(filepath.Dir(l.name), l.target), l.name); cerr == nil {
					continue
				}
			}
			return stats, fmt.Errorf("symlink %s: %w", l.name, err)
		}
		stats.files++
	}
	return stats, nil
}

// safeRelPath normalises a tar entry name and rejects anything escaping the
// extraction root.
func safeRelPath(name string) (string, error) {
	n := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(n, "/") || (len(n) > 1 && n[1] == ':') {
		return "", fmt.Errorf("refusing absolute archive path %q", name)
	}
	clean := path.Clean(n)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("refusing archive path %q outside the installation directory", name)
	}
	return clean, nil
}

// safeLinkTarget ensures a symlink at rel resolves inside the root.
func safeLinkTarget(rel, target string) error {
	t := strings.ReplaceAll(target, "\\", "/")
	if strings.HasPrefix(t, "/") || (len(t) > 1 && t[1] == ':') {
		return fmt.Errorf("refusing absolute symlink target %q", target)
	}
	resolved := path.Clean(path.Join(path.Dir(rel), t))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Errorf("refusing symlink %s -> %s outside the installation directory", rel, target)
	}
	return nil
}

// writeFile streams one archive entry to disk, enforcing the remaining byte
// budget.
func writeFile(dest string, r io.Reader, mode os.FileMode, budget int64) (int64, error) {
	if budget <= 0 {
		return 0, errors.New("archive larger than declared by its manifest")
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(r, budget))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, fmt.Errorf("write %s: %w", dest, err)
	}
	if n == budget {
		if extra, _ := io.CopyN(io.Discard, r, 1); extra > 0 {
			return n, errors.New("archive larger than declared by its manifest")
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dest, mode); err != nil {
			return n, err
		}
	}
	return n, nil
}

// copyPath copies a file or directory tree (used only as a symlink fallback).
func copyPath(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(src, p)
			target := filepath.Join(dst, rel)
			if d.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			return copyFile(p, target)
		})
	}
	return copyFile(src, dst)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
