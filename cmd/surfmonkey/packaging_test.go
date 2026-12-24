package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"gopkg.in/yaml.v3"
)

// TestPackagedConfigsValidate loads every packaged configuration and checks it
// validates, so a packaging change cannot ship a config the server refuses.
func TestPackagedConfigsValidate(t *testing.T) {
	for _, rel := range []string{"linux/config.yaml", "macos/config.yaml", "docker/config.yaml", "windows/config.yaml", "bsd/freebsd/config.yaml", "bsd/openbsd/config.yaml"} {
		path := filepath.Join("..", "..", "packaging", rel)
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatal(err)
		}
		cfg := config.Default()
		if err := yaml.Unmarshal(data, cfg); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		switch rel {
		case "docker/config.yaml":
			if !cfg.Browser.SandboxFallback {
				t.Fatalf("%s: the container image keeps the sandbox fallback on", rel)
			}
		case "linux/config.yaml", "macos/config.yaml":
			if cfg.Browser.SandboxFallback {
				t.Fatalf("%s: packaged installs must not fall back silently", rel)
			}
		case "bsd/freebsd/config.yaml", "bsd/openbsd/config.yaml":
			// No release build embeds a browser on the BSDs, and the sandbox is
			// the system browser's own (on OpenBSD pledge and unveil, which
			// browser.noSandbox would switch off).
			if cfg.Browser.Source != "system" || cfg.Browser.NoSandbox {
				t.Fatalf("%s: want the system browser with its sandbox, got source %q, noSandbox %v", rel, cfg.Browser.Source, cfg.Browser.NoSandbox)
			}
		}
	}
}

// TestInstallerComponentsHaveTheirOwnGUIDs holds the Windows installer to what
// wix build holds it to, without needing Windows to find out.
func TestInstallerComponentsHaveTheirOwnGUIDs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "packaging", "windows", "surfmonkey.wxs"))
	if err != nil {
		t.Fatal(err)
	}
	components := regexp.MustCompile(`<Component Id="([^"]+)" Guid="([^"]+)"`).FindAllStringSubmatch(string(data), -1)
	if want := strings.Count(string(data), "<Component "); want == 0 || len(components) != want {
		t.Fatalf("read the GUIDs of %d of %d components", len(components), want)
	}
	owner := map[string]string{}
	for _, c := range components {
		guid := strings.ToLower(c[2])
		if other := owner[guid]; other != "" {
			t.Errorf("the components %s and %s have the GUID %s", other, c[1], guid)
		}
		owner[guid] = c[1]
	}
}

// TestSeccompProfile keeps the container seccomp profile well formed and
// checks the invariants that matter: the syscalls Chromium's sandbox and the
// Go runtime need are allowed, the administrative ones are not.
func TestSeccompProfile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "packaging", "docker", "seccomp.json"))
	if err != nil {
		t.Fatal(err)
	}
	var prof struct {
		DefaultAction string `json:"defaultAction"`
		ArchMap       []struct {
			Architecture string `json:"architecture"`
		} `json:"archMap"`
		Syscalls []struct {
			Names  []string `json:"names"`
			Action string   `json:"action"`
			Args   []any    `json:"args"`
		} `json:"syscalls"`
	}
	if err := json.Unmarshal(data, &prof); err != nil {
		t.Fatal(err)
	}
	if prof.DefaultAction != "SCMP_ACT_ERRNO" {
		t.Fatalf("default action %q", prof.DefaultAction)
	}
	arches := map[string]bool{}
	for _, a := range prof.ArchMap {
		arches[a.Architecture] = true
	}
	if !arches["SCMP_ARCH_X86_64"] || !arches["SCMP_ARCH_AARCH64"] {
		t.Fatalf("architectures: %v", arches)
	}
	allowed := map[string]bool{}
	for _, sc := range prof.Syscalls {
		if sc.Action != "SCMP_ACT_ALLOW" {
			t.Fatalf("unexpected action %q for %v", sc.Action, sc.Names)
		}
		for _, n := range sc.Names {
			if len(sc.Args) == 0 {
				allowed[n] = true
			}
		}
	}
	for _, need := range []string{
		// Chromium's namespace sandbox and its own seccomp-bpf layers.
		"clone", "clone3", "unshare", "chroot", "seccomp", "prctl", "capset", "setresuid", "setresgid",
		// The Go runtime, os/exec and the network stack.
		"futex", "epoll_pwait", "epoll_ctl", "pidfd_open", "pidfd_send_signal", "waitid", "wait4", "execve",
		"rt_sigaction", "rt_sigprocmask", "sigaltstack", "mmap", "munmap", "madvise", "getrandom", "socket",
		"connect", "accept4", "openat", "openat2", "close_range", "faccessat2", "sched_getaffinity", "tgkill",
		// Chromium itself.
		"memfd_create", "shmget", "shmat", "ioctl", "eventfd2", "inotify_init1", "sendmsg", "recvmsg",
		"socketpair", "mremap", "rseq", "membarrier", "statx", "copy_file_range", "io_uring_setup",
	} {
		if !allowed[need] {
			t.Errorf("%s must be allowed", need)
		}
	}
	for _, deny := range []string{
		"mount", "umount2", "pivot_root", "reboot", "swapon", "swapoff", "kexec_load", "kexec_file_load",
		"init_module", "finit_module", "delete_module", "bpf", "perf_event_open", "ptrace", "setns",
		"add_key", "request_key", "keyctl", "acct", "settimeofday", "clock_settime", "sethostname",
		"setdomainname", "open_by_handle_at", "name_to_handle_at", "userfaultfd", "nfsservctl", "vhangup",
	} {
		if allowed[deny] {
			t.Errorf("%s must not be allowed", deny)
		}
	}
}

