package hostcheck

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"
)

// fakeHost is a machine the tests describe file by file.
type fakeHost struct {
	goos    string
	euid    int
	env     map[string]string
	files   map[string]string
	exists  map[string]bool
	cmds    map[string]string // "name arg arg" -> standard output
	cmdErrs map[string]error
	fonts   []string

	total, free uint64
	statErr     error
	soft, hard  uint64
	nofileErr   error
	now         time.Time
	built       time.Time
	probe       error
	probed      bool
	noProbe     bool
}

var epoch = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

const ubuntuRelease = `NAME="Ubuntu"
VERSION="24.04.1 LTS (Noble Numbat)"
ID=ubuntu
ID_LIKE=debian
PRETTY_NAME="Ubuntu 24.04.1 LTS"
`

// newHost is an Ubuntu 24.04 machine with nothing wrong with it.
func newHost() *fakeHost {
	return &fakeHost{
		goos: "linux",
		euid: 1000,
		env:  map[string]string{},
		files: map[string]string{
			"/etc/os-release":                                        ubuntuRelease,
			"/proc/sys/kernel/osrelease":                             "6.8.0-45-generic\n",
			"/proc/sys/user/max_user_namespaces":                     "63704\n",
			"/proc/sys/kernel/unprivileged_userns_clone":             "1\n",
			"/sys/module/apparmor/parameters/enabled":                "Y\n",
			"/proc/self/attr/apparmor/current":                       "unconfined\n",
			"/proc/self/status":                                      "Name:\tsurfmonkey\nSeccomp:\t0\n",
			"/proc/sys/kernel/apparmor_restrict_unprivileged_userns": "0\n",
		},
		exists:  map[string]bool{},
		cmds:    map[string]string{},
		cmdErrs: map[string]error{},
		total:   1 << 30, free: 1 << 29,
		soft: 65536, hard: 65536,
		now:    epoch,
		built:  epoch.Add(-72 * time.Hour),
		probed: true,
	}
}

func (h *fakeHost) Env() Env {
	e := Env{
		GOOS: h.goos, GOARCH: "amd64", CPUs: 8, Euid: h.euid,
		Getenv: func(k string) string { return h.env[k] },
		ReadFile: func(p string) ([]byte, error) {
			if s, ok := h.files[p]; ok {
				return []byte(s), nil
			}
			return nil, fs.ErrNotExist
		},
		Exists:    func(p string) bool { _, ok := h.files[p]; return ok || h.exists[p] },
		FontFiles: func() []string { return h.fonts },
		Statfs: func(p string) (uint64, uint64, error) {
			if p != "/dev/shm" {
				return 0, 0, fmt.Errorf("unexpected statfs %s", p)
			}
			return h.total, h.free, h.statErr
		},
		Nofile: func() (uint64, uint64, error) { return h.soft, h.hard, h.nofileErr },
		LookPath: func(name string) (string, error) {
			for key := range h.cmds {
				if strings.HasPrefix(key, name+" ") || key == name {
					return "/usr/bin/" + name, nil
				}
			}
			for key := range h.cmdErrs {
				if strings.HasPrefix(key, name+" ") || key == name {
					return "/usr/bin/" + name, nil
				}
			}
			return "", errors.New("not found")
		},
		Run: func(_ context.Context, name string, args ...string) (string, error) {
			key := strings.Join(append([]string{name}, args...), " ")
			if err, ok := h.cmdErrs[key]; ok {
				return "", err
			}
			if out, ok := h.cmds[key]; ok {
				return out, nil
			}
			return "", fmt.Errorf("unexpected command %q", key)
		},
		Now:        func() time.Time { return h.now },
		ExeModTime: func() (time.Time, error) { return h.built, nil },
	}
	if !h.noProbe {
		e.ProbeUserns = func(context.Context) error { return h.probe }
	}
	return e
}

// run runs every check and returns the results by name.
func (h *fakeHost) run(opts Options) map[string]Result {
	out := map[string]Result{}
	for _, r := range Run(context.Background(), h.Env(), opts) {
		out[r.Name] = r
	}
	return out
}

func want(t *testing.T, r Result, status Status, detail ...string) {
	t.Helper()
	if r.Status != status {
		t.Fatalf("%s: status %s, want %s\ndetail: %s\nfix: %s", r.Name, r.Status, status, r.Detail, r.Fix)
	}
	for _, d := range detail {
		if !strings.Contains(r.Detail, d) {
			t.Fatalf("%s: detail lacks %q:\n%s", r.Name, d, r.Detail)
		}
	}
}

