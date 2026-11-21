package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolate removes the SURFMONKEY_ variables of the test machine, so a
// variable set outside cannot change a result, and returns a function that
// writes a configuration file.
func isolate(t *testing.T) func(name, content string) string {
	t.Helper()
	for _, kv := range os.Environ() {
		if key, _, _ := strings.Cut(kv, "="); strings.HasPrefix(key, EnvPrefix+"_") {
			t.Setenv(key, "")
			_ = os.Unsetenv(key)
		}
	}
	dir := t.TempDir()
	return func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
}

func TestProfilesAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Profiles() {
		if seen[p.Name] {
			t.Errorf("profile %s is defined twice", p.Name)
		}
		seen[p.Name] = true
		if p.Summary == "" || strings.HasSuffix(p.Summary, ".") {
			t.Errorf("%s: the summary is one phrase without a final period: %q", p.Name, p.Summary)
		}
		if len(p.Settings) == 0 {
			t.Errorf("%s: sets nothing", p.Name)
		}
		defaults := Default()
		paths := map[string]bool{}
		for _, s := range p.Settings {
			if paths[s.Path] {
				t.Errorf("%s: %s is set twice", p.Name, s.Path)
			}
			paths[s.Path] = true
			if s.Why == "" {
				t.Errorf("%s: %s has no reason", p.Name, s.Path)
			}
			var before string
			for _, f := range Fields(defaults) {
				if f.Path == s.Path {
					before = renderValue(f.value)
				}
			}
			if before == s.Value {
				t.Errorf("%s: %s = %s is already the default", p.Name, s.Path, s.Value)
			}
		}
	}
	if !seen[ProfileDevelopment] || !seen[ProfileProduction] {
		t.Errorf("profiles: %v", ProfileNames())
	}
	if got := strings.Join(ProfileNames(), ","); got != "development,production" {
		t.Errorf("ProfileNames = %s", got)
	}
}

func TestApplyProfileSetsTheDeclaredValues(t *testing.T) {
	for _, p := range Profiles() {
		cfg := Default()
		if err := ApplyProfile(cfg, p.Name); err != nil {
			t.Fatalf("%s: %v", p.Name, err)
		}
		if cfg.Profile != p.Name {
			t.Errorf("%s: the profile is recorded as %q", p.Name, cfg.Profile)
		}
		for _, f := range Fields(cfg) {
			for _, s := range p.Settings {
				if f.Path == s.Path {
					if got := renderValue(f.value); got != s.Value {
						t.Errorf("%s: %s is %s, want %s", p.Name, s.Path, got, s.Value)
					}
				}
			}
		}
		if err := cfg.Validate(); err != nil {
			t.Errorf("%s: the configuration it makes does not validate: %v", p.Name, err)
		}
	}
}

func TestApplyProfileOnlyChangesWhatItDeclares(t *testing.T) {
	for _, p := range Profiles() {
		cfg := Default()
		if err := ApplyProfile(cfg, p.Name); err != nil {
			t.Fatal(err)
		}
		declared := map[string]bool{"profile": true}
		for _, s := range p.Settings {
			declared[s.Path] = true
		}
		for _, c := range Diff(Default(), cfg) {
			if !declared[c.Path] {
				t.Errorf("%s: changed %s without declaring it", p.Name, c.Path)
			}
		}
	}
}

func TestApplyProfileRejectsAnUnknownName(t *testing.T) {
	err := ApplyProfile(Default(), "staging")
	if err == nil || !strings.Contains(err.Error(), "development, production") {
		t.Fatalf("want an error naming the profiles, got %v", err)
	}
}

func TestProfileLayersUnderTheFileEnvironmentAndFlags(t *testing.T) {
	write := isolate(t)
	file := write("config.yaml", "logging:\n  level: warn\nserver:\n  port: 8000\n")

	cfg, _, err := LoadWith(file, false, ProfileDevelopment)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Security.URLPolicy.AllowLocalhost {
		t.Error("the profile did not allow localhost")
	}
	if cfg.Logging.Level != "warn" {
		t.Errorf("the file must beat the profile: level %q", cfg.Logging.Level)
	}
	if cfg.Server.Port != 8000 {
		t.Errorf("the file's port: %d", cfg.Server.Port)
	}
	if cfg.Profile != ProfileDevelopment {
		t.Errorf("profile %q", cfg.Profile)
	}

	t.Setenv("SURFMONKEY_LOGGING_LEVEL", "error")
	cfg, _, err = LoadWith(file, false, ProfileDevelopment)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Logging.Level != "error" {
		t.Errorf("the environment must beat the file and the profile: level %q", cfg.Logging.Level)
	}
}

