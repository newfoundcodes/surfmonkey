package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/hostcheck"
)

// troubledHost is a Docker container on a Debian host with everything that
// goes wrong in containers going wrong: a small /dev/shm, a seccomp filter
// that blocks the sandbox, no CJK or emoji fonts and a low file limit.
func troubledHost() hostcheck.Env {
	files := map[string]string{
		"/etc/os-release":                         "ID=debian\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\n",
		"/proc/sys/kernel/osrelease":              "6.1.0\n",
		"/proc/sys/user/max_user_namespaces":      "31000\n",
		"/proc/self/status":                       "Seccomp:\t2\n",
		"/sys/module/apparmor/parameters/enabled": "N\n",
		"/.dockerenv":                             "",
	}
	return hostcheck.Env{
		GOOS: "linux", GOARCH: "amd64", CPUs: 4, Euid: 1000,
		Getenv: func(string) string { return "" },
		ReadFile: func(p string) ([]byte, error) {
			if s, ok := files[p]; ok {
				return []byte(s), nil
			}
			return nil, fs.ErrNotExist
		},
		Exists:    func(p string) bool { _, ok := files[p]; return ok },
		FontFiles: func() []string { return []string{"DejaVuSans.ttf", "LiberationSans-Regular.ttf"} },
		Statfs:    func(string) (uint64, uint64, error) { return 64 << 20, 60 << 20, nil },
		Nofile:    func() (uint64, uint64, error) { return 1024, 1024, nil },
		LookPath:  func(string) (string, error) { return "", errors.New("not found") },
		Run:       func(context.Context, string, ...string) (string, error) { return "", errors.New("no commands here") },
		Now:       time.Now,
		ProbeUserns: func(context.Context) error {
			return errors.New("operation not permitted")
		},
	}
}

func runDoctor(t *testing.T, env hostcheck.Env, args ...string) (int, string, string) {
	t.Helper()
	clearSurfmonkeyEnv(t)
	old := doctorHost
	doctorHost = func() hostcheck.Env { return env }
	t.Cleanup(func() { doctorHost = old })
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"doctor", "--skip-browser", "--jobs.enabled=false", "--browser.sandbox-fallback=true"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestDoctorGivesAFixForEveryWarning(t *testing.T) {
	code, out, errOut := runDoctor(t, troubledHost())
	if code != 0 {
		t.Fatalf("warnings must not fail the doctor: exit %d\n%s\n%s", code, out, errOut)
	}
	mustContain(t, "doctor", out,
		"[INFO] platform", "Debian GNU/Linux 12", "docker container",
		"[WARN] shm", "64 MiB", "fix: start the container with --shm-size=1g (Compose: shm_size: 1gb)",
		"or set browser.args: [\"--disable-dev-shm-usage\"]",
		"[WARN] userns", "seccomp filter blocks them", "fix: start the container with --security-opt seccomp=seccomp.json",
		"[WARN] files", "1024 open files", "--ulimit nofile=65536:65536",
		"[WARN] fonts", "none for Chinese, Japanese, Korean and emoji", "fix: sudo apt-get update && sudo apt-get install -y --no-install-recommends fonts-noto-cjk fonts-noto-color-emoji",
		"[INFO] browser", "--skip-browser",
		"all checks passed,", "warning(s) worth a look")
	// Where it runs comes before who runs it.
	if strings.Index(out, "] platform") > strings.Index(out, "] user") {
		t.Fatalf("platform after user:\n%s", out)
	}
	// Every warning is followed by its fix.
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "[WARN]") && (i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "       fix: ")) {
			t.Errorf("warning without a fix: %q", l)
		}
	}
}