func wantFix(t *testing.T, r Result, fix ...string) {
	t.Helper()
	if r.Fix == "" {
		t.Fatalf("%s: no fix\ndetail: %s", r.Name, r.Detail)
	}
	for _, f := range fix {
		if !strings.Contains(r.Fix, f) {
			t.Fatalf("%s: fix lacks %q:\n%s", r.Name, f, r.Fix)
		}
	}
}

func TestPlatform(t *testing.T) {
	h := newHost()
	h.exists["/.dockerenv"] = true
	want(t, h.run(Options{})["platform"], Info, "linux/amd64", "Ubuntu 24.04.1 LTS", "kernel 6.8.0-45-generic", "docker container", "8 CPUs")

	h = newHost()
	h.env["KUBERNETES_SERVICE_HOST"] = "10.0.0.1"
	want(t, h.run(Options{})["platform"], Info, "kubernetes container")

	h = newHost()
	h.files["/proc/1/cgroup"] = "0::/system.slice/docker-abc.scope\n"
	want(t, h.run(Options{})["platform"], Info, "docker container")

	h = newHost()
	want(t, h.run(Options{})["platform"], Info, "linux/amd64")
	if strings.Contains(h.run(Options{})["platform"].Detail, "container") {
		t.Fatal("a plain host is not a container")
	}

	h = newHost()
	h.goos = "darwin"
	results := Run(context.Background(), h.Env(), Options{})
	for _, r := range results {
		switch r.Name {
		case "platform", "files":
		default:
			t.Errorf("a Linux-only check ran on darwin: %+v", r)
		}
	}
}

func TestShm(t *testing.T) {
	h := newHost()
	want(t, h.run(Options{})["shm"], OK, "1 GiB", "512 MiB free")

	// Docker's default size.
	h = newHost()
	h.exists["/.dockerenv"] = true
	h.total, h.free = 64<<20, 60<<20
	r := h.run(Options{})["shm"]
	want(t, r, Warn, "64 MiB", "crash renderers", "512 MiB")
	wantFix(t, r, "--shm-size=1g", "shm_size: 1gb", `--disable-dev-shm-usage`)

	h = newHost()
	h.total, h.free = 64<<20, 60<<20
	wantFix(t, h.run(Options{})["shm"], "sudo mount -o remount,size=1g /dev/shm", "/etc/fstab")
	h.euid = 0
	if f := h.run(Options{})["shm"].Fix; strings.Contains(f, "sudo") || !strings.Contains(f, "mount -o remount") {
		t.Fatalf("root needs no sudo: %s", f)
	}

	h = newHost()
	h.env["KUBERNETES_SERVICE_HOST"] = "10.0.0.1"
	h.total, h.free = 64<<20, 60<<20
	wantFix(t, h.run(Options{})["shm"], "emptyDir", "medium: Memory")

	// A browser told not to use /dev/shm does not care how big it is.
	h = newHost()
	h.total, h.free = 64<<20, 60<<20
	want(t, h.run(Options{BrowserArgs: []string{"--lang=en", "--disable-dev-shm-usage"}})["shm"], Info, "--disable-dev-shm-usage")

	// Big enough, but nearly full.
	h = newHost()
	h.free = 8 << 20
	r = h.run(Options{MinFreeShmBytes: 16 << 20})["shm"]
	want(t, r, Warn, "8 MiB free", "minFreeShmBytes (16 MiB)", "insufficient_resources")
	wantFix(t, r, "ls -lhS /dev/shm", "--disable-dev-shm-usage")

	h = newHost()
	h.statErr = errors.New("no such file or directory")
	want(t, h.run(Options{})["shm"], Warn, "not available")
}

