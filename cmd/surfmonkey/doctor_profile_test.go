package main

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// profileLine matches the profile check of the report, not other lines that
// happen to mention a profile (the seccomp one does).
var profileLine = regexp.MustCompile(`(?m)^\[.{4}\] profile\s`)

func TestDoctorReportsTheProfile(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		wantLine string // a line of the output, or "" when there is no profile line
		wantCode int
		wantFix  string
	}{
		{name: "none", args: nil, wantLine: ""},
		{name: "development", args: []string{"--profile", "development"}, wantLine: "[ OK ] profile        development: Local work"},
		{name: "production with a key", args: []string{"--profile", "production", "--security.api-keys", "secret"}, wantLine: "[ OK ] profile        production: Shared service"},
		{name: "production without a key", args: []string{"--profile", "production"}, wantLine: "[FAIL] profile        production: no API key and no required client certificate, so serve would refuse to start", wantCode: 1, wantFix: "surfmonkey keys create NAME"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			code, out, _ := runDoctor(t, troubledHost(), append([]string{"--data-dir", dir}, tc.args...)...)
			if tc.wantLine == "" {
				if profileLine.MatchString(out) {
					t.Errorf("no profile, yet the report has a profile check:\n%s", out)
				}
				return
			}
			if !strings.Contains(out, tc.wantLine) {
				t.Errorf("missing %q in:\n%s", tc.wantLine, out)
			}
			if tc.wantFix != "" && !strings.Contains(out, tc.wantFix) {
				t.Errorf("the failure does not say how to fix it (%q):\n%s", tc.wantFix, out)
			}
			if tc.wantCode == 1 && code != 1 {
				t.Errorf("exit status %d, want 1", code)
			}
			if tc.wantCode == 0 && strings.Contains(out, "[FAIL] profile") {
				t.Errorf("profile failed:\n%s", out)
			}
		})
	}
}

func TestDoctorSeesKeysInTheKeysFile(t *testing.T) {
	dir := t.TempDir()
	store, err := keys.New(filepath.Join(dir, "keys.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Create(keys.Spec{Name: "first"}); err != nil {
		t.Fatal(err)
	}
	_, out, _ := runDoctor(t, troubledHost(), "--data-dir", dir, "--profile", "production")
	if !strings.Contains(out, "[ OK ] profile        production") {
		t.Errorf("a key in the keys file satisfies the production profile:\n%s", out)
	}
}
