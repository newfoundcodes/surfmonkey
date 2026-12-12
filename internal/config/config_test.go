package config

import (
	"encoding/json"
	"flag"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestDefaultIsValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}
}

func TestDefaultAddr(t *testing.T) {
	if got := Default().Server.Addr(); got != "127.0.0.1:9876" {
		t.Fatalf("unexpected default addr %q", got)
	}
}

// A page that calls the API (the playground of the documentation, an app) sends
// the headers the API documents and reads the ones it documents in reply.
func TestCORSDefaultsServeBrowserClients(t *testing.T) {
	cors := Default().Server.CORS
	has := func(list []string, name string) bool {
		for _, v := range list {
			if strings.EqualFold(v, name) {
				return true
			}
		}
		return false
	}
	for _, name := range []string{"Authorization", "Content-Type", "X-API-Key", "Idempotency-Key"} {
		if !has(cors.AllowedHeaders, name) {
			t.Errorf("request header %s is not allowed by default: %v", name, cors.AllowedHeaders)
		}
	}
	for _, name := range []string{"X-Request-ID", "Retry-After", "Location", "Content-Disposition", "Idempotency-Key", "Idempotency-Replayed", "Surfmonkey-Cache", "Age"} {
		if !has(cors.ExposedHeaders, name) {
			t.Errorf("response header %s is not exposed by default: %v", name, cors.ExposedHeaders)
		}
	}
}

func TestDurationText(t *testing.T) {
	cases := map[string]time.Duration{
		"30s":  30 * time.Second,
		"1m":   time.Minute,
		"1500": 1500 * time.Millisecond,
		"":     0,
	}
	for in, want := range cases {
		var d Duration
		if err := d.UnmarshalText([]byte(in)); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if d.Std() != want {
			t.Fatalf("%q: got %v want %v", in, d.Std(), want)
		}
	}
	var d Duration
	if err := d.UnmarshalText([]byte("-5s")); err == nil {
		t.Fatal("negative duration must fail")
	}
	if err := d.UnmarshalText([]byte("abc")); err == nil {
		t.Fatal("garbage duration must fail")
	}
}

func TestDurationJSON(t *testing.T) {
	var d Duration
	if err := d.UnmarshalJSON([]byte(`"2m"`)); err != nil || d.Std() != 2*time.Minute {
		t.Fatalf("string json: %v %v", err, d)
	}
	if err := d.UnmarshalJSON([]byte(`250`)); err != nil || d.Std() != 250*time.Millisecond {
		t.Fatalf("number json: %v %v", err, d)
	}
	b, err := d.MarshalJSON()
	if err != nil || string(b) != `"250ms"` {
		t.Fatalf("marshal: %s %v", b, err)
	}
}