func TestUserns(t *testing.T) {
	h := newHost()
	want(t, h.run(Options{})["userns"], OK, "created user, PID and network namespaces")

	// Without a probe the sysctls decide.
	h.noProbe = true
	want(t, h.run(Options{})["userns"], OK, "enabled", "63704")

	h = newHost()
	h.files["/proc/sys/user/max_user_namespaces"] = "0\n"
	r := h.run(Options{SandboxFallback: true})["userns"]
	want(t, r, Warn, "user.max_user_namespaces is 0", "without its sandbox (browser.sandboxFallback is on)")
	wantFix(t, r, "sudo sysctl -w user.max_user_namespaces=15000", "/etc/sysctl.d/60-surfmonkey.conf")

	h = newHost()
	h.files["/proc/sys/kernel/unprivileged_userns_clone"] = "0\n"
	r = h.run(Options{})["userns"]
	want(t, r, Warn, "kernel.unprivileged_userns_clone is 0", "will not start while browser.sandboxFallback is off")
	wantFix(t, r, "sudo sysctl -w kernel.unprivileged_userns_clone=1")

	// In a container the sysctl belongs to the host.
	h.exists["/.dockerenv"] = true
	wantFix(t, h.run(Options{})["userns"], "on the container host")

	// A seccomp filter in a container is Docker's default profile.
	h = newHost()
	h.exists["/.dockerenv"] = true
	h.files["/proc/self/status"] = "Seccomp:\t2\n"
	h.probe = errors.New("operation not permitted")
	r = h.run(Options{SandboxFallback: true})["userns"]
	want(t, r, Warn, "operation not permitted", "seccomp filter blocks them")
	wantFix(t, r, "--security-opt seccomp=seccomp.json", "packaging/docker/seccomp.json", "browser.sandboxFallback: true")

	// AppArmor's restriction points to the apparmor check.
	h = newHost()
	h.files["/proc/sys/kernel/apparmor_restrict_unprivileged_userns"] = "1\n"
	h.probe = errors.New("operation not permitted")
	r = h.run(Options{})["userns"]
	want(t, r, Warn, "AppArmor restricts")
	wantFix(t, r, "apparmor check")

	h = newHost()
	h.probe = errors.New("operation not permitted")
	want(t, h.run(Options{})["userns"], Warn, "the kernel refused")

	h = newHost()
	want(t, h.run(Options{NoSandbox: true})["userns"], Info, "browser.noSandbox")
}

func TestAppArmor(t *testing.T) {
	h := newHost()
	h.files["/sys/module/apparmor/parameters/enabled"] = "N\n"
	want(t, h.run(Options{})["apparmor"], Info, "not enabled")

	h = newHost()
	want(t, h.run(Options{})["apparmor"], OK, "unconfined", "not restricted")

	h = newHost()
	h.files["/proc/self/attr/apparmor/current"] = "docker-default (enforce)\n"
	want(t, h.run(Options{})["apparmor"], OK, "confined by docker-default (enforce)")

	// The kernel without the stacked-LSM attribute path.
	h = newHost()
	delete(h.files, "/proc/self/attr/apparmor/current")
	h.files["/proc/self/attr/current"] = "snap.foo (enforce)\n"
	want(t, h.run(Options{})["apparmor"], OK, "confined by snap.foo")

	restricted := func() *fakeHost {
		h := newHost()
		h.files["/proc/sys/kernel/apparmor_restrict_unprivileged_userns"] = "1\n"
		return h
	}
	h = restricted()
	h.exists["/etc/apparmor.d/surfmonkey-browser"] = true
	want(t, h.run(Options{})["apparmor"], OK, "restricted", "surfmonkey-browser grants them")

	h = restricted()
	want(t, h.run(Options{NoSandbox: true})["apparmor"], Info, "irrelevant")

	// The fix names the unpacked browser by a pattern, so an upgrade keeps working.
	r := restricted().run(Options{BundleDir: "/var/cache/surfmonkey/browser", BrowserExe: "/var/cache/surfmonkey/browser/136.0.1/chrome-headless-shell", SandboxFallback: true})["apparmor"]
	want(t, r, Warn, "no profile grants them", "without its sandbox")
	wantFix(t, r,
		"sudo tee /etc/apparmor.d/surfmonkey-browser",
		"profile surfmonkey-browser /var/cache/surfmonkey/browser/*/chrome-headless-shell flags=(unconfined) {",
		"  userns,",
		"sudo apparmor_parser -r /etc/apparmor.d/surfmonkey-browser",
		"sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0")

	// A system browser is named exactly; spaces are quoted; root needs no sudo.
	rh := restricted()
	rh.euid = 0
	r = rh.run(Options{BundleDir: "/var/cache/surfmonkey/browser", BrowserExe: "/opt/My Chrome/chrome"})["apparmor"]
	wantFix(t, r, `profile surfmonkey-browser "/opt/My Chrome/chrome" flags=(unconfined) {`)
	if strings.Contains(r.Fix, "sudo") {
		t.Fatalf("root needs no sudo:\n%s", r.Fix)
	}
	// Nothing known about the browser: a placeholder to edit.
	wantFix(t, restricted().run(Options{})["apparmor"], "/path/to/chromium")
}