func TestDoctorStrictFailsOnWarnings(t *testing.T) {
	code, out, _ := runDoctor(t, troubledHost(), "--strict")
	if code != 1 || !strings.Contains(out, "failing because of --strict") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	healthy := troubledHost()
	healthy.Statfs = func(string) (uint64, uint64, error) { return 2 << 30, 2 << 30, nil }
	healthy.ProbeUserns = func(context.Context) error { return nil }
	healthy.FontFiles = func() []string { return []string{"NotoSansCJK-Regular.ttc", "NotoColorEmoji.ttf"} }
	healthy.Nofile = func() (uint64, uint64, error) { return 65536, 65536, nil }
	healthy.Run = func(_ context.Context, name string, _ ...string) (string, error) {
		return "NTPSynchronized=yes\n", nil
	}
	healthy.LookPath = func(name string) (string, error) {
		if name == "timedatectl" {
			return "/usr/bin/timedatectl", nil
		}
		return "", errors.New("not found")
	}
	code, out, errOut := runDoctor(t, healthy, "--security.api-keys=0123456789abcdef0123")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "[WARN]") && !strings.Contains(line, "user") && !strings.Contains(line, "embedded") {
			t.Errorf("a healthy host warns: %s", line)
		}
	}
}

func TestDoctorJSON(t *testing.T) {
	code, out, errOut := runDoctor(t, troubledHost(), "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var doc doctorDocument
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if doc.Status != hostcheck.Warn || doc.Version == "" {
		t.Fatalf("document: %+v", doc)
	}
	byName := map[string]hostcheck.Result{}
	for _, c := range doc.Checks {
		byName[c.Name] = c
	}
	for _, name := range []string{"config", "validate", "platform", "shm", "userns", "files", "fonts", "browser"} {
		if _, ok := byName[name]; !ok {
			t.Errorf("no %s check in %v", name, doc.Checks)
		}
	}
	if r := byName["shm"]; r.Status != hostcheck.Warn || !strings.Contains(r.Fix, "--shm-size=1g") {
		t.Errorf("shm: %+v", r)
	}
	// JSON mode prints nothing but the document.
	if strings.HasPrefix(strings.TrimSpace(out), "surfmonkey") || strings.Contains(out, "all checks passed") {
		t.Errorf("text leaked into JSON:\n%s", out)
	}
}

func TestDoctorReportsFailures(t *testing.T) {
	var stdout, stderr bytes.Buffer
	old := doctorHost
	doctorHost = troubledHost
	t.Cleanup(func() { doctorHost = old })
	// An invalid configuration is a failed check with advice, not a crash.
	code := run([]string{"doctor", "--skip-browser", "--jobs.enabled=false", "--server.port=70000"}, &stdout, &stderr)
	out := stdout.String()
	if code != 1 || !strings.Contains(out, "[FAIL] validate") || !strings.Contains(out, "fix: fix the setting named above") || !strings.Contains(out, "1 check(s) failed") {
		t.Fatalf("exit %d\n%s\n%s", code, out, stderr.String())
	}
	if code := run([]string{"doctor", "--bogus"}, &stdout, &stderr); code != 2 {
		t.Fatalf("unknown flag: exit %d", code)
	}
	stderr.Reset()
	if code := run([]string{"doctor", "-h"}, &stdout, &stderr); code != 0 || !strings.Contains(stderr.String(), "Usage: surfmonkey doctor") {
		t.Fatalf("help: exit %d %s", code, stderr.String())
	}
}

func TestDoctorTakesTheSystemBrowserOnFreeBSDForGranted(t *testing.T) {
	if bundled.Available() {
		t.Skip("this build embeds a browser")
	}
	env := troubledHost()
	env.GOOS, env.GOARCH = "freebsd", "amd64"
	code, out, errOut := runDoctor(t, env)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	mustContain(t, "doctor", out, "[INFO] embedded", "Chrome for Testing has no build for freebsd/amd64")
	if strings.Contains(out, "[WARN] embedded") {
		t.Fatalf("no release build can embed a browser on FreeBSD, so there is nothing to warn about:\n%s", out)
	}
}
