package api

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// statusWriter records the status code and bytes written.
type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

// Flush supports streaming responses.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		if w.status == 0 {
			w.status = http.StatusOK
		}
		f.Flush()
	}
}

// Hijack supports connection upgrades.
func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijacking not supported")
}

// Unwrap exposes the underlying writer for http.ResponseController.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// wrap applies the global middleware chain.
func (s *Server) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		reqID := r.Header.Get("X-Request-ID")
		if reqID == "" || len(reqID) > 128 {
			reqID = newRequestID()
		}
		sw.Header().Set("X-Request-ID", reqID)
		sw.Header().Set("Surfmonkey-API-Version", apiVersion)
		sw.Header().Set("Surfmonkey-Node", s.node)
		if s.cfg.Security.SecureHeaders {
			h := sw.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Cache-Control", "no-store")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
		}
		s.mInflight.Inc()
		defer s.mInflight.Dec()

		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic serving request", "panic", rec, "path", r.URL.Path, "requestId", reqID, "stack", string(debug.Stack()))
				if sw.status == 0 {
					writeProblem(sw, &Problem{Type: problemTypeBase + "internal_error", Title: "Internal Server Error", Status: 500, Detail: "internal server error", Code: "internal_error", RequestID: reqID, Instance: r.URL.Path})
				}
			}
			s.logRequest(r, sw, start, reqID)
		}()

		if s.cfg.Server.CORS.Enabled && !s.cors(sw, r) {
			return
		}
		if r.ContentLength > s.cfg.Server.MaxBodyBytes {
			writeProblem(sw, toProblem(&http.MaxBytesError{Limit: s.cfg.Server.MaxBodyBytes}, r.URL.Path, reqID))
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(sw, r.Body, s.cfg.Server.MaxBodyBytes)
		}
		next.ServeHTTP(sw, r)
	})
}

func (s *Server) logRequest(r *http.Request, sw *statusWriter, start time.Time, reqID string) {
	status := sw.status
	if status == 0 {
		status = http.StatusOK
	}
	op := r.Pattern
	if op == "" {
		op = "unmatched"
	}
	s.mRequests.Inc(op, strconv.Itoa(status/100)+"xx")
	s.mDuration.Timer(start, op)
	if !s.cfg.Logging.RequestLogging {
		return
	}
	if r.URL.Path == "/health" || r.URL.Path == "/healthz" || r.URL.Path == "/livez" || r.URL.Path == "/readyz" || r.URL.Path == s.cfg.Metrics.Path {
		if status < 400 {
			return
		}
	}
	level := s.log.Info
	if status >= 500 {
		level = s.log.Error
	} else if status >= 400 {
		level = s.log.Warn
	}
	level("request", "method", r.Method, "path", r.URL.Path, "status", status, "bytes", sw.bytes, "durationMs", time.Since(start).Milliseconds(), "ip", s.clientIP(r), "requestId", reqID, "ua", r.UserAgent())
}

// cors handles CORS headers and preflight; returns false when the request was
// fully handled.
func (s *Server) cors(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	cfg := s.cfg.Server.CORS
	allowed := false
	for _, o := range cfg.AllowedOrigins {
		if o == "*" || strings.EqualFold(o, origin) {
			allowed = true
			break
		}
		if strings.HasPrefix(o, "*.") && strings.HasSuffix(strings.ToLower(origin), strings.ToLower(o[1:])) {
			allowed = true
			break
		}
	}
	if !allowed {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusForbidden)
			return false
		}
		return true
	}
	h := w.Header()
	if cfg.AllowCredentials || len(cfg.AllowedOrigins) > 1 || cfg.AllowedOrigins[0] != "*" {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Add("Vary", "Origin")
	} else {
		h.Set("Access-Control-Allow-Origin", "*")
	}
	if cfg.AllowCredentials {
		h.Set("Access-Control-Allow-Credentials", "true")
	}
	if len(cfg.ExposedHeaders) > 0 {
		h.Set("Access-Control-Expose-Headers", strings.Join(cfg.ExposedHeaders, ", "))
	}
	if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
		h.Set("Access-Control-Allow-Methods", strings.Join(cfg.AllowedMethods, ", "))
		if reqHeaders := r.Header.Get("Access-Control-Request-Headers"); reqHeaders != "" && len(cfg.AllowedHeaders) == 0 {
			h.Set("Access-Control-Allow-Headers", reqHeaders)
		} else {
			h.Set("Access-Control-Allow-Headers", strings.Join(cfg.AllowedHeaders, ", "))
		}
		if cfg.MaxAge > 0 {
			h.Set("Access-Control-Max-Age", strconv.Itoa(int(cfg.MaxAge.Std().Seconds())))
		}
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	return true
}

