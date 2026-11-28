package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/keys"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// Short-lived tokens let browsers open EventSource, WebSocket and download
// URLs without putting a long-lived API key in the URL: an authenticated
// client mints a token bound to its own identity, a subset of its scopes,
// an expiry and optionally one session or path prefix, and passes it as
// ?token=. Tokens are HMAC-signed with security.tokens.secret, so every node
// sharing the secret accepts them and nothing has to be stored.

const tokenPrefix = "smt_"

// TokenClaims is the signed payload of a token.
type TokenClaims struct {
	Subject   string   `json:"sub"`           // identity name
	Kind      string   `json:"kind"`          // key, tenant, legacy
	ID        string   `json:"id"`            // stable identity id (key:…, tenant:…)
	Tenant    string   `json:"ten,omitempty"` // tenant name
	Scopes    []string `json:"scp"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
	Session   string   `json:"ses,omitempty"` // bound to one session
	Path      string   `json:"pth,omitempty"` // bound to a path prefix
	Nonce     string   `json:"jti"`
}

// allows checks the request against the token's bindings.
func (t *TokenClaims) allows(r *http.Request) error {
	p := r.URL.Path
	if t.Path != "" && !strings.HasPrefix(p, t.Path) {
		return Errorf(http.StatusForbidden, "forbidden", "this token is bound to %s", t.Path)
	}
	if t.Session != "" {
		base := "/api/v1/sessions/" + t.Session
		if p != base && !strings.HasPrefix(p, base+"/") {
			return Errorf(http.StatusForbidden, "forbidden", "this token is bound to session %s", t.Session)
		}
	}
	return nil
}

type tokenSigner struct {
	secret    []byte
	ephemeral bool
}

func newTokenSigner(secret string) (*tokenSigner, error) {
	if secret != "" {
		return &tokenSigner{secret: []byte(secret)}, nil
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	return &tokenSigner{secret: b[:], ephemeral: true}, nil
}

func (ts *tokenSigner) sign(payload []byte) string {
	mac := hmac.New(sha256.New, ts.secret)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// mint encodes and signs claims.
func (ts *tokenSigner) mint(c TokenClaims) (string, error) {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	c.Nonce = hex.EncodeToString(nonce[:])
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return tokenPrefix + body + "." + ts.sign(payload), nil
}

var errBadToken = errors.New("malformed token")

// parse verifies a token and returns its claims.
func (ts *tokenSigner) parse(tok string, now time.Time) (*TokenClaims, error) {
	rest, ok := strings.CutPrefix(tok, tokenPrefix)
	if !ok {
		return nil, errBadToken
	}
	body, sig, ok := strings.Cut(rest, ".")
	if !ok {
		return nil, errBadToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, errBadToken
	}
	want := ts.sign(payload)
	if subtle.ConstantTimeCompare([]byte(want), []byte(sig)) != 1 {
		return nil, errors.New("bad token signature")
	}
	var c TokenClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, errBadToken
	}
	if now.Unix() >= c.ExpiresAt {
		return nil, errors.New("token expired")
	}
	return &c, nil
}

// resolveToken authenticates a request that carries a token.
func (s *Server) resolveToken(tok string) (*Identity, error) {
	if s.tokens == nil || !s.cfg.Security.Tokens.Enabled {
		return nil, Errorf(http.StatusUnauthorized, "unauthorized", "tokens are disabled on this server")
	}
	claims, err := s.tokens.parse(tok, time.Now())
	if err != nil {
		return nil, Errorf(http.StatusUnauthorized, "unauthorized", "invalid token: %v", err)
	}
	id := &Identity{Name: claims.Subject, Kind: "token", Scopes: append([]string{}, claims.Scopes...), ID: claims.ID, Token: claims, Tenant: claims.Tenant}
	if id.Scopes == nil {
		id.Scopes = []string{}
	}
	switch claims.Kind {
	case "key":
		// The key must still exist and be usable; revoking it kills its tokens.
		if s.keys == nil {
			return nil, Errorf(http.StatusUnauthorized, "unauthorized", "invalid token: key store unavailable")
		}
		info, ok := s.keys.Get(claims.Subject)
		if !ok || info.Disabled || info.Expired {
			return nil, Errorf(http.StatusUnauthorized, "unauthorized", "invalid token: its key is no longer valid")
		}
		if len(info.AllowedHosts) > 0 {
			id.HostLists = append(id.HostLists, append([]string{}, info.AllowedHosts...))
		}
		if info.Tenant != "" {
			if t := s.cfg.TenantByName(info.Tenant); t != nil && len(t.AllowedHosts) > 0 {
				id.HostLists = append(id.HostLists, append([]string{}, t.AllowedHosts...))
			}
		}
	case "tenant":
		t := s.cfg.TenantByName(claims.Tenant)
		if t == nil {
			return nil, Errorf(http.StatusUnauthorized, "unauthorized", "invalid token: its tenant no longer exists")
		}
		if len(t.AllowedHosts) > 0 {
			id.HostLists = [][]string{append([]string{}, t.AllowedHosts...)}
		}
	}
	return id, nil
}

// TokenRequest asks for a token.
type TokenRequest struct {
	TTL       string   `json:"ttl,omitempty" doc:"Lifetime as a Go duration, up to security.tokens.maxTtl (default security.tokens.defaultTtl)." example:"10m"`
	Scopes    []string `json:"scopes,omitempty" doc:"Subset of the caller's scopes to grant; default: the caller's non-admin scopes."`
	SessionID string   `json:"sessionId,omitempty" doc:"Bind the token to one session: only its endpoints accept it."`
	Path      string   `json:"path,omitempty" doc:"Bind the token to a path prefix such as /api/v1/sessions/ses_x/events." example:"/api/v1/jobs/job_x/result"`
}

// TokenResponse carries a minted token.
type TokenResponse struct {
	Token     string    `json:"token" doc:"Send as ?token=… in URLs, or like an API key."`
	ExpiresAt time.Time `json:"expiresAt" doc:"When it stops working."`
	Scopes    []string  `json:"scopes" doc:"Scopes granted."`
	Subject   string    `json:"subject" doc:"Identity the token acts as."`
}

func (s *Server) registerTokenRoutes(r *Router) {
	r.Handle("POST", "/api/v1/auth/tokens", func(c *Ctx) error {
		if s.tokens == nil || !s.cfg.Security.Tokens.Enabled {
			return Errorf(http.StatusNotImplemented, "tokens_disabled", "short-lived tokens are disabled (security.tokens.enabled)")
		}
		if c.Ident == nil || c.Ident.Kind == "anonymous" || c.Ident.Kind == "loopback" {
			return Errorf(http.StatusUnauthorized, "unauthorized", "tokens are minted for authenticated API keys only")
		}
		if c.Ident.Token != nil {
			return Errorf(http.StatusForbidden, "forbidden", "a token cannot mint another token")
		}
		var req TokenRequest
		if err := c.Bind(&req, true); err != nil {
			return err
		}
		tcfg := s.cfg.Security.Tokens
		ttl := tcfg.DefaultTTL.Std()
		if req.TTL != "" {
			d, err := time.ParseDuration(req.TTL)
			if err != nil || d <= 0 {
				return BadRequest("ttl must be a positive Go duration such as 10m")
			}
			ttl = d
		}
		if max := tcfg.MaxTTL.Std(); max > 0 && ttl > max {
			return BadRequest("ttl exceeds security.tokens.maxTtl (%s)", max)
		}
		// Scopes: a subset of the caller's, never admin.
		granted := c.Ident.Scopes
		if granted == nil {
			granted = legacyScopes
		}
		scopes, err := keys.NormaliseScopes(req.Scopes)
		if err != nil {
			return BadRequest("%v", err)
		}
		if len(scopes) == 0 {
			scopes = []string{}
			for _, sc := range granted {
				if sc != keys.ScopeAdmin {
					scopes = append(scopes, sc)
				}
			}
		}
		for _, sc := range scopes {
			if sc == keys.ScopeAdmin {
				return BadRequest("tokens cannot carry the admin scope")
			}
			if !c.Ident.Has(sc) {
				return Errorf(http.StatusForbidden, "insufficient_scope", "this key does not hold the %s scope", sc).WithDetails(map[string]any{"required": sc, "granted": granted})
			}
		}
		if req.SessionID != "" {
			if _, err := c.scopedSessionByID(req.SessionID); err != nil {
				return err
			}
		}
		if req.Path != "" && !strings.HasPrefix(req.Path, "/") {
			return BadRequest("path must start with /")
		}
		now := time.Now()
		claims := TokenClaims{Subject: c.Ident.Name, Kind: c.Ident.Kind, ID: c.Ident.ID, Scopes: scopes, IssuedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix(), Session: req.SessionID, Path: req.Path}
		if c.Tenant != nil {
			claims.Tenant = c.Tenant.Name
		}
		tok, err := s.tokens.mint(claims)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusCreated, TokenResponse{Token: tok, ExpiresAt: time.Unix(claims.ExpiresAt, 0).UTC(), Scopes: scopes, Subject: claims.Subject})
	}, openapi.Op{ID: "createToken", Summary: "Mint a short-lived token", Description: "Returns a signed token that acts as the calling key for a limited time, optionally bound to one session or a path prefix and to a subset of the key's scopes. Use it as ?token=… for EventSource, WebSocket and download URLs so the long-lived key never appears in a URL. Tokens never carry the admin scope and die with their key.", Tags: []string{"System"}, Request: TokenRequest{}, RequestOptional: true, Responses: []openapi.Resp{{Status: 201, Description: "Token.", Body: TokenResponse{}}, {Status: 404, Description: "The token is for a session that does not exist.", Body: Problem{}}}})
}
