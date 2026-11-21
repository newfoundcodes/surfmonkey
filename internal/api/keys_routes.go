package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// configuredKeys converts security.keys into store entries.
func configuredKeys(cfg *config.Config) []keys.Config {
	out := make([]keys.Config, 0, len(cfg.Security.Keys))
	for _, k := range cfg.Security.Keys {
		out = append(out, keys.Config{Spec: keys.Spec{Name: k.Name, Scopes: k.Scopes, ExpiresAt: k.ExpiresAt, AllowedHosts: k.AllowedHosts, Tenant: k.Tenant, Disabled: k.Disabled, Metadata: k.Metadata}, Key: k.Key, Hash: k.Hash})
	}
	return out
}

// KeyListResponse lists keys.
type KeyListResponse struct {
	Keys  []keys.Info `json:"keys" doc:"Every named key, configuration and file, without secrets."`
	Count int         `json:"count"`
	File  string      `json:"file,omitempty" doc:"Where keys created through this API are stored."`
}

// KeyCreateRequest creates a key.
type KeyCreateRequest struct {
	Name         string            `json:"name" doc:"Unique name (letters, digits, dot, dash, underscore, @)." example:"ci-renderer"`
	Scopes       []string          `json:"scopes,omitempty" doc:"capture, sessions, cdp, admin; default capture and sessions." example:"[\"capture\"]"`
	ExpiresIn    string            `json:"expiresIn,omitempty" doc:"Lifetime as a Go duration (720h = 30 days); alternative to expiresAt." example:"720h"`
	ExpiresAt    *time.Time        `json:"expiresAt,omitempty" doc:"Absolute expiry (RFC 3339)."`
	AllowedHosts []string          `json:"allowedHosts,omitempty" doc:"Host globs this key may navigate to."`
	Tenant       string            `json:"tenant,omitempty" doc:"Tenant the key belongs to (must exist in security.tenants)."`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// KeyCreatedResponse returns the secret, once.
type KeyCreatedResponse struct {
	Key    keys.Info `json:"key"`
	Secret string    `json:"secret" doc:"The API key. It is shown once; only its hash is stored."`
}

// KeyUpdateRequest changes a key created through the API.
type KeyUpdateRequest struct {
	Scopes       *[]string          `json:"scopes,omitempty"`
	ExpiresAt    *time.Time         `json:"expiresAt,omitempty" doc:"New expiry."`
	ClearExpiry  bool               `json:"clearExpiry,omitempty" doc:"Remove the expiry."`
	AllowedHosts *[]string          `json:"allowedHosts,omitempty"`
	Disabled     *bool              `json:"disabled,omitempty" doc:"Refuse the key without deleting it (and re-enable it)."`
	Metadata     *map[string]string `json:"metadata,omitempty"`
}

// KeyRotateRequest rotates a key.
type KeyRotateRequest struct {
	Grace string `json:"grace,omitempty" doc:"How long the old secret stays valid, as a Go duration (default security.keyRotationGrace; 0 revokes it at once)." example:"30m"`
}

// ReloadResponse reports a reload.
type ReloadResponse struct {
	Keys     int      `json:"keys" doc:"Named keys after the reload."`
	Scripts  int      `json:"scripts" doc:"Registered scripts after the reload."`
	Config   string   `json:"config,omitempty" doc:"Configuration file re-read."`
	Warnings []string `json:"warnings,omitempty"`
}

func keyError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, keys.ErrNotFound):
		return Errorf(http.StatusNotFound, "not_found", "no key with that name")
	case errors.Is(err, keys.ErrExists):
		return Errorf(http.StatusConflict, "conflict", "a key with that name exists")
	case errors.Is(err, keys.ErrConfig):
		return Errorf(http.StatusConflict, "conflict", "the key is defined in security.keys; change it in the configuration file and reload")
	default:
		return BadRequest("%v", err)
	}
}

