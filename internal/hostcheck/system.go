package hostcheck

import (
	"context"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// System is the environment of the machine this process runs on.
func System() Env {
	return Env{
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
		CPUs:        runtime.NumCPU(),
		Euid:        os.Geteuid(),
		Getenv:      os.Getenv,
		ReadFile:    readSmall,
		Exists:      func(path string) bool { _, err := os.Stat(path); return err == nil },
		FontFiles:   fontFiles,
		Statfs:      statfs,
		Nofile:      nofile,
		LookPath:    exec.LookPath,
		Run:         run,
		Now:         time.Now,
		ExeModTime:  exeModTime,
		ProbeUserns: probeUserns,
	}
}

// readSmall reads a file of at most a megabyte; /proc and /sys files report
// no size, so they are read to the end.
func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// run runs a command with a short time limit and returns its standard output.
func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

func exeModTime() (time.Time, error) {
	exe, err := os.Executable()
	if err != nil {
		return time.Time{}, err
	}
	st, err := os.Stat(exe)
	if err != nil {
		return time.Time{}, err
	}
	return st.ModTime(), nil
}

// fontExtensions are the file types fontconfig loads.
var fontExtensions = map[string]bool{".ttf": true, ".ttc": true, ".otf": true, ".otc": true, ".pfb": true, ".pcf": true, ".woff": true, ".woff2": true}

// fontFiles lists the font files in the directories fontconfig reads by default.
func fontFiles() []string {
	roots := []string{"/usr/share/fonts", "/usr/local/share/fonts"}
	if home := os.Getenv("HOME"); home != "" {
		roots = append(roots, filepath.Join(home, ".fonts"), filepath.Join(home, ".local", "share", "fonts"))
	}
	if data := os.Getenv("XDG_DATA_HOME"); data != "" {
		roots = append(roots, filepath.Join(data, "fonts"))
	}
	const limit = 50000
	var out []string
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return nil //nolint:nilerr // an unreadable directory is a directory without fonts
			case len(out) >= limit:
				return filepath.SkipAll
			case d.IsDir():
				return nil
			}
			name := strings.ToLower(d.Name())
			name = strings.TrimSuffix(name, ".gz")
			if fontExtensions[filepath.Ext(name)] {
				out = append(out, d.Name())
			}
			return nil
		})
	}
	return out
}
