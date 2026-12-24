package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

const (
	reloadAdminKey = "reload-admin-key-12345"
	reloadCIKey    = "reload-ci-key-1234567890"
)

// reloadFixture is a server whose configuration source can be swapped, the
// way the serve command rebuilds the configuration for a reload.
type reloadFixture struct {
	t      *testing.T
	srv    *Server
	h      http.Handler
	dir    string
	mu     sync.Mutex
	change func(*config.Config)
	err    error
}

// reloadBase is the configuration the fixture starts with and the loader
// returns before any change is applied to it.
func reloadBase(dir string) *config.Config {
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Security.APIKeys = []string{"reload-user-key-12345"}
	cfg.Security.AdminKeys = []string{reloadAdminKey}
	cfg.Security.URLPolicy.BlockPrivateNetworks = false
	cfg.Security.URLPolicy.DeniedHosts = []string{"blocked.example"}
	cfg.Security.Scripts.Dir = filepath.Join(dir, "scripts")
	cfg.Logging.Level = "info"
	// Keep the machine's /dev/shm out of the guard so the tests decide
	// when it trips.
	cfg.Limits.Guards.MinFreeShmBytes = 0
	cfg.Limits.Guards.MinFreeDiskBytes = 1
	return cfg
}

func newReloadFixture(t *testing.T, switchableLevel bool) *reloadFixture {
	t.Helper()
	f := &reloadFixture{t: t, dir: t.TempDir()}
	cfg := reloadBase(f.dir)
	if err := os.MkdirAll(cfg.Security.Scripts.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Security.Scripts.Dir, "a.js"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	policy := urlpolicy.New(cfg.Security.URLPolicy)
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: quiet, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Config: cfg, Engine: eng, Logger: quiet, Policy: policy, ReloadConfig: f.load}
	if switchableLevel {
		opts.LogLevel = new(slog.LevelVar)
		opts.LogLevel.Set(cfg.Logging.SlogLevel())
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	shutDownAtEnd(t, srv)
	f.srv, f.h = srv, srv.Handler()
	return f
}

// load is the ReloadConfig the server calls: a fresh base configuration
// with the pending change applied, or the pending error.
func (f *reloadFixture) load() (*config.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	cfg := reloadBase(f.dir)
	if f.change != nil {
		f.change(cfg)
	}
	return cfg, nil
}

// set replaces what the next reload reads.
func (f *reloadFixture) set(change func(*config.Config), err error) {
	f.mu.Lock()
	f.change, f.err = change, err
	f.mu.Unlock()
}

// reload calls the admin route and decodes the answer.
func (f *reloadFixture) reload(query string, want int) ReloadResponse {
	f.t.Helper()
	rec := do(f.t, f.h, "POST", "/api/v1/admin/reload"+query, "", map[string]string{"X-API-Key": reloadAdminKey})
	if rec.Code != want {
		f.t.Fatalf("reload%s: status %d, want %d: %s", query, rec.Code, want, rec.Body.String())
	}
	var out ReloadResponse
	if want == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			f.t.Fatalf("decode: %v: %s", err, rec.Body.String())
		}
	}
	return out
}

func changed(cs []config.Change) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Path
	}
	slices.Sort(out)
	return out
}

func wantPaths(t *testing.T, what string, got []config.Change, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(changed(got), want) {
		t.Fatalf("%s: got %v, want %v", what, changed(got), want)
	}
}

func (f *reloadFixture) denied(host string) bool {
	return errors.Is(f.srv.policy.Check(context.Background(), "http://"+host+"/"), urlpolicy.ErrDenied)
}