func TestUnmarshalYAML(t *testing.T) {
	cfg := Default()
	doc := `
server:
  host: 0.0.0.0
  port: 8080
  requestTimeout: 90s
security:
  apiKeys: [supersecretkey]
  urlPolicy:
    allowLocalhost: true
`
	if err := Unmarshal(cfg, []byte(doc), ".yaml"); err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Host != "0.0.0.0" || cfg.Server.Port != 8080 {
		t.Fatalf("server not merged: %+v", cfg.Server)
	}
	if cfg.Server.RequestTimeout.Std() != 90*time.Second {
		t.Fatalf("duration not parsed: %v", cfg.Server.RequestTimeout)
	}
	if !cfg.Security.URLPolicy.AllowLocalhost || !cfg.Security.URLPolicy.BlockPrivateNetworks {
		t.Fatalf("nested merge broken: %+v", cfg.Security.URLPolicy)
	}
	if !cfg.AuthRequired() {
		t.Fatal("api keys should require auth")
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestUnmarshalUnknownFieldFails(t *testing.T) {
	cfg := Default()
	if err := Unmarshal(cfg, []byte("server:\n  bogus: 1\n"), ".yml"); err == nil {
		t.Fatal("unknown field must be rejected")
	}
	if err := Unmarshal(cfg, []byte(`{"server":{"bogus":1}}`), ".json"); err == nil {
		t.Fatal("unknown json field must be rejected")
	}
}

func TestUnmarshalJSON(t *testing.T) {
	cfg := Default()
	if err := Unmarshal(cfg, []byte(`{"server":{"port":1234,"readTimeout":"5s"},"browser":{"args":["--lang=de"]}}`), ".json"); err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 1234 || cfg.Server.ReadTimeout.Std() != 5*time.Second || len(cfg.Browser.Args) != 1 {
		t.Fatalf("json merge failed: %+v", cfg.Server)
	}
}

func TestApplyEnv(t *testing.T) {
	cfg := Default()
	env := map[string]string{
		"SURFMONKEY_SERVER_PORT":                             "7000",
		"SURFMONKEY_SERVER_HOST":                             "0.0.0.0",
		"SURFMONKEY_BROWSER_HEADLESS":                        "false",
		"SURFMONKEY_SECURITY_API_KEYS":                       "key-number-one, key-number-two",
		"SURFMONKEY_SESSIONS_DEFAULT_TTL":                    "15m",
		"SURFMONKEY_BROWSER_DEFAULT_VIEWPORT_WIDTH":          "1920",
		"SURFMONKEY_SECURITY_URL_POLICY_ALLOW_LOCALHOST":     "true",
		"SURFMONKEY_SECURITY_RATE_LIMIT_REQUESTS_PER_SECOND": "2.5",
	}
	if err := ApplyEnvFunc(cfg, func(k string) (string, bool) { v, ok := env[k]; return v, ok }); err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 7000 || cfg.Server.Host != "0.0.0.0" {
		t.Fatalf("server env not applied: %+v", cfg.Server)
	}
	if cfg.Browser.Headless {
		t.Fatal("headless should be false")
	}
	if len(cfg.Security.APIKeys) != 2 || cfg.Security.APIKeys[1] != "key-number-two" {
		t.Fatalf("list env not applied: %v", cfg.Security.APIKeys)
	}
	if cfg.Sessions.DefaultTTL.Std() != 15*time.Minute {
		t.Fatalf("duration env not applied: %v", cfg.Sessions.DefaultTTL)
	}
	if cfg.Browser.DefaultViewport.Width != 1920 {
		t.Fatalf("nested env not applied: %+v", cfg.Browser.DefaultViewport)
	}
	if !cfg.Security.URLPolicy.AllowLocalhost {
		t.Fatal("nested bool env not applied")
	}
	if cfg.Security.RateLimit.RequestsPerSecond != 2.5 {
		t.Fatal("float env not applied")
	}
}

func TestApplyEnvInvalid(t *testing.T) {
	cfg := Default()
	err := ApplyEnvFunc(cfg, func(k string) (string, bool) {
		if k == "SURFMONKEY_SERVER_PORT" {
			return "notaport", true
		}
		return "", false
	})
	if err == nil || !strings.Contains(err.Error(), "SURFMONKEY_SERVER_PORT") {
		t.Fatalf("expected port error, got %v", err)
	}
}

func TestFlags(t *testing.T) {
	cfg := Default()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	RegisterFlags(cfg, fs)
	if err := fs.Parse([]string{"--server.port=5555", "--browser.no-sandbox=true", "--security.api-keys=abcdefghij", "--limits.max-batch-size", "3"}); err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 5555 || !cfg.Browser.NoSandbox || cfg.Limits.MaxBatchSize != 3 {
		t.Fatalf("flags not applied: %+v", cfg.Server)
	}
	if len(cfg.Security.APIKeys) != 1 {
		t.Fatalf("flag list not applied: %v", cfg.Security.APIKeys)
	}
}

func TestFieldsHaveDocsAndUniqueNames(t *testing.T) {
	seenEnv := map[string]bool{}
	seenFlag := map[string]bool{}
	for _, f := range Fields(Default()) {
		if f.Doc == "" {
			t.Errorf("field %s has no doc tag", f.Path)
		}
		if seenEnv[f.Env] {
			t.Errorf("duplicate env %s", f.Env)
		}
		if seenFlag[f.Flag] {
			t.Errorf("duplicate flag %s", f.Flag)
		}
		seenEnv[f.Env] = true
		seenFlag[f.Flag] = true
		if !strings.HasPrefix(f.Env, EnvPrefix+"_") {
			t.Errorf("env %s lacks prefix", f.Env)
		}
	}
}

func TestValidateCatchesErrors(t *testing.T) {
	cfg := Default()
	cfg.Server.Port = 70000
	cfg.Browser.PoolSize = 0
	cfg.Logging.Level = "loud"
	cfg.Security.APIKeys = []string{"short"}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation errors")
	}
	for _, want := range []string{"server.port", "browser.poolSize", "logging.level", "API keys"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestRedacted(t *testing.T) {
	cfg := Default()
	cfg.Security.APIKeys = []string{"abcdefghijkl"}
	cfg.Browser.Proxy = "http://user:pass@proxy:3128"
	r := cfg.Redacted()
	if r.Security.APIKeys[0] == cfg.Security.APIKeys[0] || !strings.Contains(r.Security.APIKeys[0], "*") {
		t.Fatalf("api key not redacted: %v", r.Security.APIKeys)
	}
	if strings.Contains(r.Browser.Proxy, "pass") {
		t.Fatalf("proxy password leaked: %s", r.Browser.Proxy)
	}
	if cfg.Security.APIKeys[0] != "abcdefghijkl" {
		t.Fatal("redaction mutated the original")
	}
}

func TestMarshalYAMLDocument(t *testing.T) {
	out, err := Default().MarshalYAMLDocument()
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"server:", "port: 9876", "# TCP port to listen on.", "browser:", "headless: true"} {
		if !strings.Contains(s, want) {
			t.Errorf("yaml document missing %q", want)
		}
	}
	// Round trip.
	cfg := Default()
	if err := Unmarshal(cfg, out, ".yaml"); err != nil {
		t.Fatalf("round trip: %v", err)
	}
}

func TestToSnake(t *testing.T) {
	cases := map[string]string{
		"DefaultTTL":   "Default_TTL",
		"MaxBodyBytes": "Max_Body_Bytes",
		"APIKeys":      "API_Keys",
		"DisableGPU":   "Disable_GPU",
		"MaxPDFPages":  "Max_PDF_Pages",
		"URLPolicy":    "URL_Policy",
		"Port":         "Port",
	}
	for in, want := range cases {
		if got := toSnake(in); got != want {
			t.Errorf("toSnake(%q) = %q want %q", in, got, want)
		}
	}
}

// TestFieldCompletionMetadata checks what shell completion reads from the
// struct tags: the accepted values of enumerated settings and which settings
// name a file or a directory.
func TestFieldCompletionMetadata(t *testing.T) {
	byFlag := map[string]Field{}
	for _, f := range Fields(Default()) {
		byFlag[f.Flag] = f
	}
	for flag, want := range map[string][]string{
		"logging.level":          {"debug", "info", "warn", "error"},
		"browser.source":         {"auto", "bundled", "system"},
		"server.tls.min-version": {"1.2", "1.3"},
	} {
		got := byFlag[flag].Choices
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s choices = %v, want %v", flag, got, want)
		}
	}
	for flag, want := range map[string]string{
		"browser.bundle-dir":   "dir",
		"browser.path":         "file",
		"server.tls.cert-file": "file",
		"limits.guards.paths":  "dir",
		"data-dir":             "dir",
		"server.port":          "",
		"metrics.path":         "", // a URL path, not a file
		"server.affinity.path": "", // a cookie path
	} {
		f, ok := byFlag[flag]
		if !ok {
			t.Errorf("no setting with flag %s", flag)
			continue
		}
		if f.FSPath != want {
			t.Errorf("%s fspath = %q, want %q", flag, f.FSPath, want)
		}
	}
	// The completion metadata never reaches the reference catalogue.
	data, err := json.Marshal(byFlag["logging.level"])
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"choices", "Choices", "fsPath", "FSPath"} {
		if _, leaked := keys[k]; leaked {
			t.Errorf("%s leaked into the JSON form of a field: %s", k, data)
		}
	}
}