// routeHandler applies per-route concerns: auth, rate limiting, browser slots
// and error rendering.
func (s *Server) routeHandler(h HandlerFunc, op openapi.Op) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := &Ctx{W: w, R: r, Server: s, Start: time.Now(), RequestID: w.Header().Get("X-Request-ID"), op: op.ID}
		s.setAffinityCookie(c, op)
		if op.Deprecated {
			// RFC 9745 Deprecation and RFC 8594 Sunset headers, plus a link
			// to the versioning policy, so clients notice before removal.
			h := w.Header()
			h.Set("Deprecation", "@"+strconv.FormatInt(apiV1DeprecationDate.Unix(), 10))
			if !op.Sunset.IsZero() {
				h.Set("Sunset", op.Sunset.UTC().Format(http.TimeFormat))
			}
			policy := strings.TrimRight(s.cfg.Docs.ExternalURL, "/")
			if policy == "" {
				policy = s.PublicURL()
			}
			link := `<` + policy + `/api/versioning/>; rel="deprecation"; type="text/html"`
			if op.Replacement != "" {
				link += `, <` + s.PublicURL() + `/openapi.json#/operations/` + op.Replacement + `>; rel="successor-version"`
			}
			h.Add("Link", link)
		}
		if !op.NoAuth {
			if err := s.authenticate(c, op.Admin); err != nil {
				s.mAuthFail.Inc()
				s.writeError(c, err)
				return
			}
			if s.limiter != nil {
				key := s.clientIP(r)
				if s.cfg.Security.RateLimit.PerAPIKey && c.Key != "" {
					key = "key:" + c.Key
				}
				if ok, wait := s.limiter.Allow(key); !ok {
					s.mRateLimited.Inc()
					secs := int(wait.Seconds()) + 1
					w.Header().Set("Retry-After", strconv.Itoa(secs))
					s.writeError(c, Errorf(http.StatusTooManyRequests, "rate_limited", "rate limit exceeded; retry in %d second(s)", secs))
					return
				}
			}
			if err := s.tenantLimit(c); err != nil {
				s.writeError(c, err)
				return
			}
			if c.Tenant != nil {
				s.mTenantRequests.Inc(c.Tenant.Name)
			}
		}
		run := func(c *Ctx) error {
			if isNewWork(op, c.R.URL.Path) {
				if err := s.refuseIfExhausted(c); err != nil {
					return err
				}
			}
			if countsAgainstQuota(op) {
				if err := s.takeQuota(c, 1); err != nil {
					return err
				}
			}
			if op.Heavy {
				release, err := s.acquireSlot(c.R.Context(), s.slotClient(c))
				if err != nil {
					return err
				}
				defer release()
			}
			return h(c)
		}
		if op.Idempotent {
			if err := s.idempotent(c, run); err != nil {
				s.writeError(c, err)
			}
			return
		}
		if err := run(c); err != nil {
			s.writeError(c, err)
		}
	})
}

// authenticate validates the API key when authentication is configured.
func (s *Server) authenticate(c *Ctx, admin bool) error {
	key := s.extractKey(c.R)
	c.Key = key
	c.Tenant = s.cfg.Tenant(key)
	if admin {
		adminKeys := s.cfg.EffectiveAdminKeys()
		if len(adminKeys) == 0 {
			// No keys configured anywhere: admin endpoints are open only on loopback.
			if !isLoopback(s.clientIP(c.R)) {
				return Errorf(http.StatusForbidden, "forbidden", "admin endpoints require security.adminKeys when accessed remotely")
			}
			c.Admin = true
			return nil
		}
		if key == "" {
			return Errorf(http.StatusUnauthorized, "unauthorized", "admin API key required")
		}
		if !matchesKey(key, adminKeys) {
			return Errorf(http.StatusForbidden, "forbidden", "the API key is not an admin key")
		}
		c.Admin = true
		return nil
	}
	if !s.cfg.AuthRequired() {
		return nil
	}
	if key == "" {
		c.W.Header().Set("WWW-Authenticate", `Bearer realm="surfmonkey"`)
		return Errorf(http.StatusUnauthorized, "unauthorized", "API key required; send it in the %s header or as a Bearer token", s.cfg.Security.APIKeyHeader)
	}
	if c.Tenant == nil && !matchesKey(key, s.cfg.Security.APIKeys) && !matchesKey(key, s.cfg.Security.AdminKeys) {
		return Errorf(http.StatusUnauthorized, "unauthorized", "invalid API key")
	}
	c.Admin = matchesKey(key, s.cfg.EffectiveAdminKeys())
	return nil
}