func TestFiles(t *testing.T) {
	h := newHost()
	want(t, h.run(Options{MaxSessions: 100})["files"], OK, "65536 open files")

	h = newHost()
	h.soft, h.hard = 1024, 4096
	r := h.run(Options{MaxSessions: 100})["files"]
	want(t, r, Warn, "1024 open files allowed (hard limit 4096)", "at least 4096", "too many open files")
	wantFix(t, r, "ulimit -n 65536", "/etc/security/limits.d/surfmonkey.conf")

	// Many sessions need more than the floor.
	h = newHost()
	h.soft, h.hard = 8192, 8192
	want(t, h.run(Options{MaxSessions: 100})["files"], OK)
	want(t, h.run(Options{MaxSessions: 2000})["files"], Warn, "at least 17024")

	h = newHost()
	h.soft, h.hard = 1024, 1024
	h.env["INVOCATION_ID"] = "abc"
	wantFix(t, h.run(Options{})["files"], "sudo systemctl edit surfmonkey", "LimitNOFILE=65536", "sudo systemctl restart surfmonkey")

	h.exists["/.dockerenv"] = true
	wantFix(t, h.run(Options{})["files"], "--ulimit nofile=65536:65536", "ulimits")

	h = newHost()
	h.nofileErr = errors.New("unsupported")
	if _, ok := h.run(Options{})["files"]; ok {
		t.Fatal("a limit that cannot be read is not reported")
	}
}

func TestClock(t *testing.T) {
	timedatectl := "timedatectl show -p NTPSynchronized"
	h := newHost()
	h.cmds[timedatectl] = "NTPSynchronized=yes\n"
	want(t, h.run(Options{})["clock"], OK, "synchronised with NTP (timedatectl)")

	h = newHost()
	h.cmds[timedatectl] = "NTPSynchronized=no\n"
	r := h.run(Options{})["clock"]
	want(t, r, Warn, "not synchronised", "TLS certificates")
	wantFix(t, r, "sudo timedatectl set-ntp true", "chrony")
	h.exists["/.dockerenv"] = true
	wantFix(t, h.run(Options{})["clock"], "on the container host")

	// chrony, in sync and off.
	chrony := func(leap, offset string) *fakeHost {
		h := newHost()
		h.cmds["chronyc tracking"] = "Reference ID    : A9FEA97B\nStratum         : 4\nSystem time     : " + offset + " seconds fast of NTP time\nLeap status     : " + leap + "\n"
		return h
	}
	want(t, chrony("Normal", "0.000012345").run(Options{})["clock"], OK, "chrony")
	r = chrony("Normal", "3.250000000").run(Options{})["clock"]
	want(t, r, Warn, "3.25s off NTP time")
	wantFix(t, r, "sudo chronyc makestep", "systemctl enable --now chrony")
	r = chrony("Not synchronised", "0.0").run(Options{})["clock"]
	want(t, r, Warn, "not synchronised", "not synchronised with NTP (chrony: not synchronised)")

	// timedatectl without systemd falls through to chrony.
	h = chrony("Normal", "0.000001")
	h.cmdErrs[timedatectl] = errors.New("System has not been booted with systemd")
	want(t, h.run(Options{})["clock"], OK, "chrony")

	h = newHost()
	h.exists["/run/systemd/timesync/synchronized"] = true
	want(t, h.run(Options{})["clock"], OK, "systemd-timesyncd")

	// Nothing to ask.
	h = newHost()
	want(t, h.run(Options{})["clock"], Info, "cannot tell")
	h.exists["/.dockerenv"] = true
	want(t, h.run(Options{})["clock"], Info, "host's clock")

	// A clock that was never set is older than the binary.
	h = newHost()
	h.now = time.Date(1970, 1, 1, 0, 5, 0, 0, time.UTC)
	h.cmds[timedatectl] = "NTPSynchronized=yes\n"
	r = h.run(Options{})["clock"]
	want(t, r, Warn, "1970-01-01", "before this executable was built", "not yet valid")
	wantFix(t, r, "timedatectl set-ntp true")
}

const fullFonts = `DejaVu Sans:lang=aa|ab|af|en
Noto Sans CJK JP,Noto Sans CJK JP Regular:lang=ja
Noto Sans CJK KR,Noto Sans CJK KR Regular:lang=ko
Noto Sans CJK SC,Noto Sans CJK SC Regular:lang=zh-cn
Noto Sans CJK TC:lang=zh-tw|zh-hk
Noto Color Emoji:lang=und-zsye
`