// The cache is off until it is asked for, keeps a bounded amount of memory and only offers the operations that
// read a page.
func TestCacheDefaults(t *testing.T) {
	c := Default().Cache
	if c.Enabled {
		t.Fatal("the cache must be off by default: it hands out answers that are as old as they are")
	}
	if c.TTL.Std() != 5*time.Minute || c.MaxEntries != 1000 || c.MaxBytes != 128<<20 || c.MaxEntryBytes != 8<<20 {
		t.Errorf("unexpected defaults: %+v", c)
	}
	if strings.Join(c.Operations, ",") != strings.Join(CacheableOperations, ",") {
		t.Errorf("the default operations are %v, want every cacheable one", c.Operations)
	}
	c.Operations[0] = "changed"
	if CacheableOperations[0] == "changed" || Default().Cache.Operations[0] == "changed" {
		t.Error("the default list shares memory with the list of cacheable operations")
	}
}

func TestCacheValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"ttl", func(c *Config) { c.Cache.TTL = 0 }, "cache.ttl"},
		{"entries", func(c *Config) { c.Cache.MaxEntries = 0 }, "cache.maxEntries"},
		{"bytes", func(c *Config) { c.Cache.MaxBytes = 0 }, "cache.maxBytes"},
		{"entry bytes", func(c *Config) { c.Cache.MaxEntryBytes = -1 }, "cache.maxEntryBytes"},
		{"unknown operation", func(c *Config) { c.Cache.Operations = []string{"screenshot", "evaluate"} }, `"evaluate" is not an operation that can be cached`},
		{"a session operation", func(c *Config) { c.Cache.Operations = []string{"sessions/x/screenshot"} }, `"sessions/x/screenshot" is not an operation`},
		{"nothing to keep", func(c *Config) { c.Cache.Enabled = true; c.Cache.Operations = nil }, "nothing would be kept"},
	} {
		cfg := Default()
		tc.mutate(cfg)
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want an error naming %q", tc.name, err, tc.want)
		}
	}
	// An empty list is fine while the cache is off, and a short list while it is on.
	cfg := Default()
	cfg.Cache.Operations = nil
	if err := cfg.Validate(); err != nil {
		t.Errorf("an empty list with the cache off: %v", err)
	}
	cfg.Cache.Enabled, cfg.Cache.Operations = true, []string{"pdf", "screenshot"}
	if err := cfg.Validate(); err != nil {
		t.Errorf("a short list: %v", err)
	}
}

