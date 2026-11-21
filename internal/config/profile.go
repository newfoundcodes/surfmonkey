package config

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Profiles are named presets: a few settings that fit a way of running
// Surfmonkey, so the combination is one word instead of a line of
// environment variables. A profile is the lowest layer above the built-in
// defaults: the configuration file, the environment and flags all override
// the values it sets.

const (
	// ProfileDevelopment is for a laptop: pages on localhost can be opened,
	// logs are verbose and no key is needed.
	ProfileDevelopment = "development"
	// ProfileProduction applies the settings of the hardening checklist that
	// do not depend on the site, and does not serve anonymous requests.
	ProfileProduction = "production"
)

// ProfileSetting is one value a profile sets.
type ProfileSetting struct {
	Path  string `json:"path"`  // dotted path as written in the file, such as logging.level
	Value string `json:"value"` // the value as a flag or environment variable takes it
	Why   string `json:"why"`   // what the value is for
}

// ProfileInfo describes a profile.
type ProfileInfo struct {
	Name     string           `json:"name"`
	Summary  string           `json:"summary"`
	Settings []ProfileSetting `json:"settings"`
	// Notes are what the profile changes beyond its settings.
	Notes []string `json:"notes,omitempty"`
}

var profiles = []ProfileInfo{
	{
		Name:    ProfileDevelopment,
		Summary: "Local work: pages on localhost can be opened, logs are verbose and no key is needed",
		Settings: []ProfileSetting{
			{"security.urlPolicy.allowLocalhost", "true", "render the app you are building on localhost"},
			{"logging.level", "debug", "log every step of a request"},
		},
		Notes: []string{
			"No API key is required, and the server keeps listening on the loopback address unless server.host says otherwise, so only this machine can use it.",
		},
	},
	{
		Name:    ProfileProduction,
		Summary: "Shared service: the hardening checklist, structured logs and an audit trail, and no anonymous access",
		Settings: []ProfileSetting{
			{"browser.hardened", "true", "no traffic Chromium starts on its own, no device or advertising APIs in pages"},
			{"browser.sandboxFallback", "false", "refuse to start where the Chromium sandbox cannot run instead of running without it"},
			{"security.disableRawCdp", "true", "no raw DevTools Protocol passthrough (grant it again with security.disableRawCdp: false)"},
			{"security.egress.thirdPartyCredentials", "false", "a page cannot forward the credentials a client attached to a render"},
			{"security.rateLimit.enabled", "true", "limit the request rate of every caller"},
			{"security.rateLimit.perApiKey", "true", "count each API key on its own instead of by client address"},
			{"limits.maxRedirects", "10", "stop redirect loops"},
			{"logging.format", "json", "one JSON object per log line for a log shipper"},
			{"logging.audit.enabled", "true", "record who rendered what and who changed which key"},
		},
		Notes: []string{
			"Needs authentication: the server refuses to start without an API key (security.apiKeys, security.keys, security.tenants or a key made with surfmonkey keys create) or required client certificates (server.tls.clientCAs), and never answers a request that carries no credentials.",
		},
	},
}

// Profiles returns every profile.
func Profiles() []ProfileInfo {
	out := make([]ProfileInfo, len(profiles))
	copy(out, profiles)
	return out
}

// ProfileNames returns the names of the profiles, sorted.
func ProfileNames() []string {
	names := make([]string, 0, len(profiles))
	for _, p := range profiles {
		names = append(names, p.Name)
	}
	sort.Strings(names)
	return names
}

// LookupProfile returns the profile with the given name.
func LookupProfile(name string) (ProfileInfo, bool) {
	for _, p := range profiles {
		if p.Name == name {
			return p, true
		}
	}
	return ProfileInfo{}, false
}

// errUnknownProfile names the profiles that exist.
func errUnknownProfile(name string) error {
	return fmt.Errorf("unknown profile %q (profiles: %s)", name, strings.Join(ProfileNames(), ", "))
}

// ApplyProfile sets the values of a profile on cfg and records its name.
func ApplyProfile(cfg *Config, name string) error {
	p, ok := LookupProfile(name)
	if !ok {
		return errUnknownProfile(name)
	}
	byPath := map[string]Field{}
	for _, f := range Fields(cfg) {
		byPath[f.Path] = f
	}
	for _, s := range p.Settings {
		f, ok := byPath[s.Path]
		if !ok {
			return fmt.Errorf("profile %s sets %s, which is not a setting", name, s.Path)
		}
		if err := setFromString(f.value, s.Value); err != nil {
			return fmt.Errorf("profile %s: %s: %w", name, s.Path, err)
		}
	}
	cfg.Profile = name
	return nil
}

// RequiresClientCertificate reports whether every connection has to present
// a client certificate, which authenticates the caller without an API key.
func (c *Config) RequiresClientCertificate() bool {
	return len(c.Server.TLS.ClientCAs) > 0 && !strings.EqualFold(c.Server.TLS.ClientAuth, "optional")
}

// profileInFile reads the profile a configuration file names. Anything the
// file gets wrong is reported when the file is loaded for real.
func profileInFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var doc struct {
		Profile string `yaml:"profile"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(doc.Profile)
}

// profileInEnv reads the profile the environment names, through the same
// SURFMONKEY_PROFILE and SURFMONKEY_PROFILE_FILE variables as any setting.
func profileInEnv() string {
	var probe Config
	_ = ApplyEnvFunc(&probe, func(key string) (string, bool) {
		if key == EnvPrefix+"_PROFILE" || key == EnvPrefix+"_PROFILE"+FileSuffix {
			return os.LookupEnv(key)
		}
		return "", false
	})
	return strings.TrimSpace(probe.Profile)
}
