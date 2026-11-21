package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// Identity describes who is calling. Every request that passed
// authentication carries one, even on servers without keys.
type Identity struct {
	// Name is the key name, the tenant name, "api-key"/"admin-key" for the
	// flat key lists, "loopback" for keyless admin access on localhost and
	// "anonymous" when no authentication is configured.
	Name string `json:"name"`
	// Kind tells where the identity came from: key, tenant, legacy, token,
	// loopback or anonymous.
	Kind string `json:"kind"`
	// Scopes the caller holds (after defaults); nil means every scope.
	Scopes []string `json:"scopes,omitempty"`
	// Admin is true for admin keys, admin tenants, keys with the admin
	// scope and keyless loopback access.
	Admin bool `json:"admin,omitempty"`
	// ID is a stable, non-secret identifier used for rate limits, quotas,
	// fair queuing and idempotency: key:<name> for named keys,
	// key:<digest> for flat keys, tenant:<name> otherwise.
	ID string `json:"id,omitempty"`
	// Tenant names the tenant the caller belongs to, when any.
	Tenant string `json:"tenant,omitempty"`
	// Key is the named key record when the caller used one.
	Key *keys.Key `json:"-"`
	// Token is set when a short-lived token was used instead of a key.
	Token *TokenClaims `json:"-"`
	// HostLists restrict navigations of this caller: every non-empty list
	// (the tenant's, the key's) must allow a host.
	HostLists [][]string `json:"allowedHosts,omitempty"`
}

