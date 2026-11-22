package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func TestScanFlag(t *testing.T) {
	cases := []struct {
		args []string
		name string
		want string
	}{
		{[]string{"--profile", "production"}, "profile", "production"},
		{[]string{"-profile", "production"}, "profile", "production"},
		{[]string{"--profile=production"}, "profile", "production"},
		{[]string{"-profile=production"}, "profile", "production"},
		{[]string{"serve", "--logging.level", "debug", "--profile", "development"}, "profile", "development"},
		{[]string{"--profile", "production", "--profile=development"}, "profile", "development"}, // the last one wins, as in the flag package
		{[]string{"--config", "a.yaml", "--config=b.yaml"}, "config", "b.yaml"},
		{[]string{"--profile"}, "profile", ""}, // no value
		{[]string{"--", "--profile", "production"}, "profile", ""},
		{[]string{"--profiles", "x", "--profile-x=y"}, "profile", ""}, // other flags that start the same
		{nil, "profile", ""},
	}
	for _, tc := range cases {
		if got := scanFlag(tc.args, tc.name); got != tc.want {
			t.Errorf("scanFlag(%v, %q) = %q, want %q", tc.args, tc.name, got, tc.want)
		}
	}
}

func TestProfileAfterFlags(t *testing.T) {
	if err := profileAfterFlags("production", "production"); err != nil {
		t.Error(err)
	}
	if err := profileAfterFlags("", ""); err != nil {
		t.Error(err)
	}
	err := profileAfterFlags("", "production")
	if err == nil || !strings.Contains(err.Error(), "--profile=production") {
		t.Errorf("a profile the scan missed is an error that says how to write it, got %v", err)
	}
}

// clearSurfmonkeyEnv removes the SURFMONKEY_* variables of whoever runs the
// tests until the test ends. The dev container sets SURFMONKEY_BROWSER_NO_SANDBOX,
// for one, which changes what the doctor reports and how the configuration reads.
func clearSurfmonkeyEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if key, _, _ := strings.Cut(kv, "="); strings.HasPrefix(key, "SURFMONKEY_") {
			t.Setenv(key, "")
			_ = os.Unsetenv(key)
		}
	}
}

// runConfig runs the binary's run function with the environment of the test
// reduced to what it sets, and returns the exit status, standard output and
// standard error.
func runConfig(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	clearSurfmonkeyEnv(t)
	for k, v := range env {
		t.Setenv(k, v)
	}
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProfileFlagLayersUnderTheFileAndTheFlags(t *testing.T) {
	file := writeConfigFile(t, "logging:\n  level: warn\n")
	cases := []struct {
		name string
		env  map[string]string
		args []string
		want []string
		not  []string
	}{
		{"flag", nil, []string{"config", "show", "--profile", "development"}, []string{"profile: development", "allowLocalhost: true", "level: debug"}, nil},
		{"equals form", nil, []string{"config", "show", "--profile=production"}, []string{"profile: production", "hardened: true", "format: json", "sandboxFallback: false"}, nil},
		{"after the subcommand and other flags", nil, []string{"config", "show", "--logging.level", "error", "--profile", "development"}, []string{"profile: development", "allowLocalhost: true", "level: error"}, nil},
		{"the file beats the profile", nil, []string{"config", "show", "--profile", "development", "--config", file}, []string{"allowLocalhost: true", "\n    level: warn\n"}, []string{"\n    level: debug\n"}},
		{"a flag beats the file and the profile", nil, []string{"config", "show", "--profile", "development", "--config", file, "--logging.level", "error"}, []string{"allowLocalhost: true", "level: error"}, nil},
		{"the environment names it", map[string]string{"SURFMONKEY_PROFILE": "development"}, []string{"config", "show"}, []string{"profile: development", "allowLocalhost: true"}, nil},
		{"the environment beats the file's profile", map[string]string{"SURFMONKEY_PROFILE": "production"}, []string{"config", "show", "--config", writeConfigFile(t, "profile: development\n")}, []string{"profile: production", "hardened: true"}, []string{"allowLocalhost: true"}},
		{"the flag beats the environment", map[string]string{"SURFMONKEY_PROFILE": "production"}, []string{"config", "show", "--profile", "development"}, []string{"profile: development"}, []string{"hardened: true"}},
		{"the file names it", nil, []string{"config", "show", "--config", writeConfigFile(t, "profile: production\nlogging:\n  format: text\n")}, []string{"profile: production", "hardened: true", "format: text"}, []string{"format: json"}},
		{"no profile", nil, []string{"config", "show"}, []string{`profile: ""`, "allowLocalhost: false", "level: info"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runConfig(t, tc.env, tc.args...)
			if code != 0 {
				t.Fatalf("exit %d: %s%s", code, out, errOut)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("the configuration lacks %q:\n%s", w, out)
				}
			}
			for _, w := range tc.not {
				if strings.Contains(out, w) {
					t.Errorf("the configuration has %q but should not:\n%s", w, out)
				}
			}
		})
	}
}