// TestBSDServiceScripts keeps the rc.d scripts of the BSD archives well formed
// and in step with the configuration files that ship next to them.
func TestBSDServiceScripts(t *testing.T) {
	read := func(rel string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "packaging", "bsd", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	dataDir := func(rel string) string {
		t.Helper()
		var doc struct {
			DataDir string `yaml:"dataDir"`
		}
		if err := yaml.Unmarshal([]byte(read(rel)), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.DataDir
	}
	for _, rel := range []string{"freebsd/rc.d/surfmonkey", "openbsd/rc.d/surfmonkey"} {
		info, err := os.Stat(filepath.Join("..", "..", "packaging", "bsd", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		// A checkout on Windows has no executable bit; the mode is the one in git, which the packaging build reads.
		if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
			t.Errorf("%s must be executable: it is copied into rc.d as it is", rel)
		}
		if sh, err := exec.LookPath("sh"); err == nil {
			if out, err := exec.Command(sh, "-n", filepath.Join("..", "..", "packaging", "bsd", filepath.FromSlash(rel))).CombinedOutput(); err != nil {
				t.Errorf("%s does not parse: %v\n%s", rel, err, out)
			}
		}
	}

	free := read("freebsd/rc.d/surfmonkey")
	for _, want := range []string{
		"# PROVIDE: surfmonkey", "# REQUIRE: LOGIN NETWORKING", "# KEYWORD: shutdown",
		`rcvar="surfmonkey_enable"`, `: "${surfmonkey_enable:=NO}"`, `command="/usr/sbin/daemon"`, `procname="/usr/local/bin/surfmonkey"`,
		"-u ${surfmonkey_user}", "-p ${pidfile}", ` serve ${surfmonkey_args}"`, `extra_commands="reload"`, "run_rc_command",
	} {
		if !strings.Contains(free, want) {
			t.Errorf("FreeBSD rc.d script lacks %q", want)
		}
	}
	// rc.subr puts surfmonkey_flags in front of command_args, that is, in front
	// of daemon(8)'s own options, so the script must not take them there.
	if strings.Contains(free, "${surfmonkey_flags}") {
		t.Error("FreeBSD rc.d script passes surfmonkey_flags on; rc.subr would hand them to daemon(8)")
	}
	// The defaults point at the files the archive ships.
	if want := `: "${surfmonkey_config:=/usr/local/etc/surfmonkey/config.yaml}"`; !strings.Contains(free, want) {
		t.Errorf("FreeBSD rc.d script: want %s", want)
	}
	if dir := dataDir("freebsd/config.yaml"); !strings.Contains(free, `: "${surfmonkey_home:=`+dir+`}"`) {
		t.Errorf("FreeBSD rc.d script: surfmonkey_home must be the dataDir of config.yaml (%s)", dir)
	}

	open := read("openbsd/rc.d/surfmonkey")
	for _, want := range []string{
		`daemon="/usr/local/bin/surfmonkey"`, `daemon_flags="serve --config /etc/surfmonkey/config.yaml"`, `daemon_user="_surfmonkey"`,
		`daemon_logger="daemon.info"`, ". /etc/rc.d/rc.subr", "rc_bg=YES", "rc_cmd $1",
	} {
		if !strings.Contains(open, want) {
			t.Errorf("OpenBSD rc.d script lacks %q", want)
		}
	}
	if dir := dataDir("openbsd/config.yaml"); dir != "/var/surfmonkey" {
		t.Errorf("OpenBSD dataDir %q: the docs make it the home of _surfmonkey, /var/surfmonkey", dir)
	}
}