func TestFontsFontconfig(t *testing.T) {
	fcList := "fc-list : family lang"
	h := newHost()
	h.cmds[fcList] = fullFonts
	want(t, h.run(Options{})["fonts"], OK, "6 fonts", "Chinese, Japanese and Korean (Noto Sans CJK JP)", "emoji (Noto Color Emoji)")

	// Japanese only, no emoji.
	h = newHost()
	h.cmds[fcList] = "DejaVu Sans:lang=en\nIPAGothic,IPA Gothic:lang=ja\n"
	r := h.run(Options{})["fonts"]
	want(t, r, Warn, "2 fonts", "none for Chinese, Korean and emoji", "empty boxes")
	wantFix(t, r, "sudo apt-get install -y --no-install-recommends fonts-noto-cjk fonts-noto-color-emoji")
	if strings.Contains(r.Fix, "update") {
		t.Fatalf("a host does not need apt-get update:\n%s", r.Fix)
	}

	// Only emoji missing: only the emoji package is named.
	h = newHost()
	h.cmds[fcList] = strings.ReplaceAll(fullFonts, "Noto Color Emoji:lang=und-zsye\n", "")
	r = h.run(Options{})["fonts"]
	want(t, r, Warn, "none for emoji")
	if !strings.Contains(r.Fix, "fonts-noto-color-emoji") || strings.Contains(r.Fix, "cjk") {
		t.Fatalf("fix names the wrong packages: %s", r.Fix)
	}
	// Only CJK missing.
	h = newHost()
	h.cmds[fcList] = "Noto Color Emoji:lang=und-zsye\nDejaVu Sans:lang=en\n"
	r = h.run(Options{})["fonts"]
	if !strings.Contains(r.Fix, "fonts-noto-cjk") || strings.Contains(r.Fix, "emoji") {
		t.Fatalf("fix names the wrong packages: %s", r.Fix)
	}

	// Containers refresh the package lists first, as a Dockerfile must.
	h.exists["/.dockerenv"] = true
	h.euid = 0
	wantFix(t, h.run(Options{})["fonts"], "apt-get update && apt-get install -y --no-install-recommends fonts-noto-cjk")

	h = newHost()
	h.cmds[fcList] = ""
	want(t, h.run(Options{})["fonts"], Warn, "no fonts are installed")
	wantFix(t, h.run(Options{})["fonts"], "fonts-liberation", "fonts-dejavu-core", "fonts-noto-cjk", "fonts-noto-color-emoji")
}

func TestFontsWithoutFontconfig(t *testing.T) {
	// Minimal images ship fonts but not fc-list: the file names tell.
	h := newHost()
	h.fonts = []string{"DejaVuSans.ttf", "NotoSansCJK-Regular.ttc", "NotoColorEmoji.ttf", "LiberationSans-Regular.ttf"}
	want(t, h.run(Options{})["fonts"], OK, "4 fonts", "NotoSansCJK-Regular.ttc", "NotoColorEmoji.ttf")

	h.fonts = []string{"DejaVuSans.ttf", "wqy-microhei.ttc", "NotoColorEmoji.ttf"}
	want(t, h.run(Options{})["fonts"], Warn, "none for Japanese and Korean")

	h.fonts = []string{"DejaVuSans.ttf", "Twemoji.ttf", "SourceHanSansSC-Regular.otf", "NanumGothic.ttf", "ipag.ttf"}
	want(t, h.run(Options{})["fonts"], OK)

	h.fonts = []string{"DejaVuSans.ttf", "LiberationSans-Regular.ttf"}
	want(t, h.run(Options{})["fonts"], Warn, "none for Chinese, Japanese, Korean and emoji")

	h.fonts = nil
	want(t, h.run(Options{})["fonts"], Warn, "no fonts are installed")

	// Neither fc-list nor a font directory listing: nothing to say.
	h = newHost()
	e := h.Env()
	e.FontFiles = nil
	for _, r := range Run(context.Background(), e, Options{}) {
		if r.Name == "fonts" {
			t.Fatalf("unexpected result: %+v", r)
		}
	}
}

