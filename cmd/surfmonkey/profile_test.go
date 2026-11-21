package main

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestProfileCommand captures a heap profile and the text form of the
// goroutine profile from an offline server, through the admin-protected
// /debug/pprof routes.
func TestProfileCommand(t *testing.T) {
	cfg := config.Default()
	cfg.Security.APIKeys = []string{"key-0123456789abcdef"}
	cfg.Security.AdminKeys = []string{"admin-0123456789abcdef"}
	cfg.Jobs.Enabled = false
	cfg.Metrics.Enabled = false
	srv, err := offlineServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	dir := t.TempDir()
	out := filepath.Join(dir, "heap.pprof")

	var stdout, stderr bytes.Buffer
	if code := cmdProfile([]string{"heap", "-o", out, "--url", ts.URL, "--key", "admin-0123456789abcdef"}, &stdout, &stderr); code != 0 {
		t.Fatalf("heap: exit %d: %s", code, stderr.String())
	}
	info, err := os.Stat(out)
	if err != nil || info.Size() == 0 {
		t.Fatalf("profile file: %v", err)
	}
	if !strings.Contains(stdout.String(), "go tool pprof") {
		t.Fatalf("stdout: %s", stdout.String())
	}
	stdout.Reset()
	if code := cmdProfile([]string{"goroutine", "--text", "--url", ts.URL, "--key", "admin-0123456789abcdef"}, &stdout, &stderr); code != 0 {
		t.Fatalf("goroutine text: exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "goroutine profile: total") {
		t.Fatalf("text profile: %s", stdout.String())
	}
	// A non-admin key is refused with advice.
	stderr.Reset()
	if code := cmdProfile([]string{"heap", "-o", filepath.Join(dir, "no.pprof"), "--url", ts.URL, "--key", "key-0123456789abcdef"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "admin scope") {
		t.Fatalf("non-admin: exit %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "no.pprof")); err == nil {
		t.Fatal("failed capture left a file behind")
	}
	// Unknown kinds and the help text.
	if code := cmdProfile([]string{"bogus"}, &stdout, &stderr); code != 2 {
		t.Fatalf("bogus kind: %d", code)
	}
	stdout.Reset()
	if code := cmdProfile(nil, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Usage: surfmonkey profile") {
		t.Fatalf("help: %d %s", code, stdout.String())
	}
	// With pprof disabled the routes do not exist.
	cfg2 := config.Default()
	cfg2.Security.AdminKeys = []string{"admin-0123456789abcdef"}
	cfg2.Telemetry.Pprof.Enabled = false
	cfg2.Jobs.Enabled = false
	srv2, err := offlineServer(cfg2)
	if err != nil {
		t.Fatal(err)
	}
	ts2 := httptest.NewServer(srv2.Handler())
	defer ts2.Close()
	stderr.Reset()
	if code := cmdProfile([]string{"heap", "-o", filepath.Join(dir, "off.pprof"), "--url", ts2.URL, "--key", "admin-0123456789abcdef"}, &stdout, &stderr); code != 1 {
		t.Fatalf("disabled pprof: exit %d: %s", code, stderr.String())
	}
}
