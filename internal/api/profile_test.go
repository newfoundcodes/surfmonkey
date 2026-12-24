package api

import (
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// tryServer builds a server the way newTestServer does, but hands back the
// error of New instead of failing the test.
func tryServer(t *testing.T, mutate func(*config.Config)) (*Server, error) {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	if mutate != nil {
		mutate(cfg)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Config: cfg, Engine: eng, Logger: quiet})
	if err == nil {
		shutDownAtEnd(t, srv)
	}
	return srv, err
}

func production(cfg *config.Config) {
	cfg.Profile = config.ProfileProduction
}

func TestProductionRefusesToStartWithoutAuthentication(t *testing.T) {
	if _, err := tryServer(t, production); err == nil || !strings.Contains(err.Error(), "production profile does not serve anonymous requests") {
		t.Fatalf("want a refusal that names the profile, got %v", err)
	}

	ways := map[string]func(*config.Config){
		"api key": func(c *config.Config) { c.Security.APIKeys = []string{"k"} },
		"tenant": func(c *config.Config) {
			c.Security.Tenants = []config.TenantConfig{{Name: "acme", Keys: []string{"k"}}}
		},
		"named key": func(c *config.Config) {
			c.Security.Keys = []config.KeyConfig{{Name: "ci", Key: "secret-key-value-1234567890"}}
		},
		"client certificates": func(c *config.Config) {
			c.Server.TLS.Enabled = true
			c.Server.TLS.ClientCAs = []string{"ca.pem"}
		},
	}
	for name, way := range ways {
		if _, err := tryServer(t, func(c *config.Config) { production(c); way(c) }); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Optional client certificates authenticate nobody.
	_, err := tryServer(t, func(c *config.Config) {
		production(c)
		c.Server.TLS.Enabled = true
		c.Server.TLS.ClientCAs = []string{"ca.pem"}
		c.Server.TLS.ClientAuth = "optional"
	})
	if err == nil {
		t.Error("optional client certificates must not satisfy the production profile")
	}
}

func TestProductionAcceptsKeysFromTheKeysFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "keys.json")
	store, err := keys.New(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Create(keys.Spec{Name: "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tryServer(t, func(c *config.Config) {
		production(c)
		c.Security.KeysFile = file
	}); err != nil {
		t.Fatalf("a key made with surfmonkey keys create is a key: %v", err)
	}
}

func TestProductionNeverAnswersAnAnonymousRequest(t *testing.T) {
	srv, err := tryServer(t, func(c *config.Config) {
		production(c)
		c.Security.Keys = []config.KeyConfig{{Name: "ci", Key: "secret-key-value-1234567890"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	if rec := do(t, h, "GET", "/api/v1/capabilities", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key: status %d, want 401: %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, "GET", "/api/v1/capabilities", "", map[string]string{"X-API-Key": "secret-key-value-1234567890"}); rec.Code != http.StatusOK {
		t.Fatalf("with the key: status %d: %s", rec.Code, rec.Body.String())
	}

	// Taking every key away does not open the server up.
	if err := srv.keys.Reload(nil); err != nil {
		t.Fatal(err)
	}
	if srv.keys.Count() != 0 {
		t.Fatalf("%d keys left", srv.keys.Count())
	}
	if rec := do(t, h, "GET", "/api/v1/capabilities", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after the keys were removed: status %d, want 401", rec.Code)
	}
	if !srv.authRequired() {
		t.Error("authRequired must stay true under the production profile")
	}
}

func TestOtherProfilesKeepTheirAnonymousAccess(t *testing.T) {
	for _, profile := range []string{"", config.ProfileDevelopment} {
		srv, err := tryServer(t, func(c *config.Config) { c.Profile = profile })
		if err != nil {
			t.Fatalf("%q: %v", profile, err)
		}
		if srv.authRequired() {
			t.Errorf("%q: a server without keys does not require them", profile)
		}
		if rec := do(t, srv.Handler(), "GET", "/api/v1/capabilities", "", nil); rec.Code != http.StatusOK {
			t.Errorf("%q: status %d", profile, rec.Code)
		}
	}
}

func TestCheckProfile(t *testing.T) {
	cfg := config.Default()
	if err := CheckProfile(cfg, nil); err != nil {
		t.Errorf("no profile: %v", err)
	}
	cfg.Profile = config.ProfileDevelopment
	if err := CheckProfile(cfg, nil); err != nil {
		t.Errorf("development: %v", err)
	}
	cfg.Profile = config.ProfileProduction
	if err := CheckProfile(cfg, nil); err == nil {
		t.Error("production without a key must be refused")
	}
	empty, err := keys.New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckProfile(cfg, empty); err == nil {
		t.Error("production with an empty key store must be refused")
	}
	cfg.Security.APIKeys = []string{"k"}
	if err := CheckProfile(cfg, empty); err != nil {
		t.Errorf("production with a key: %v", err)
	}
}