func TestProfileSources(t *testing.T) {
	write := isolate(t)
	inFile := write("production.yaml", "profile: production\n")
	inJSON := write("development.json", `{"profile": "development"}`)

	// The file names the profile.
	cfg, _, err := LoadWith(inFile, false, "")
	if err != nil || cfg.Profile != ProfileProduction || !cfg.Browser.Hardened {
		t.Fatalf("file: profile %q hardened %v err %v", cfg.Profile, cfg.Browser.Hardened, err)
	}
	// A JSON file works the same.
	cfg, _, err = LoadWith(inJSON, false, "")
	if err != nil || cfg.Profile != ProfileDevelopment || !cfg.Security.URLPolicy.AllowLocalhost {
		t.Fatalf("json: profile %q err %v", cfg.Profile, err)
	}

	// The environment beats the file.
	t.Setenv("SURFMONKEY_PROFILE", "development")
	cfg, _, err = LoadWith(inFile, false, "")
	if err != nil || cfg.Profile != ProfileDevelopment || cfg.Browser.Hardened {
		t.Fatalf("env: profile %q hardened %v err %v", cfg.Profile, cfg.Browser.Hardened, err)
	}

	// The flag beats the environment and the file.
	cfg, _, err = LoadWith(inFile, false, ProfileProduction)
	if err != nil || cfg.Profile != ProfileProduction || !cfg.Browser.Hardened || cfg.Security.URLPolicy.AllowLocalhost {
		t.Fatalf("flag: profile %q err %v", cfg.Profile, err)
	}

	// SURFMONKEY_PROFILE_FILE works like the other _FILE variables.
	_ = os.Unsetenv("SURFMONKEY_PROFILE")
	secret := write("profile.txt", "production\n")
	t.Setenv("SURFMONKEY_PROFILE_FILE", secret)
	cfg, _, err = LoadWith("", false, "")
	if err != nil || cfg.Profile != ProfileProduction {
		t.Fatalf("env file: profile %q err %v", cfg.Profile, err)
	}

	// SURFMONKEY_CONFIG names the file.
	_ = os.Unsetenv("SURFMONKEY_PROFILE_FILE")
	t.Setenv("SURFMONKEY_CONFIG", inJSON)
	cfg, path, err := Load("", false)
	if err != nil || path != inJSON || cfg.Profile != ProfileDevelopment {
		t.Fatalf("SURFMONKEY_CONFIG: profile %q path %q err %v", cfg.Profile, path, err)
	}
}

func TestNoProfileIsTheDefaults(t *testing.T) {
	write := isolate(t)
	file := write("config.yaml", "server:\n  port: 8000\n")
	cfg, _, err := LoadWith(file, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != "" {
		t.Errorf("profile %q", cfg.Profile)
	}
	want := Default()
	want.Server.Port = 8000
	if changes := Diff(want, cfg); len(changes) != 0 {
		t.Errorf("a configuration without a profile differs from the defaults and the file: %v", changes)
	}
}

func TestUnknownProfileIsAnError(t *testing.T) {
	write := isolate(t)
	for name, load := range map[string]func() error{
		"flag": func() error { _, _, err := LoadWith("", false, "staging"); return err },
		"env": func() error {
			t.Setenv("SURFMONKEY_PROFILE", "staging")
			defer func() { _ = os.Unsetenv("SURFMONKEY_PROFILE") }()
			_, _, err := LoadWith("", false, "")
			return err
		},
		"file": func() error {
			_, _, err := LoadWith(write("staging.yaml", "profile: staging\n"), false, "")
			return err
		},
	} {
		err := load()
		if err == nil || !strings.Contains(err.Error(), `"staging"`) || !strings.Contains(err.Error(), "development, production") {
			t.Errorf("%s: want an error naming the profile and the choices, got %v", name, err)
		}
	}
}

func TestValidateChecksTheProfile(t *testing.T) {
	cfg := Default()
	cfg.Profile = "staging"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "profile must be one of development, production") {
		t.Errorf("want a profile error, got %v", err)
	}
	cfg.Profile = ProfileProduction
	if err := cfg.Validate(); err != nil {
		t.Errorf("production validates (the server enforces authentication): %v", err)
	}
}

func TestRequiresClientCertificate(t *testing.T) {
	cfg := Default()
	if cfg.RequiresClientCertificate() {
		t.Error("no client authorities, no certificate required")
	}
	cfg.Server.TLS.ClientCAs = []string{"ca.pem"}
	if !cfg.RequiresClientCertificate() {
		t.Error("client authorities require a certificate by default")
	}
	cfg.Server.TLS.ClientAuth = "optional"
	if cfg.RequiresClientCertificate() {
		t.Error("an optional certificate authenticates nobody")
	}
}

func TestProfileIsAnOrdinarySetting(t *testing.T) {
	fields := Fields(Default())
	i := 0
	for i < len(fields) && fields[i].Path != "profile" {
		i++
	}
	if i == len(fields) {
		t.Fatal("profile is not a setting")
	}
	if f := fields[i]; f.Flag != "profile" || f.Env != "SURFMONKEY_PROFILE" || strings.Join(f.Choices, ",") != "development,production" {
		t.Errorf("flag %q env %q choices %v", f.Flag, f.Env, f.Choices)
	}
}