// effective is the effective configuration the admin route shows.
func (f *reloadFixture) effective() map[string]any {
	f.t.Helper()
	rec := do(f.t, f.h, "GET", "/api/v1/admin/config", "", map[string]string{"X-API-Key": reloadAdminKey})
	if rec.Code != http.StatusOK {
		f.t.Fatalf("admin config: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		f.t.Fatal(err)
	}
	return body.Config
}

func nested(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

// TestReloadAppliesLiveSettings changes the URL policy, the limits, the
// guard thresholds, the log level and request sampling on a running server (the render cache has its own test),
// and reports a setting that needs a restart without applying it.
func TestReloadAppliesLiveSettings(t *testing.T) {
	f := newReloadFixture(t, true)
	if !f.denied("blocked.example") || f.denied("other.example") {
		t.Fatal("baseline URL policy")
	}
	if got := f.srv.limits().MaxBatchSize; got != config.Default().Limits.MaxBatchSize {
		t.Fatalf("baseline max batch size %d", got)
	}
	if f.srv.logLevel.Level() != slog.LevelInfo || f.srv.sampling.Load().Enabled {
		t.Fatal("baseline log level or sampling")
	}
	if !f.srv.guard.Sample().OK {
		t.Fatalf("baseline guard: %v", f.srv.guard.Status().Reasons)
	}
	shutdown := nested(f.effective(), "server", "shutdownTimeout")

	f.set(func(c *config.Config) {
		c.Security.URLPolicy.DeniedHosts = []string{"other.example"}
		c.Limits.MaxBatchSize = 3
		c.Limits.MaxHTMLLength = 123
		c.Logging.Level = "debug"
		c.Logging.Sampling = config.SamplingConfig{Enabled: true, SlowThreshold: config.Duration(2 * time.Second), SlowRate: 0.5, FailureRate: 0.25, MaxBodyBytes: 512}
		c.Limits.Guards.MinFreeDiskBytes = 1 << 62
		// These need a restart.
		c.Server.ShutdownTimeout = config.Duration(77 * time.Second)
		c.Limits.Breaker.MinRequests = 99
		c.Limits.Guards.Interval = config.Duration(time.Hour)
	}, nil)
	resp := f.reload("", 200)
	wantPaths(t, "applied", resp.Applied,
		"security.urlPolicy.deniedHosts", "limits.maxBatchSize", "limits.maxHtmlLength", "logging.level",
		"logging.sampling.enabled", "logging.sampling.slowThreshold", "logging.sampling.slowRate",
		"logging.sampling.failureRate", "logging.sampling.maxBodyBytes", "limits.guards.minFreeDiskBytes")
	wantPaths(t, "restartRequired", resp.RestartRequired, "server.shutdownTimeout", "limits.breaker.minRequests", "limits.guards.interval")
	if len(resp.Warnings) != 3 || !strings.Contains(strings.Join(resp.Warnings, "\n"), "server.shutdownTimeout changed in the configuration and needs a restart") {
		t.Fatalf("warnings: %v", resp.Warnings)
	}
	for _, c := range resp.Applied {
		if c.Path == "logging.level" && (c.Old != "info" || c.New != "debug") {
			t.Fatalf("level change: %+v", c)
		}
		if c.Path == "limits.maxBatchSize" && (c.Old != float64(config.Default().Limits.MaxBatchSize) || c.New != float64(3)) {
			t.Fatalf("batch size change: %+v", c)
		}
	}

	// The running server uses the new values.
	if f.denied("blocked.example") || !f.denied("other.example") {
		t.Fatal("URL policy not applied")
	}
	if got := f.srv.limits(); got.MaxBatchSize != 3 || got.MaxHTMLLength != 123 || got.Breaker.MinRequests == 99 {
		t.Fatalf("limits: %+v", got)
	}
	if f.srv.logLevel.Level() != slog.LevelDebug {
		t.Fatalf("log level %v", f.srv.logLevel.Level())
	}
	if s := f.srv.sampling.Load(); !s.Enabled || s.MaxBodyBytes != 512 || s.SlowThreshold.Std() != 2*time.Second {
		t.Fatalf("sampling: %+v", s)
	}
	if f.srv.guard.OK() || len(f.srv.guard.Reasons()) == 0 {
		t.Fatal("guard thresholds not applied: the guard should be tripped by the new minimum")
	}
	// The effective configuration shows the live values, and the running
	// values of what needs a restart.
	eff := f.effective()
	if nested(eff, "logging", "level") != "debug" || nested(eff, "limits", "maxBatchSize") != float64(3) {
		t.Fatalf("effective config: %v", nested(eff, "logging"))
	}
	if nested(eff, "server", "shutdownTimeout") != shutdown {
		t.Fatalf("a setting that needs a restart changed in the effective configuration: %v", nested(eff, "server", "shutdownTimeout"))
	}

	// A second reload of the same file has nothing new to apply; what needs
	// a restart is still reported until the process restarts.
	resp = f.reload("", 200)
	if len(resp.Applied) != 0 {
		t.Fatalf("second reload applied %v", changed(resp.Applied))
	}
	wantPaths(t, "restartRequired", resp.RestartRequired, "server.shutdownTimeout", "limits.breaker.minRequests", "limits.guards.interval")

	// Relaxing the thresholds lifts the guard on the spot, not at the next
	// sampling interval.
	f.set(func(c *config.Config) { c.Limits.Guards.MinFreeDiskBytes = 1 }, nil)
	f.reload("", 200)
	if !f.srv.guard.OK() {
		t.Fatalf("guard still tripped: %v", f.srv.guard.Reasons())
	}
	if f.srv.logLevel.Level() != slog.LevelInfo || f.srv.sampling.Load().Enabled || f.denied("other.example") || !f.denied("blocked.example") {
		t.Fatal("reverting the configuration did not revert the live settings")
	}
}

// TestReloadDryRun validates and reports without applying anything.
func TestReloadDryRun(t *testing.T) {
	f := newReloadFixture(t, true)
	f.set(func(c *config.Config) {
		c.Security.URLPolicy.DeniedHosts = nil
		c.Limits.MaxBatchSize = 3
		c.Logging.Level = "error"
		c.Server.ShutdownTimeout = config.Duration(77 * time.Second)
	}, nil)
	resp := f.reload("?dryRun=true", 200)
	if !resp.DryRun {
		t.Fatalf("dryRun not echoed: %+v", resp)
	}
	wantPaths(t, "applied", resp.Applied, "security.urlPolicy.deniedHosts", "limits.maxBatchSize", "logging.level")
	wantPaths(t, "restartRequired", resp.RestartRequired, "server.shutdownTimeout")
	if !f.denied("blocked.example") || f.srv.limits().MaxBatchSize == 3 || f.srv.logLevel.Level() != slog.LevelInfo {
		t.Fatal("a dry run changed the running server")
	}
	if nested(f.effective(), "logging", "level") != "info" {
		t.Fatal("a dry run changed the effective configuration")
	}
	// The real thing then applies exactly what the preview showed.
	real := f.reload("", 200)
	if !slices.Equal(changed(real.Applied), changed(resp.Applied)) || f.denied("blocked.example") || f.srv.limits().MaxBatchSize != 3 {
		t.Fatalf("reload after the preview: %+v", real)
	}
	if rec := do(t, f.h, "POST", "/api/v1/admin/reload?dryRun=maybe", "", map[string]string{"X-API-Key": reloadAdminKey}); rec.Code != 400 {
		t.Fatalf("bad dryRun: %d", rec.Code)
	}
}

// TestReloadInvalidConfigurationChangesNothing keeps the running values when
// the new configuration cannot be loaded or does not validate, even though
// it also carries settings that would have applied.
func TestReloadInvalidConfigurationChangesNothing(t *testing.T) {
	f := newReloadFixture(t, true)
	check := func(what string) {
		t.Helper()
		if !f.denied("blocked.example") || f.denied("other.example") || f.srv.limits().MaxBatchSize == 3 || f.srv.logLevel.Level() != slog.LevelInfo {
			t.Fatalf("%s: the running server changed", what)
		}
	}
	// A configuration that does not load.
	f.set(nil, errors.New("config.yaml: line 3: mapping values are not allowed here"))
	rec := do(t, f.h, "POST", "/api/v1/admin/reload", "", map[string]string{"X-API-Key": reloadAdminKey})
	if p := decodeProblem(t, rec); p.Status != 400 || !strings.Contains(p.Detail, "nothing was changed") || !strings.Contains(p.Detail, "line 3") {
		t.Fatalf("unloadable configuration: %d %+v", rec.Code, p)
	}
	check("unloadable")
	// A configuration that loads but does not validate.
	f.set(func(c *config.Config) {
		c.Security.URLPolicy.DeniedHosts = []string{"other.example"}
		c.Limits.MaxBatchSize = 3
		c.Logging.Level = "loud"
	}, nil)
	rec = do(t, f.h, "POST", "/api/v1/admin/reload", "", map[string]string{"X-API-Key": reloadAdminKey})
	if p := decodeProblem(t, rec); p.Status != 400 || !strings.Contains(p.Detail, "logging.level") {
		t.Fatalf("invalid configuration: %d %+v", rec.Code, p)
	}
	check("invalid")
	// A preview of an invalid configuration says so too.
	if rec := do(t, f.h, "POST", "/api/v1/admin/reload?dryRun=true", "", map[string]string{"X-API-Key": reloadAdminKey}); rec.Code != 400 {
		t.Fatalf("dry run of an invalid configuration: %d", rec.Code)
	}
	// The server recovers with the next good configuration.
	f.set(func(c *config.Config) { c.Limits.MaxBatchSize = 3 }, nil)
	f.reload("", 200)
	if f.srv.limits().MaxBatchSize != 3 {
		t.Fatal("a good reload after a bad one did not apply")
	}
}

// TestReloadWithoutSwitchableLogLevel reports logging.level as needing a
// restart when the server has no level variable to switch.
func TestReloadWithoutSwitchableLogLevel(t *testing.T) {
	f := newReloadFixture(t, false)
	f.set(func(c *config.Config) {
		c.Logging.Level = "debug"
		c.Limits.MaxBatchSize = 3
	}, nil)
	resp := f.reload("", 200)
	wantPaths(t, "applied", resp.Applied, "limits.maxBatchSize")
	wantPaths(t, "restartRequired", resp.RestartRequired, "logging.level")
	if nested(f.effective(), "logging", "level") != "info" {
		t.Fatal("the effective configuration claims a log level the server does not use")
	}
}

// TestReloadNamedKeys adds and removes a key in the configuration without a
// restart.
func TestReloadNamedKeys(t *testing.T) {
	f := newReloadFixture(t, true)
	ping := func() int {
		return do(t, f.h, "GET", "/api/v1/ping", "", map[string]string{"X-API-Key": reloadCIKey}).Code
	}
	if ping() != 401 {
		t.Fatal("unknown key accepted")
	}
	f.set(func(c *config.Config) {
		c.Security.Keys = []config.KeyConfig{{Name: "ci", Key: reloadCIKey, Scopes: []string{"capture"}}}
	}, nil)
	resp := f.reload("", 200)
	wantPaths(t, "applied", resp.Applied, "security.keys")
	if resp.Applied[0].Old != nil || resp.Applied[0].New != nil {
		t.Fatalf("a list of keys is shown without values: %+v", resp.Applied[0])
	}
	if resp.Keys != 1 || ping() != 200 {
		t.Fatalf("added key: keys %d, ping %d", resp.Keys, ping())
	}
	f.set(nil, nil)
	if resp = f.reload("", 200); resp.Keys != 0 || ping() != 401 {
		t.Fatalf("removed key: keys %d, ping %d", resp.Keys, ping())
	}
	if js := mustJSONString(resp); strings.Contains(js, reloadCIKey) {
		t.Fatalf("the reload response leaks a key: %s", js)
	}
}

// TestReloadWhileServing swaps the live settings while requests read them;
// run with -race.
func TestReloadWhileServing(t *testing.T) {
	f := newReloadFixture(t, true)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	reader := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					fn()
				}
			}
		}()
	}
	reader(func() { _ = f.srv.policy.Check(context.Background(), "http://blocked.example/") })
	reader(func() { _ = f.srv.limits().MaxBatchSize + f.srv.limits().MaxHTMLLength })
	reader(func() { _ = f.srv.sampling.Load().SlowRate })
	reader(func() { _ = f.srv.logLevel.Level() })
	reader(func() { _ = f.srv.guard.Status() })
	reader(func() { _ = f.srv.effectiveConfig().Redacted() })
	for i := 0; i < 60; i++ {
		n := i
		f.set(func(c *config.Config) {
			c.Limits.MaxBatchSize = 2 + n%2
			c.Limits.Guards.MinFreeDiskBytes = int64(1 + n%2)
			c.Logging.Sampling.SlowRate = float64(n%2) / 2
			c.Security.URLPolicy.DeniedHosts = []string{"h" + string(rune('a'+n%2)) + ".example"}
		}, nil)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/v1/admin/reload", nil)
		req.Header.Set("X-API-Key", reloadAdminKey)
		f.h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("reload %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	close(stop)
	wg.Wait()
}

// TestReloadChecksEverythingBeforeApplying fails a reload on a broken
// scripts directory or a clashing key before any setting changes, in a dry
// run as well as for real.
func TestReloadChecksEverythingBeforeApplying(t *testing.T) {
	f := newReloadFixture(t, true)
	scripts := f.srv.scripts.Dir()
	admin := map[string]string{"X-API-Key": reloadAdminKey}
	change := func(c *config.Config) {
		c.Limits.MaxBatchSize = 3
		c.Logging.Level = "debug"
		c.Security.URLPolicy.DeniedHosts = nil
	}
	f.set(change, nil)
	unchanged := func(what string) {
		t.Helper()
		if f.srv.limits().MaxBatchSize == 3 || f.srv.logLevel.Level() != slog.LevelInfo || !f.denied("blocked.example") || f.srv.scripts.Count() != 1 {
			t.Fatalf("%s: a reload that failed changed something", what)
		}
	}
	refused := func(what, reason string) {
		t.Helper()
		for _, q := range []string{"", "?dryRun=true"} {
			rec := do(t, f.h, "POST", "/api/v1/admin/reload"+q, "", admin)
			if p := decodeProblem(t, rec); p.Status != 400 || !strings.Contains(p.Detail, reason) || !strings.Contains(p.Detail, "nothing was changed") {
				t.Fatalf("%s%s: %d %+v", what, q, rec.Code, p)
			}
			unchanged(what + q)
		}
	}

	// A file in the scripts directory that is not a valid script id.
	bad := filepath.Join(scripts, "bad name.js")
	if err := os.WriteFile(bad, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("broken script", "not a valid script id")
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}

	// A script the new limits.maxScriptLength would refuse.
	if err := os.WriteFile(filepath.Join(scripts, "long.js"), []byte("'0123456789'"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.set(func(c *config.Config) { change(c); c.Limits.MaxScriptLength = 4 }, nil)
	refused("script over the new limit", "maxScriptLength")
	f.set(change, nil)
	if resp := f.reload("?dryRun=true", 200); resp.Scripts != 2 || f.srv.scripts.Count() != 1 {
		t.Fatalf("a dry run reports the scripts a reload would register: %+v, now %d", resp, f.srv.scripts.Count())
	}
	if err := os.Remove(filepath.Join(scripts, "long.js")); err != nil {
		t.Fatal(err)
	}

	// A key in the configuration with the name of a key made through the API.
	if rec := do(t, f.h, "POST", "/api/v1/admin/keys", `{"name":"made"}`, admin); rec.Code != 201 {
		t.Fatalf("create key: %d %s", rec.Code, rec.Body.String())
	}
	f.set(func(c *config.Config) {
		change(c)
		c.Security.Keys = []config.KeyConfig{{Name: "made", Key: reloadCIKey}}
	}, nil)
	refused("key clash", "defined both")

	// Without the clash the same change applies.
	f.set(change, nil)
	resp := f.reload("", 200)
	if f.srv.limits().MaxBatchSize != 3 || f.denied("blocked.example") || resp.Keys != 1 {
		t.Fatalf("reload after the failures: %+v", resp)
	}
}
