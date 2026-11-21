package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"gopkg.in/yaml.v3"
)

// TestPackagedConfigsValidate loads every packaged configuration and checks it
// validates, so a packaging change cannot ship a config the server refuses.
func TestPackagedConfigsValidate(t *testing.T) {
	for _, rel := range []string{"linux/config.yaml", "macos/config.yaml", "docker/config.yaml", "windows/config.yaml"} {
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
		}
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