// Has reports whether the identity holds a scope (nil scopes hold all).
func (id *Identity) Has(scope string) bool {
	if id == nil {
		return false
	}
	if scope == "" || id.Scopes == nil {
		return true
	}
	for _, s := range id.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

type identityKey struct{}

// withIdentity stores the identity in a context for code that has no Ctx
// (action steps, job runners).
func withIdentity(ctx context.Context, id *Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// identityFrom returns the identity stored in a context, or nil.
func identityFrom(ctx context.Context) *Identity {
	id, _ := ctx.Value(identityKey{}).(*Identity)
	return id
}

// legacyScopes are what a flat apiKeys entry or a tenant key may do: every
// non-admin scope, as before scopes existed.
var legacyScopes = []string{keys.ScopeCapture, keys.ScopeSessions, keys.ScopeCDP}

// scopeFor returns the scope an operation needs ("" for none).
func scopeFor(op openapi.Op, path string) string {
	switch {
	case op.Admin:
		return keys.ScopeAdmin
	case op.ID == "pageCdp" || op.ID == "sessionCdp" || strings.HasSuffix(path, "/cdp"):
		return keys.ScopeCDP
	case op.NoAuth:
		return ""
	case op.ID == "quota" || op.ID == "capabilities" || op.ID == "systemInfo" || strings.HasPrefix(path, "/api/v1/reference/") || op.ID == "errorCodes" || op.ID == "createToken":
		return ""
	case strings.HasPrefix(path, "/api/v1/sessions"):
		return keys.ScopeSessions
	default:
		return keys.ScopeCapture
	}
}

// digestID derives the stable id of a flat key without exposing it.
func digestID(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return "key:" + hex.EncodeToString(sum[:8])
}

// authenticate resolves the caller and checks the operation's scope.
func (s *Server) authenticate(c *Ctx, op openapi.Op) error {
	secret, fromQuery := s.extractKey(c.R)
	c.Key = secret
	id, err := s.resolveIdentity(c, secret, fromQuery)
	if err != nil {
		return err
	}
	c.Ident = id
	c.Admin = id.Admin
	if id.Tenant != "" {
		c.Tenant = s.cfg.TenantByName(id.Tenant)
	}
	required := scopeFor(op, c.R.URL.Path)
	if op.Admin {
		if !id.Admin {
			return Errorf(http.StatusForbidden, "forbidden", "the API key is not an admin key")
		}
		return nil
	}
	if required != "" && !id.Has(required) {
		return Errorf(http.StatusForbidden, "insufficient_scope", "this key may not call %s operations", required).
			WithDetails(map[string]any{"required": required, "granted": id.Scopes})
	}
	if id.Token != nil {
		if err := id.Token.allows(c.R); err != nil {
			return err
		}
	}
	if id.Key != nil {
		s.keys.Touch(id.Key, s.clientIP(c.R), op.ID)
	}
	return nil
}

// resolveIdentity turns a secret (or its absence) into an identity.
func (s *Server) resolveIdentity(c *Ctx, secret string, fromQuery bool) (*Identity, error) {
	sec := &s.cfg.Security
	// Short-lived tokens are recognisable by their prefix.
	if strings.HasPrefix(secret, tokenPrefix) {
		return s.resolveToken(secret)
	}
	if fromQuery && !sec.AllowQueryKey {
		// A long-lived key in a URL is refused even when it would match.
		c.W.Header().Set("WWW-Authenticate", `Bearer realm="surfmonkey"`)
		return nil, Errorf(http.StatusUnauthorized, "unauthorized", "API keys are not accepted in the query string; send a short-lived token (POST /api/v1/auth/tokens) as ?token= instead")
	}
	// A verified client certificate authenticates a request that carries no
	// key, when security.clientCertificates knows it.
	if secret == "" {
		if cert := clientCertificate(c.R); cert != nil && len(sec.ClientCertificates) > 0 {
			id, err := s.certificateIdentity(cert)
			if err == nil {
				if id.Admin {
					c.Admin = true
				}
				return id, nil
			}
			return nil, Errorf(http.StatusUnauthorized, "unauthorized", "the client certificate (%s) matches no identity in security.clientCertificates", cert.Subject.CommonName)
		}
	}
	// Named keys.
	if secret != "" && s.keys != nil && s.keys.Count() > 0 {
		k, kerr := s.keys.Authenticate(secret)
		switch {
		case kerr == nil:
			id := &Identity{Name: k.Name, Kind: "key", Scopes: k.EffectiveScopes(), Admin: k.Has(keys.ScopeAdmin), ID: "key:" + k.Name, Key: k, Tenant: k.Tenant}
			if len(k.AllowedHosts) > 0 {
				id.HostLists = append(id.HostLists, append([]string{}, k.AllowedHosts...))
			}
			if k.Tenant != "" {
				if t := s.cfg.TenantByName(k.Tenant); t != nil && len(t.AllowedHosts) > 0 {
					id.HostLists = append(id.HostLists, append([]string{}, t.AllowedHosts...))
				}
			}
			return id, nil
		case errors.Is(kerr, keys.ErrExpired):
			return nil, Errorf(http.StatusUnauthorized, "unauthorized", "API key %q expired", k.Name)
		case errors.Is(kerr, keys.ErrDisabled):
			return nil, Errorf(http.StatusUnauthorized, "unauthorized", "API key %q is disabled", k.Name)
		}
	}
	// Tenants.
	if t := s.cfg.Tenant(secret); t != nil {
		scopes := legacyScopes
		if len(t.Scopes) > 0 {
			scopes = append([]string{}, t.Scopes...)
		}
		id := &Identity{Name: t.Name, Kind: "tenant", Scopes: scopes, Admin: t.Admin, ID: "tenant:" + t.Name, Tenant: t.Name}
		if len(t.AllowedHosts) > 0 {
			id.HostLists = [][]string{append([]string{}, t.AllowedHosts...)}
		}
		if t.Admin {
			id.Scopes = nil
		}
		c.Tenant = t
		return id, nil
	}
	// Flat key lists.
	admins := s.cfg.EffectiveAdminKeys()
	if secret != "" && matchesKey(secret, sec.AdminKeys) {
		return &Identity{Name: "admin-key", Kind: "legacy", Admin: true, ID: digestID(secret)}, nil
	}
	if secret != "" && matchesKey(secret, sec.APIKeys) {
		id := &Identity{Name: "api-key", Kind: "legacy", Scopes: legacyScopes, ID: digestID(secret)}
		if matchesKey(secret, admins) {
			id.Admin, id.Scopes = true, nil
		}
		return id, nil
	}
	// Nothing matched.
	if s.authRequired() {
		c.W.Header().Set("WWW-Authenticate", `Bearer realm="surfmonkey"`)
		if secret == "" {
			return nil, Errorf(http.StatusUnauthorized, "unauthorized", "API key required; send it in the %s header or as a Bearer token", sec.APIKeyHeader)
		}
		return nil, Errorf(http.StatusUnauthorized, "unauthorized", "invalid API key")
	}
	// No keys configured at all: anonymous, admin only from loopback.
	if isLoopback(s.clientIP(c.R)) {
		return &Identity{Name: "loopback", Kind: "loopback", Admin: true, ID: "ip:" + s.clientIP(c.R)}, nil
	}
	return &Identity{Name: "anonymous", Kind: "anonymous", Scopes: legacyScopes, ID: "ip:" + s.clientIP(c.R)}, nil
}

// authRequired reports whether a request must carry credentials: when any
// key exists (configuration or file), and always under the production
// profile, which never serves anonymous requests, so a server whose last key
// was revoked answers 401 instead of opening up.
func (s *Server) authRequired() bool {
	if s.cfg.Profile == config.ProfileProduction || s.cfg.AuthRequired() {
		return true
	}
	return s.keys != nil && s.keys.Count() > 0
}

// extractKey finds the credential in the request and whether it came from
// the query string.
func (s *Server) extractKey(r *http.Request) (string, bool) {
	if v := r.Header.Get(s.cfg.Security.APIKeyHeader); v != "" {
		return strings.TrimSpace(v), false
	}
	if auth := r.Header.Get("Authorization"); auth != "" {
		if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			return strings.TrimSpace(auth[7:]), false
		}
	}
	q := r.URL.Query()
	if v := q.Get("token"); v != "" {
		return v, true
	}
	if v := q.Get("api_key"); v != "" {
		return v, true
	}
	return "", false
}

func matchesKey(key string, keys []string) bool {
	for _, k := range keys {
		if len(k) == len(key) && subtle.ConstantTimeCompare([]byte(k), []byte(key)) == 1 {
			return true
		}
	}
	return false
}

// hostLists returns the caller's host allow-lists for a new session.
func (c *Ctx) hostLists() [][]string {
	if c.Ident == nil {
		return nil
	}
	return c.Ident.HostLists
}