// The list the schema offers is the list the server accepts.
func TestCacheOperationsTagMatchesTheList(t *testing.T) {
	f, ok := reflect.TypeOf(CacheConfig{}).FieldByName("Operations")
	if !ok {
		t.Fatal("no Operations field")
	}
	if got := f.Tag.Get("itemEnum"); got != strings.Join(CacheableOperations, ",") {
		t.Errorf("itemEnum is %q, the list is %q", got, strings.Join(CacheableOperations, ","))
	}
	if !sort.StringsAreSorted(CacheableOperations) {
		t.Errorf("keep the list sorted: %v", CacheableOperations)
	}
}

func TestCacheFromTheEnvironment(t *testing.T) {
	cfg := Default()
	env := map[string]string{
		"SURFMONKEY_CACHE_ENABLED":    "true",
		"SURFMONKEY_CACHE_TTL":        "90s",
		"SURFMONKEY_CACHE_OPERATIONS": "screenshot, pdf",
		"SURFMONKEY_CACHE_MAX_BYTES":  "1048576",
	}
	if err := ApplyEnvFunc(cfg, func(k string) (string, bool) { v, ok := env[k]; return v, ok }); err != nil {
		t.Fatal(err)
	}
	if !cfg.Cache.Enabled || cfg.Cache.TTL.Std() != 90*time.Second || cfg.Cache.MaxBytes != 1<<20 || strings.Join(cfg.Cache.Operations, ",") != "screenshot,pdf" {
		t.Fatalf("not applied: %+v", cfg.Cache)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