func TestUnknownProfileIsAConfigurationError(t *testing.T) {
	for name, tc := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"flag": {nil, []string{"config", "validate", "--profile", "staging"}},
		"env":  {map[string]string{"SURFMONKEY_PROFILE": "staging"}, []string{"config", "validate"}},
		"file": {nil, []string{"config", "validate", "--config", "FILE"}},
	} {
		if name == "file" {
			tc.args[len(tc.args)-1] = writeConfigFile(t, "profile: staging\n")
		}
		code, _, errOut := runConfig(t, tc.env, tc.args...)
		if code != 2 || !strings.Contains(errOut, `unknown profile "staging"`) || !strings.Contains(errOut, "development, production") {
			t.Errorf("%s: exit %d, stderr %q", name, code, errOut)
		}
	}
}

func TestProfilesAreCheckedBeforeAnyCommandRuns(t *testing.T) {
	// A command that reads the configuration refuses a profile that does not
	// exist before it does anything else.
	code, _, errOut := runConfig(t, nil, "doctor", "--skip-browser", "--profile", "staging")
	if code != 2 || !strings.Contains(errOut, `unknown profile "staging"`) {
		t.Errorf("doctor: exit %d, stderr %q", code, errOut)
	}
}

func TestConfigProfilesCommandPrintsEveryValue(t *testing.T) {
	code, out, errOut := runConfig(t, nil, "config", "profiles")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	flat := strings.Join(strings.Fields(out), " ") // the summaries and notes are wrapped
	for _, p := range config.Profiles() {
		if !strings.Contains(out, p.Name+"\n") || !strings.Contains(flat, p.Summary+".") {
			t.Errorf("profile %s is not described:\n%s", p.Name, out)
		}
		for _, s := range p.Settings {
			if !strings.Contains(out, s.Path) || !strings.Contains(out, s.Why) {
				t.Errorf("%s: the setting %s is not listed with its reason", p.Name, s.Path)
			}
		}
		for _, n := range p.Notes {
			if !strings.Contains(flat, n) {
				t.Errorf("%s: the note %q is missing", p.Name, n)
			}
		}
	}
	if !strings.Contains(out, "--profile NAME") || !strings.Contains(out, "SURFMONKEY_PROFILE=NAME") {
		t.Errorf("the output does not say how to choose a profile:\n%s", out)
	}

	code, one, _ := runConfig(t, nil, "config", "profile", "development")
	if code != 0 || !strings.HasPrefix(one, "development\n") || strings.Contains(one, "production\n") {
		t.Errorf("config profile development: exit %d:\n%s", code, one)
	}

	code, _, errOut = runConfig(t, nil, "config", "profiles", "staging")
	if code != 2 || !strings.Contains(errOut, `unknown profile "staging"`) {
		t.Errorf("unknown profile: exit %d, stderr %q", code, errOut)
	}
	code, _, errOut = runConfig(t, nil, "config", "profiles", "development", "production")
	if code != 2 || !strings.Contains(errOut, "name at most one profile") {
		t.Errorf("two names: exit %d, stderr %q", code, errOut)
	}
}

func TestConfigProfilesJSON(t *testing.T) {
	code, out, _ := runConfig(t, nil, "config", "profiles", "--json")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var got []config.ProfileInfo
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(got) != len(config.Profiles()) || got[0].Name != config.Profiles()[0].Name || len(got[1].Settings) == 0 {
		t.Errorf("unexpected document: %+v", got)
	}
}