func (s *Server) extractKey(r *http.Request) string {
	if v := r.Header.Get(s.cfg.Security.APIKeyHeader); v != "" {
		return strings.TrimSpace(v)
	}
	if auth := r.Header.Get("Authorization"); auth != "" {
		if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			return strings.TrimSpace(auth[7:])
		}
	}
	if s.cfg.Security.AllowQueryKey {
		if v := r.URL.Query().Get("api_key"); v != "" {
			return v
		}
	}
	return ""
}

func matchesKey(key string, keys []string) bool {
	for _, k := range keys {
		if len(k) == len(key) && subtle.ConstantTimeCompare([]byte(k), []byte(key)) == 1 {
			return true
		}
	}
	return false
}

// clientIP returns the client address, honouring X-Forwarded-For from trusted proxies.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if len(s.cfg.Server.TrustedProxies) == 0 || !s.trustedProxy(host) {
		return host
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			ip := strings.TrimSpace(parts[i])
			if ip != "" && !s.trustedProxy(ip) {
				return ip
			}
		}
		if ip := strings.TrimSpace(parts[0]); ip != "" {
			return ip
		}
	}
	if real := r.Header.Get("X-Real-IP"); real != "" {
		return strings.TrimSpace(real)
	}
	return host
}

func (s *Server) trustedProxy(ip string) bool {
	addr := net.ParseIP(ip)
	if addr == nil {
		return false
	}
	for _, p := range s.cfg.Server.TrustedProxies {
		if _, cidr, err := net.ParseCIDR(p); err == nil {
			if cidr.Contains(addr) {
				return true
			}
			continue
		}
		if other := net.ParseIP(p); other != nil && other.Equal(addr) {
			return true
		}
	}
	return false
}

func isLoopback(ip string) bool {
	addr := net.ParseIP(ip)
	return addr != nil && addr.IsLoopback()
}

// writeError renders an error as a problem document.
func (s *Server) writeError(c *Ctx, err error) {
	p := toProblem(err, c.R.URL.Path, c.RequestID)
	if p.Code == browser.CodeHostCircuitOpen {
		s.mBreakerRefused.Inc()
		breakerRetryAfter(c.W.Header(), p)
	}
	if p.Code == "queue_unavailable" && c.W.Header().Get("Retry-After") == "" {
		c.W.Header().Set("Retry-After", "2")
	}
	switch {
	case p.Status == http.StatusBadGateway || p.Status == http.StatusGatewayTimeout:
		// Upstream pages failing or timing out is routine, not a server fault.
		s.log.Warn("upstream failure", "operation", c.op, "code", p.Code, "detail", p.Detail, "requestId", c.RequestID)
	case p.Status >= 500:
		s.log.Error("request failed", "operation", c.op, "code", p.Code, "error", err, "requestId", c.RequestID)
	default:
		s.log.Debug("request rejected", "operation", c.op, "status", p.Status, "code", p.Code, "detail", p.Detail, "requestId", c.RequestID)
	}
	writeProblem(c.W, p)
}

func writeProblem(w http.ResponseWriter, p *Problem) {
	h := w.Header()
	h.Set("Content-Type", "application/problem+json; charset=utf-8")
	h.Del("Content-Length")
	w.WriteHeader(p.Status)
	// Encoded with encoding/json, which escapes HTML; the content type is JSON.
	_ = json.NewEncoder(w).Encode(p)
}

func newRequestID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b)
}

// apiVersion is the major version served under /api/v1, echoed on every
// response so clients can detect the server's contract.
const apiVersion = "1"

// apiV1DeprecationDate is the reference date used in Deprecation headers of
// operations marked deprecated in this version. It is set when a deprecation
// is announced and documented in the versioning policy.
var apiV1DeprecationDate = time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
