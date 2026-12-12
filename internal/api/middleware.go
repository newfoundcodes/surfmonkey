package api

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

// permissionsPolicy denies every powerful browser feature to documents served
// by the API (there are none that need them); sent with security.secureHeaders.
//
// Name only features current Chromium recognizes: a browser logs every other
// name as a console error on each page. browsing-topics and interest-cohort
// were dropped when Chromium 159 removed them; the Beta channel check of
// browser-update.yml exists to show such a change before the pin moves.
const permissionsPolicy = "accelerometer=(), autoplay=(), camera=(), display-capture=(), encrypted-media=(), fullscreen=(), geolocation=(), gyroscope=(), hid=(), idle-detection=(), local-fonts=(), magnetometer=(), microphone=(), midi=(), payment=(), picture-in-picture=(), publickey-credentials-get=(), screen-wake-lock=(), serial=(), usb=(), xr-spatial-tracking=()"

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
			h.Set("Permissions-Policy", permissionsPolicy)
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
		}
		s.mInflight.Inc()
		defer s.mInflight.Dec()
		var endSpan func(status int, bytes int64)
		r, endSpan = s.traceRequest(sw, r, reqID)
		sampler := s.sampleBody(r)

		defer func() {
			rec := recover()
			// A response that failed after it started is cut off by panicking with http.ErrAbortHandler, which is
			// how a handler tells the HTTP server to close the connection instead of ending the response; the
			// request is logged and traced as any other, and the panic goes on.
			recErr, _ := rec.(error)
			aborted := errors.Is(recErr, http.ErrAbortHandler)
			if rec != nil && !aborted {
				s.log.Error("panic serving request", "panic", rec, "path", r.URL.Path, "requestId", reqID, "stack", string(debug.Stack()))
				if sw.status == 0 {
					writeProblem(sw, &Problem{Type: problemTypeBase + "internal_error", Title: "Internal Server Error", Status: 500, Detail: "internal server error", Code: "internal_error", RequestID: reqID, Instance: r.URL.Path})
				}
			}
			s.logRequest(r, sw, start, reqID)
			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			s.maybeSample(r, sampler, status, time.Since(start), reqID)
			endSpan(status, sw.bytes)
			if aborted {
				panic(http.ErrAbortHandler)
			}
		}()

		if s.cfg.Server.CORS.Enabled && !s.cors(sw, r) {
			return
		}
		if r.ContentLength > s.cfg.Server.MaxBodyBytes {
			writeProblem(sw, toProblem(&http.MaxBytesError{Limit: s.cfg.Server.MaxBodyBytes}, r.URL.Path, reqID))
			return
		}
		// Go bounds header bytes (server.maxHeaderBytes, enforced by the HTTP
		// server before this runs) but not the number of fields.
		if n := headerFieldCount(r.Header); n > s.cfg.Server.MaxHeaderCount {
			writeProblem(sw, &Problem{Type: problemTypeBase + "headers_too_large", Title: "Request Header Fields Too Large", Status: http.StatusRequestHeaderFieldsTooLarge, Detail: fmt.Sprintf("the request carries %d header fields; at most %d are accepted (server.maxHeaderCount)", n, s.cfg.Server.MaxHeaderCount), Code: "headers_too_large", RequestID: reqID, Instance: r.URL.Path})
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(sw, r.Body, s.cfg.Server.MaxBodyBytes)
		}
		next.ServeHTTP(sw, r)
	})
}

// headerFieldCount counts header fields including repeated names.
func headerFieldCount(h http.Header) int {
	n := 0
	for _, v := range h {
		n += len(v)
	}
	return n
}

// armWrite gives the next write of a streaming response a deadline
// (server.streamWriteTimeout), so a client that stops reading is dropped
// instead of pinning the connection, the goroutine and the page it watches.
func (s *Server) armWrite(w http.ResponseWriter) {
	if d := s.cfg.Server.StreamWriteTimeout.Std(); d > 0 {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
	}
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
	if r.ContentLength > 0 {
		s.mReqBytes.Add(r.ContentLength, op)
	}
	if sw.bytes > 0 {
		s.mRespBytes.Add(sw.bytes, op)
	}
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
	attrs := []any{"method", r.Method, "path", r.URL.Path, "status", status, "bytes", sw.bytes, "durationMs", time.Since(start).Milliseconds(), "ip", s.clientIP(r), "requestId", reqID, "ua", r.UserAgent()}
	if tid := traceIDOf(r); tid != "" {
		attrs = append(attrs, "traceId", tid)
	}
	level("request", attrs...)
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
		// A page served from a public address that calls a server on a private one
		// (the documentation's playground calling localhost) asks first; an origin
		// that is allowed to call the API at all may do that.
		if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
			h.Set("Access-Control-Allow-Private-Network", "true")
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
		c := &Ctx{W: w, R: r, Server: s, Start: time.Now(), RequestID: w.Header().Get("X-Request-ID"), op: op.ID, timings: &timings{}, live: true}
		c.R = c.R.WithContext(withTimings(c.R.Context(), c.timings))
		c.annotateSpan(op)
		if s.auditLog != nil && !op.NoAuth {
			c.aud = &auditInfo{}
			c.R = c.R.WithContext(withAuditInfo(c.R.Context(), c.aud))
			defer func() {
				status, bytes := http.StatusOK, int64(0)
				if sw, ok := w.(*statusWriter); ok {
					if sw.status != 0 {
						status = sw.status
					}
					bytes = sw.bytes
				}
				s.auditLog.request(c, op, status, bytes, time.Since(c.Start), c.problem)
			}()
		}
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
			if err := s.authenticate(c, op); err != nil {
				s.mAuthFail.Inc()
				s.writeError(c, err)
				return
			}
			c.R = c.R.WithContext(withIdentity(c.R.Context(), c.Ident))
			c.annotateSpan(op)
			if s.limiter != nil {
				key := s.clientIP(r)
				if s.cfg.Security.RateLimit.PerAPIKey && c.Ident != nil && c.Ident.ID != "" && !strings.HasPrefix(c.Ident.ID, "ip:") {
					key = c.Ident.ID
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
		// render is the work of the operation: a browser slot, then the handler.
		render := func(c *Ctx) error {
			if op.Heavy {
				release, err := s.acquireSlot(c.R.Context(), s.slotClient(c))
				if err != nil {
					return err
				}
				defer release()
			}
			return h(c)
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
			if op.Cacheable != "" {
				// After the checks every request passes, so that an answer from the cache is counted and limited
				// like any other, and before the slot, which an answer from the cache does not need.
				return s.cached(c, op, render)
			}
			return render(c)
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
	var aborted *abortedResponse
	if errors.As(err, &aborted) {
		// The status and the start of the document are with the client already; a problem document would be
		// appended to them. The client has to learn that the document is not complete.
		s.log.Warn("response cut off", "operation", c.op, "bytes", aborted.written, "error", aborted.err, "requestId", c.RequestID)
		s.mAborted.Inc(c.op)
		c.problem = "response_aborted"
		if c.live {
			panic(http.ErrAbortHandler)
		}
		return
	}
	p := toProblem(err, c.R.URL.Path, c.RequestID)
	p.TraceID = traceIDOf(c.R)
	p.Runbook = runbookFor(p.Code)
	c.problem = p.Code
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