func (s *Server) registerKeyRoutes(r *Router) {
	tag := []string{"Admin"}
	r.Handle("GET", "/api/v1/admin/keys", func(c *Ctx) error {
		list := s.keys.List()
		return c.OK(KeyListResponse{Keys: list, Count: len(list), File: s.keys.File()})
	}, openapi.Op{ID: "adminKeys", Summary: "List API keys", Description: "Every named key from security.keys and from the keys file with its scopes, expiry, last use and rotation state. Secrets are never returned; flat apiKeys and adminKeys entries are not listed.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Keys.", Body: KeyListResponse{}}}})
	r.Handle("POST", "/api/v1/admin/keys", func(c *Ctx) error {
		var req KeyCreateRequest
		if err := c.Bind(&req, false); err != nil {
			return err
		}
		spec := keys.Spec{Name: req.Name, Scopes: req.Scopes, AllowedHosts: req.AllowedHosts, Tenant: req.Tenant, Metadata: req.Metadata, ExpiresAt: req.ExpiresAt}
		if req.ExpiresIn != "" {
			d, err := time.ParseDuration(req.ExpiresIn)
			if err != nil || d <= 0 {
				return BadRequest("expiresIn must be a positive Go duration such as 720h")
			}
			t := time.Now().Add(d).UTC()
			spec.ExpiresAt = &t
		}
		if spec.Tenant != "" && s.cfg.TenantByName(spec.Tenant) == nil {
			return BadRequest("tenant %q is not defined in security.tenants", spec.Tenant)
		}
		for _, sc := range spec.Scopes {
			if sc == keys.ScopeAdmin && !c.Admin {
				return Errorf(http.StatusForbidden, "forbidden", "only admins may create admin keys")
			}
		}
		secret, info, err := s.keys.Create(spec)
		if err != nil {
			return keyError(err)
		}
		s.audit(c, "key.create", map[string]any{"key": info.Name, "scopes": info.EffectiveScopes})
		return c.JSON(http.StatusCreated, KeyCreatedResponse{Key: info, Secret: secret})
	}, openapi.Op{ID: "adminCreateKey", Summary: "Create an API key", Description: "Mints a key, stores its sha256 in the keys file and returns the secret once.", Tags: tag, Admin: true, Request: KeyCreateRequest{}, Responses: []openapi.Resp{{Status: 201, Description: "The new key and its secret.", Body: KeyCreatedResponse{}}, {Status: 409, Description: "Name in use.", Body: Problem{}}}})
	r.Handle("GET", "/api/v1/admin/keys/{name}", func(c *Ctx) error {
		info, ok := s.keys.Get(c.Param("name"))
		if !ok {
			return keyError(keys.ErrNotFound)
		}
		return c.OK(info)
	}, openapi.Op{ID: "adminKey", Summary: "Inspect an API key", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Key.", Body: keys.Info{}}}})
	r.Handle("PATCH", "/api/v1/admin/keys/{name}", func(c *Ctx) error {
		var req KeyUpdateRequest
		if err := c.Bind(&req, false); err != nil {
			return err
		}
		if req.Scopes != nil && !c.Admin {
			for _, sc := range *req.Scopes {
				if sc == keys.ScopeAdmin {
					return Errorf(http.StatusForbidden, "forbidden", "only admins may grant the admin scope")
				}
			}
		}
		info, err := s.keys.Update(c.Param("name"), keys.Update{Scopes: req.Scopes, ExpiresAt: req.ExpiresAt, ClearExpiry: req.ClearExpiry, AllowedHosts: req.AllowedHosts, Disabled: req.Disabled, Metadata: req.Metadata})
		if err != nil {
			return keyError(err)
		}
		s.audit(c, "key.update", map[string]any{"key": info.Name, "disabled": info.Disabled, "scopes": info.EffectiveScopes})
		return c.OK(info)
	}, openapi.Op{ID: "adminUpdateKey", Summary: "Change an API key", Description: "Scopes, expiry, allowed hosts, metadata, or disable and re-enable a key created through the API. Keys from security.keys are changed in the file and reloaded.", Tags: tag, Admin: true, Request: KeyUpdateRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Updated key.", Body: keys.Info{}}, {Status: 409, Description: "Defined in the configuration.", Body: Problem{}}}})
	r.Handle("POST", "/api/v1/admin/keys/{name}/rotate", func(c *Ctx) error {
		var req KeyRotateRequest
		if err := c.Bind(&req, true); err != nil {
			return err
		}
		grace := s.cfg.Security.KeyRotationGrace.Std()
		if req.Grace != "" {
			d, err := time.ParseDuration(req.Grace)
			if err != nil || d < 0 {
				return BadRequest("grace must be a non-negative Go duration such as 30m")
			}
			grace = d
		}
		secret, info, err := s.keys.Rotate(c.Param("name"), grace)
		if err != nil {
			return keyError(err)
		}
		s.audit(c, "key.rotate", map[string]any{"key": info.Name, "grace": grace.String()})
		return c.OK(KeyCreatedResponse{Key: info, Secret: secret})
	}, openapi.Op{ID: "adminRotateKey", Summary: "Rotate an API key", Description: "Issues a new secret for the key; the old one keeps working for the grace period so clients can switch without downtime.", Tags: tag, Admin: true, Request: KeyRotateRequest{}, RequestOptional: true, Responses: []openapi.Resp{{Status: 200, Description: "The key and its new secret.", Body: KeyCreatedResponse{}}}})
	r.Handle("DELETE", "/api/v1/admin/keys/{name}", func(c *Ctx) error {
		name := c.Param("name")
		if err := s.keys.Revoke(name); err != nil {
			return keyError(err)
		}
		s.audit(c, "key.revoke", map[string]any{"key": name})
		return c.OK(OKResult{OK: true})
	}, openapi.Op{ID: "adminRevokeKey", Summary: "Revoke an API key", Description: "Deletes a key created through the API; tokens minted with it stop working too.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "Revoked.", Body: OKResult{}}}})
	r.Handle("POST", "/api/v1/admin/reload", func(c *Ctx) error {
		resp, err := s.Reload()
		if err != nil {
			return Errorf(http.StatusInternalServerError, "internal_error", "reload failed: %v", err)
		}
		s.audit(c, "reload", map[string]any{"keys": resp.Keys})
		return c.OK(resp)
	}, openapi.Op{ID: "adminReload", Summary: "Reload keys and scripts", Description: "Re-reads security.keys from the configuration file, the keys file and the registered scripts directory without a restart; SIGHUP does the same.", Tags: tag, Admin: true, Responses: []openapi.Resp{{Status: 200, Description: "What was reloaded.", Body: ReloadResponse{}}}})
}

// Reload re-reads the reloadable parts of the configuration: named keys
// (from the configuration file and the keys file) and registered scripts.
func (s *Server) Reload() (ReloadResponse, error) {
	resp := ReloadResponse{}
	cfg := s.cfg
	if s.configPath != "" {
		fresh, _, err := config.Load(s.configPath, false)
		if err != nil {
			return resp, err
		}
		if err := fresh.Validate(); err != nil {
			return resp, err
		}
		cfg = fresh
		resp.Config = s.configPath
		// Only the key list is taken from the fresh file; everything else
		// needs a restart.
		s.cfg.Security.Keys = fresh.Security.Keys
	}
	if err := s.keys.Reload(configuredKeys(cfg)); err != nil {
		return resp, err
	}
	resp.Keys = s.keys.Count()
	if s.scripts != nil {
		if err := s.scripts.Reload(); err != nil {
			return resp, err
		}
		resp.Scripts = s.scripts.Count()
	}
	s.log.Info("reloaded", "keys", resp.Keys, "scripts", resp.Scripts, "config", resp.Config)
	return resp, nil
}
