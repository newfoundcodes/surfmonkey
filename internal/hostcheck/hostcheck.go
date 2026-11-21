// Package hostcheck looks at the machine Surfmonkey runs on for the things
// that decide whether Chromium works well there: shared memory, user
// namespaces, AppArmor, fonts, clock synchronisation and the open-file limit.
//
// Every check says what it saw and, when something is off, gives the exact
// command that fixes it. The checks only read; they never change the host,
// and none of them fails the doctor on its own: what matters in the end is
// whether the browser starts and renders, which the doctor tests itself.
package hostcheck

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Status is the outcome of a check.
type Status string

const (
	// OK means the check found nothing to improve.
	OK Status = "ok"
	// Info is a fact worth knowing that needs no action.
	Info Status = "info"
	// Warn means something is likely to cause trouble; Fix says how to
	// remove it.
	Warn Status = "warn"
	// Fail means the environment cannot work.
	Fail Status = "fail"
)

// Result is what one check reports.
type Result struct {
	Name   string `json:"name" doc:"Short name of the check."`
	Status Status `json:"status" doc:"ok, info, warn or fail." enum:"ok,info,warn,fail"`
	Detail string `json:"detail" doc:"What the check saw."`
	Fix    string `json:"fix,omitempty" doc:"The exact commands or settings that fix the finding; absent when nothing needs fixing. Several steps are separated by newlines."`
}

// Options is the part of the configuration the checks depend on.
type Options struct {
	// NoSandbox is browser.noSandbox: the sandbox is off on purpose.
	NoSandbox bool
	// SandboxFallback is browser.sandboxFallback.
	SandboxFallback bool
	// BrowserArgs is browser.args.
	BrowserArgs []string
	// BrowserExe is the browser executable, when known; the AppArmor fix
	// names it.
	BrowserExe string
	// BundleDir is where the embedded browser is unpacked; the AppArmor fix
	// names it when BrowserExe is not known.
	BundleDir string
	// MinFreeShmBytes is limits.guards.minFreeShmBytes.
	MinFreeShmBytes int64
	// MaxSessions is sessions.max; the open-file limit is sized from it.
	MaxSessions int
}

// Env is what the checks read from the machine. Every function may be nil,
// in which case the checks that need it say nothing. The tests replace the
// whole thing; System returns the real one.
type Env struct {
	GOOS   string
	GOARCH string
	CPUs   int
	// Euid is the effective user id; zero means root.
	Euid int

	Getenv   func(key string) string
	ReadFile func(path string) ([]byte, error)
	Exists   func(path string) bool
	// FontFiles lists the font files installed in the usual directories
	// (base names, lower case).
	FontFiles func() []string
	// Statfs reports the size and the free space available to ordinary
	// users of the filesystem holding path.
	Statfs func(path string) (total, free uint64, err error)
	// Nofile reports the soft and hard limits of open files.
	Nofile   func() (soft, hard uint64, err error)
	LookPath func(name string) (string, error)
	// Run runs a command and returns its standard output.
	Run func(ctx context.Context, name string, args ...string) (string, error)
	Now func() time.Time
	// ExeModTime is the modification time of the running executable.
	ExeModTime func() (time.Time, error)
	// ProbeUserns tries to start a process in new user, PID and network
	// namespaces, the way Chromium's sandbox does.
	ProbeUserns func(ctx context.Context) error
}

// checker carries the environment through the individual checks.
type checker struct {
	env  Env
	opts Options
}

// Run runs every check that applies to the platform, in display order.
func Run(ctx context.Context, env Env, opts Options) []Result {
	c := &checker{env: env, opts: opts}
	out := make([]Result, 0, 8)
	for _, check := range []func(context.Context) []Result{c.platform, c.shm, c.userns, c.apparmor, c.files, c.clock, c.fonts} {
		out = append(out, check(ctx)...)
	}
	return out
}

func (c *checker) linux() bool { return c.env.GOOS == "linux" }

func (c *checker) getenv(key string) string {
	if c.env.Getenv == nil {
		return ""
	}
	return c.env.Getenv(key)
}

// read returns the trimmed content of a small file, or "" when it cannot be read.
func (c *checker) read(path string) string {
	if c.env.ReadFile == nil {
		return ""
	}
	data, err := c.env.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// readInt reads a file that holds one integer.
func (c *checker) readInt(path string) (int64, bool) {
	s := c.read(path)
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (c *checker) exists(path string) bool {
	return c.env.Exists != nil && c.env.Exists(path)
}

// sudo is the prefix of a command that needs root.
func (c *checker) sudo() string {
	if c.env.Euid == 0 {
		return ""
	}
	return "sudo "
}

// container names the container runtime the process runs in, or "".
func (c *checker) container() string {
	switch {
	case c.getenv("KUBERNETES_SERVICE_HOST") != "":
		return "kubernetes"
	case c.exists("/.dockerenv"):
		return "docker"
	case c.exists("/run/.containerenv"):
		return "podman"
	}
	cgroup := c.read("/proc/1/cgroup")
	for _, m := range []struct{ marker, name string }{
		{"kubepods", "kubernetes"}, {"docker", "docker"}, {"libpod", "podman"}, {"containerd", "container"}, {"lxc", "lxc"},
	} {
		if strings.Contains(cgroup, m.marker) {
			return m.name
		}
	}
	return c.getenv("container")
}

// systemd reports whether the process was started by systemd.
func (c *checker) systemd() bool {
	return c.getenv("INVOCATION_ID") != ""
}

// distro is what /etc/os-release says about the Linux distribution.
type distro struct {
	pretty string
	// family is debian, fedora, rhel, alpine, arch or "".
	family string
}

func (c *checker) distro() distro {
	var d distro
	var id string
	var like []string
	for _, line := range strings.Split(c.read("/etc/os-release"), "\n") {
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		switch key {
		case "PRETTY_NAME":
			d.pretty = val
		case "ID":
			id = val
		case "ID_LIKE":
			like = strings.Fields(val)
		}
	}
	for _, name := range append([]string{id}, like...) {
		switch name {
		case "debian", "ubuntu":
			d.family = "debian"
		case "alpine":
			d.family = "alpine"
		case "fedora":
			d.family = "fedora"
		case "rhel", "centos", "rocky", "almalinux", "ol":
			d.family = "rhel"
		case "arch", "manjaro":
			d.family = "arch"
		}
		if d.family != "" {
			break
		}
	}
	return d
}

// platform reports where Surfmonkey runs; it is what a bug report needs first.
func (c *checker) platform(context.Context) []Result {
	parts := []string{c.env.GOOS + "/" + c.env.GOARCH}
	if c.linux() {
		if d := c.distro(); d.pretty != "" {
			parts = append(parts, d.pretty)
		}
		if k := c.read("/proc/sys/kernel/osrelease"); k != "" {
			parts = append(parts, "kernel "+k)
		}
		if kind := c.container(); kind != "" {
			parts = append(parts, kind+" container")
		}
	}
	if c.env.CPUs > 0 {
		parts = append(parts, fmt.Sprintf("%d CPUs", c.env.CPUs))
	}
	return []Result{{Name: "platform", Status: Info, Detail: strings.Join(parts, ", ")}}
}

// humanBytes renders a size with a binary unit.
func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	suffix := "KMGTPE"[exp]
	if v >= 10 || v == float64(int64(v)) {
		return fmt.Sprintf("%.0f %ciB", v, suffix)
	}
	return fmt.Sprintf("%.1f %ciB", v, suffix)
}