func TestFontFixPerDistribution(t *testing.T) {
	for _, c := range []struct {
		release string
		want    []string
	}{
		{"ID=debian\nPRETTY_NAME=\"Debian GNU/Linux 12\"\n", []string{"sudo apt-get install -y --no-install-recommends fonts-noto-cjk fonts-noto-color-emoji"}},
		{"ID=linuxmint\nID_LIKE=\"ubuntu debian\"\n", []string{"apt-get install", "fonts-noto-cjk"}},
		{"ID=alpine\n", []string{"sudo apk add --no-cache font-noto-cjk font-noto-emoji"}},
		{"ID=fedora\n", []string{"sudo dnf install -y google-noto-sans-cjk-fonts google-noto-color-emoji-fonts"}},
		{"ID=rocky\nID_LIKE=\"rhel centos fedora\"\n", []string{"sudo dnf install -y google-noto-sans-cjk-ttc-fonts google-noto-emoji-color-fonts"}},
		{"ID=arch\n", []string{"sudo pacman -S --needed --noconfirm noto-fonts-cjk noto-fonts-emoji"}},
		{"ID=manjaro\nID_LIKE=arch\n", []string{"pacman"}},
		{"ID=gentoo\n", []string{"fc-cache -f", "/usr/local/share/fonts"}},
	} {
		h := newHost()
		h.files["/etc/os-release"] = c.release
		h.cmds["fc-list : family lang"] = "DejaVu Sans:lang=en\n"
		r := h.run(Options{})["fonts"]
		wantFix(t, r, c.want...)
	}
}

func TestRunOrder(t *testing.T) {
	h := newHost()
	h.cmds["fc-list : family lang"] = fullFonts
	h.cmds["timedatectl show -p NTPSynchronized"] = "NTPSynchronized=yes\n"
	names := make([]string, 0, 8)
	for _, r := range Run(context.Background(), h.Env(), Options{}) {
		names = append(names, r.Name)
		if r.Status == Warn || r.Status == Fail {
			t.Errorf("a healthy host produced %+v", r)
		}
		if r.Fix != "" && r.Status != Warn && r.Status != Fail {
			t.Errorf("%s has a fix although nothing is wrong", r.Name)
		}
	}
	if got := strings.Join(names, ","); got != "platform,shm,userns,apparmor,files,clock,fonts" {
		t.Fatalf("order: %s", got)
	}
}

func TestHelpers(t *testing.T) {
	for n, w := range map[uint64]string{0: "0 B", 1023: "1023 B", 1024: "1 KiB", 64 << 20: "64 MiB", 1 << 30: "1 GiB", 1536 << 20: "1.5 GiB", 15 << 30: "15 GiB"} {
		if got := humanBytes(n); got != w {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, w)
		}
	}
	if got := joinAnd([]string{"a"}); got != "a" {
		t.Error(got)
	}
	if got := joinAnd([]string{"a", "b", "c"}); got != "a, b and c" {
		t.Error(got)
	}
	leap, off := parseChrony("Leap status     : Normal\nSystem time     : 0.5 seconds slow of NTP time\n")
	if leap != "Normal" || off != 500*time.Millisecond {
		t.Errorf("parseChrony: %q %v", leap, off)
	}
}

// TestSystem runs the checks against the machine the tests run on. It cannot
// know what it finds, only that the probes work and report something sane.
func TestSystem(t *testing.T) {
	env := System()
	env.ProbeUserns = nil // starting a process is the doctor's business, not a unit test's
	results := Run(context.Background(), env, Options{MaxSessions: 100})
	if len(results) == 0 || results[0].Name != "platform" {
		t.Fatalf("no platform line: %+v", results)
	}
	seen := map[string]bool{}
	for _, r := range results {
		if r.Detail == "" {
			t.Errorf("%s has no detail", r.Name)
		}
		if seen[r.Name] {
			t.Errorf("%s reported twice", r.Name)
		}
		seen[r.Name] = true
		switch r.Status {
		case OK, Info:
			if r.Fix != "" {
				t.Errorf("%s: fix without a problem: %s", r.Name, r.Fix)
			}
		case Warn:
			if r.Fix == "" {
				t.Errorf("%s: a warning without a fix: %s", r.Name, r.Detail)
			}
		default:
			t.Errorf("%s: unexpected status %s", r.Name, r.Status)
		}
	}
	if _, _, err := env.Statfs("/"); env.Statfs != nil && err != nil && env.GOOS != "windows" {
		t.Errorf("statfs /: %v", err)
	}
	if out, err := env.Run(context.Background(), "go", "version"); err == nil && !strings.HasPrefix(out, "go version") {
		t.Errorf("run: %q", out)
	}
	if _, err := env.ExeModTime(); err != nil {
		t.Errorf("exe mod time: %v", err)
	}
	if env.Now().IsZero() || env.CPUs < 1 {
		t.Errorf("env: %+v", env)
	}
}
