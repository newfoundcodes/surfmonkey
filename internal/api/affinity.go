package api

import (
	"net/http"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// Session affinity. Sessions live in the memory of one instance, so in a
// cluster every request for a session must reach the node that created it.
// Three helpers make that routable without shared state:
//
//   - every response carries Surfmonkey-Node, the instance name, and session
//     and job documents repeat it in their node field;
//   - server.affinity.cookie sets a cookie with the node name on session
//     creation and on every session-scoped response, for load balancers that
//     route by cookie value;
//   - surfmonkey proxy (internal/proxy) learns id → node from creation
//     responses and routes session and job requests accordingly.

// sessionScoped reports whether an operation addresses one session: its
// creation or any route under /api/v1/sessions/{sessionId}.
func sessionScoped(op openapi.Op, pattern string) bool {
	if op.ID == "createSession" {
		return true
	}
	return strings.Contains(pattern, "{sessionId}")
}

// setAffinityCookie writes the node cookie when configured and the request
// addresses a session.
func (s *Server) setAffinityCookie(c *Ctx, op openapi.Op) {
	a := s.cfg.Server.Affinity
	if a.Cookie == "" || !sessionScoped(op, c.R.Pattern) {
		return
	}
	if existing, err := c.R.Cookie(a.Cookie); err == nil && existing.Value == s.node && a.MaxAge == 0 {
		return
	}
	ck := &http.Cookie{Name: a.Cookie, Value: s.node, Path: a.Path, HttpOnly: true, Secure: a.Secure} //nolint:gosec // Secure follows server.affinity.secure: plain HTTP deployments exist
	if ck.Path == "" {
		ck.Path = "/"
	}
	if a.MaxAge > 0 {
		ck.MaxAge = int(a.MaxAge.Std().Seconds())
	}
	switch strings.ToLower(a.SameSite) {
	case "strict":
		ck.SameSite = http.SameSiteStrictMode
	case "none":
		ck.SameSite = http.SameSiteNoneMode
	default:
		ck.SameSite = http.SameSiteLaxMode
	}
	http.SetCookie(c.W, ck)
}
