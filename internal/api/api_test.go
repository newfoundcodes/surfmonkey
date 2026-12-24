package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// newTestServer builds a server whose engine is not started. Routes that do not
// need a browser can be exercised.
func newTestServer(t *testing.T, mutate func(*config.Config)) *Server {
	t.Helper()
	cfg := config.Default()
	// State that outlives a process goes to a per-test directory, never to
	// the developer's real state directory.
	cfg.DataDir = t.TempDir()
	if mutate != nil {
		mutate(cfg)
	}
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{Config: cfg, Engine: eng, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	shutDownAtEnd(t, srv)
	return srv
}

// shutDownAtEnd shuts srv down when the test ends, before its directories are
// removed: Windows does not remove a database or a log that is still open.
func shutDownAtEnd(t *testing.T, srv *Server) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
}

func do(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) Problem {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		t.Fatalf("expected problem+json, got %q body %s", ct, rec.Body.String())
	}
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("decode problem: %v (%s)", err, rec.Body.String())
	}
	return p
}

func TestOpenAPIDocument(t *testing.T) {
	srv := newTestServer(t, nil)
	h := srv.Handler()
	rec := do(t, h, "GET", "/openapi.json", "", nil)
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	var doc struct {
		OpenAPI string                    `json:"openapi"`
		Paths   map[string]map[string]any `json:"paths"`
		Tags    []map[string]any          `json:"tags"`
		Comps   struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.1.0" {
		t.Fatalf("openapi version %q", doc.OpenAPI)
	}
	ops := 0
	for _, item := range doc.Paths {
		for m := range item {
			if m == "get" || m == "post" || m == "put" || m == "delete" || m == "patch" {
				ops++
			}
		}
	}
	if ops < 150 {
		t.Fatalf("expected a comprehensive API, got %d operations", ops)
	}
	if len(doc.Comps.Schemas) < 100 {
		t.Fatalf("expected many schemas, got %d", len(doc.Comps.Schemas))
	}
	for _, path := range []string{"/api/v1/screenshot", "/api/v1/sessions", "/api/v1/sessions/{sessionId}/pages/{pageId}/click", "/api/v1/jobs/{jobId}", "/health", "/openapi.json"} {
		if _, ok := doc.Paths[path]; !ok {
			t.Errorf("path %s missing from document", path)
		}
	}
	// Every operation must have an id, summary, tags and responses.
	for p, item := range doc.Paths {
		for m, raw := range item {
			op, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			for _, key := range []string{"operationId", "summary", "tags", "responses"} {
				if _, ok := op[key]; !ok {
					t.Errorf("%s %s lacks %s", m, p, key)
				}
			}
		}
	}
	yrec := do(t, h, "GET", "/openapi.yaml", "", nil)
	if yrec.Code != 200 || !strings.HasPrefix(yrec.Body.String(), "openapi: 3.1.0") {
		t.Fatalf("yaml: %d %q", yrec.Code, yrec.Body.String()[:30])
	}
	if st := srv.Spec().Stats(); st.Operations != ops {
		t.Fatalf("stats %d vs counted %d", st.Operations, ops)
	}
}

func TestSystemEndpointsWithoutBrowser(t *testing.T) {
	srv := newTestServer(t, nil)
	h := srv.Handler()
	rec := do(t, h, "GET", "/health", "", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("health without browser should be 503, got %d", rec.Code)
	}
	var hr HealthResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &hr)
	if hr.Status != "degraded" || hr.Browser.Healthy {
		t.Fatalf("health %+v", hr)
	}
	if rec := do(t, h, "GET", "/livez", "", nil); rec.Code != 200 {
		t.Fatalf("livez %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/version", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"goVersion"`) {
		t.Fatalf("version %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, "GET", "/", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Surfmonkey") {
		t.Fatalf("root %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/docs", "", nil); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("docs %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/metrics", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "surfmonkey_http_requests_total") {
		t.Fatalf("metrics %d %s", rec.Code, rec.Body.String()[:100])
	}
	if rec := do(t, h, "GET", "/api/v1/capabilities", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"actions"`) {
		t.Fatalf("capabilities %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/v1/limits", "", nil); rec.Code != 200 {
		t.Fatalf("limits %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/v1/routes", "", nil); rec.Code != 200 {
		t.Fatalf("routes %d", rec.Code)
	}
	if rec := do(t, h, "HEAD", "/health", "", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("HEAD should be served for GET routes, got %d", rec.Code)
	}
	rec = do(t, h, "GET", "/nope", "", nil)
	if rec.Code != 404 {
		t.Fatalf("unknown route %d", rec.Code)
	}
	if id := rec.Header().Get("X-Request-ID"); id == "" {
		t.Fatal("request id header missing")
	}
	rec = do(t, h, "GET", "/health", "", map[string]string{"X-Request-ID": "my-trace-id"})
	if rec.Header().Get("X-Request-ID") != "my-trace-id" {
		t.Fatal("request id should be echoed")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("secure headers missing")
	}
}

func TestReferenceEndpoints(t *testing.T) {
	h := newTestServer(t, nil).Handler()
	cases := map[string]string{
		"/api/v1/reference/devices":                 `"iPhone 14 Pro"`,
		"/api/v1/reference/devices/iphone-14-pro":   `"width":393`,
		"/api/v1/reference/devices?category=tablet": `"iPad`,
		"/api/v1/reference/network-presets":         `"slow-3g"`,
		"/api/v1/reference/network-presets/slow-3g": `"latencyMs":2000`,
		"/api/v1/reference/keys":                    `"ArrowDown"`,
		"/api/v1/reference/resource-types":          `"Document"`,
		"/api/v1/reference/error-reasons":           `"BlockedByClient"`,
		"/api/v1/reference/paper-formats":           `"A4"`,
		"/api/v1/reference/wait-until":              `"networkidle"`,
		"/api/v1/reference/actions":                 `"click"`,
		"/api/v1/reference/cdp-denied":              `"Browser.close"`,
		"/api/v1/reference/error-codes":             `"url_denied"`,
		"/api/v1/reference/permissions":             `"geolocation"`,
		"/api/v1/jobs/types":                        `"screenshot"`,
	}
	for path, want := range cases {
		rec := do(t, h, "GET", path, "", nil)
		if rec.Code != 200 {
			t.Errorf("%s: status %d %s", path, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: body lacks %s", path, want)
		}
	}
	rec := do(t, h, "GET", "/api/v1/reference/devices/nokia-3310", "", nil)
	if p := decodeProblem(t, rec); p.Status != 404 || p.Code != "not_found" {
		t.Fatalf("unknown device %+v", p)
	}
}

func TestAuthentication(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) {
		c.Security.APIKeys = []string{"user-key-12345"}
		c.Security.AdminKeys = []string{"admin-key-12345"}
		c.Security.AllowQueryKey = true
	})
	h := srv.Handler()
	// Public routes stay open.
	if rec := do(t, h, "GET", "/livez", "", nil); rec.Code != 200 {
		t.Fatalf("livez should be public: %d", rec.Code)
	}
	rec := do(t, h, "GET", "/api/v1/ping", "", nil)
	if p := decodeProblem(t, rec); p.Status != 401 || p.Code != "unauthorized" {
		t.Fatalf("missing key %+v", p)
	}
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatal("WWW-Authenticate missing")
	}
	rec = do(t, h, "GET", "/api/v1/ping", "", map[string]string{"X-API-Key": "wrong-key-12345"})
	if p := decodeProblem(t, rec); p.Status != 401 {
		t.Fatalf("wrong key %+v", p)
	}
	for _, hdr := range []map[string]string{{"X-API-Key": "user-key-12345"}, {"Authorization": "Bearer user-key-12345"}, {"Authorization": "bearer admin-key-12345"}} {
		if rec := do(t, h, "GET", "/api/v1/ping", "", hdr); rec.Code != 200 {
			t.Fatalf("valid key rejected %v: %d %s", hdr, rec.Code, rec.Body.String())
		}
	}
	if rec := do(t, h, "GET", "/api/v1/ping?api_key=user-key-12345", "", nil); rec.Code != 200 {
		t.Fatalf("query key rejected: %d", rec.Code)
	}
	// Admin endpoints need the admin key.
	rec = do(t, h, "GET", "/api/v1/admin/config", "", map[string]string{"X-API-Key": "user-key-12345"})
	if p := decodeProblem(t, rec); p.Status != 403 {
		t.Fatalf("user key on admin route %+v", p)
	}
	rec = do(t, h, "GET", "/api/v1/admin/config", "", map[string]string{"X-API-Key": "admin-key-12345"})
	if rec.Code != 200 {
		t.Fatalf("admin key rejected: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "admin-key-12345") || strings.Contains(rec.Body.String(), "user-key-12345") {
		t.Fatal("admin config leaks keys")
	}
}

func TestAdminWithoutKeysOnlyLoopback(t *testing.T) {
	h := newTestServer(t, nil).Handler()
	req := httptest.NewRequest("GET", "/api/v1/admin/config", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("loopback admin should be allowed: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest("GET", "/api/v1/admin/config", nil)
	req.RemoteAddr = "10.0.0.9:1234"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("remote admin without keys should be refused: %d", rec.Code)
	}
}

func TestRateLimit(t *testing.T) {
	h := newTestServer(t, func(c *config.Config) {
		c.Security.RateLimit.Enabled = true
		c.Security.RateLimit.RequestsPerSecond = 1
		c.Security.RateLimit.Burst = 2
	}).Handler()
	codes := []int{}
	for i := 0; i < 4; i++ {
		rec := do(t, h, "GET", "/api/v1/ping", "", nil)
		codes = append(codes, rec.Code)
		if rec.Code == 429 {
			if rec.Header().Get("Retry-After") == "" {
				t.Fatal("Retry-After missing")
			}
			if p := decodeProblem(t, rec); p.Code != "rate_limited" {
				t.Fatalf("problem %+v", p)
			}
		}
	}
	if codes[0] != 200 || codes[1] != 200 || codes[2] != 429 {
		t.Fatalf("unexpected status sequence %v", codes)
	}
	// Public routes are not rate limited.
	for i := 0; i < 5; i++ {
		if rec := do(t, h, "GET", "/livez", "", nil); rec.Code != 200 {
			t.Fatal("public route should not be rate limited")
		}
	}
}

func TestCORS(t *testing.T) {
	h := newTestServer(t, func(c *config.Config) {
		c.Server.CORS.Enabled = true
		c.Server.CORS.AllowedOrigins = []string{"https://app.example.com"}
	}).Handler()
	req := httptest.NewRequest("OPTIONS", "/api/v1/ping", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" || rec.Header().Get("Access-Control-Allow-Methods") == "" {
		t.Fatalf("preflight %d %v", rec.Code, rec.Header())
	}
	if rec.Header().Get("Access-Control-Allow-Private-Network") != "" {
		t.Fatalf("private network access granted without being asked: %v", rec.Header())
	}
	req = httptest.NewRequest("OPTIONS", "/api/v1/ping", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Private-Network", "true")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Private-Network") != "true" {
		t.Fatalf("private network preflight of an allowed origin %d %v", rec.Code, rec.Header())
	}
	req = httptest.NewRequest("OPTIONS", "/api/v1/ping", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Private-Network", "true")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 || rec.Header().Get("Access-Control-Allow-Private-Network") != "" {
		t.Fatalf("disallowed origin preflight %d %v", rec.Code, rec.Header())
	}
	rec = do(t, h, "GET", "/api/v1/ping", "", map[string]string{"Origin": "https://app.example.com"})
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" || !strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), "X-Request-ID") {
		t.Fatalf("cors headers on real request %v", rec.Header())
	}
}

func TestRequestValidation(t *testing.T) {
	h := newTestServer(t, nil).Handler()
	cases := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"malformed json", "POST", "/api/v1/screenshot", `{"url":`, 400, "invalid_argument"},
		{"unknown field", "POST", "/api/v1/screenshot", `{"url":"https://example.com","nope":1}`, 400, "invalid_argument"},
		{"wrong type", "POST", "/api/v1/screenshot", `{"url":123}`, 400, "invalid_argument"},
		{"empty body", "POST", "/api/v1/screenshot", ``, 400, "invalid_argument"},
		{"missing url", "POST", "/api/v1/screenshot", `{}`, 400, "invalid_argument"},
		{"bad wait", "POST", "/api/v1/screenshot", `{"url":"https://example.com","waitUntil":"someday"}`, 400, "invalid_argument"},
		{"denied url", "POST", "/api/v1/screenshot", `{"url":"file:///etc/passwd"}`, 403, "url_denied"},
		{"too many actions", "POST", "/api/v1/screenshot", `{"url":"https://example.com","actions":[` + strings.TrimSuffix(strings.Repeat(`{"type":"sleep","ms":1},`, 201), ",") + `]}`, 400, "invalid_argument"},
		{"unknown session", "GET", "/api/v1/sessions/ses_nope", ``, 404, "not_found"},
		{"unknown job", "GET", "/api/v1/jobs/job_nope", ``, 404, "not_found"},
		{"bad job type", "POST", "/api/v1/jobs", `{"type":"nope","request":{}}`, 400, "invalid_argument"},
		{"batch empty", "POST", "/api/v1/batch", `{"operations":[]}`, 400, "invalid_argument"},
		{"batch unknown op", "POST", "/api/v1/batch", `{"operations":[{"type":"nope","request":{}}]}`, 400, "invalid_argument"},
		{"automate no steps", "POST", "/api/v1/automate", `{"url":"https://example.com"}`, 400, "invalid_argument"},
		{"compare incomplete", "POST", "/api/v1/compare", `{"before":{"url":"https://example.com"}}`, 400, "invalid_argument"},
		{"wrong content type", "POST", "/api/v1/screenshot", `url=1`, 400, "invalid_argument"},
		{"query bad int", "GET", "/api/v1/screenshot?url=https://example.com&quality=abc", ``, 400, "invalid_argument"},
		{"query unknown", "GET", "/api/v1/screenshot?url=https://example.com&bogus=1", ``, 400, "invalid_argument"},
	}
	for _, c := range cases {
		rec := do(t, h, c.method, c.path, c.body, nil)
		if rec.Code != c.status {
			t.Errorf("%s: status %d want %d (%s)", c.name, rec.Code, c.status, rec.Body.String())
			continue
		}
		p := decodeProblem(t, rec)
		if p.Code != c.code {
			t.Errorf("%s: code %q want %q", c.name, p.Code, c.code)
		}
		if p.Type == "" || p.Title == "" || p.Instance == "" || p.RequestID == "" {
			t.Errorf("%s: incomplete problem %+v", c.name, p)
		}
	}
}

func TestUnsupportedMediaType(t *testing.T) {
	h := newTestServer(t, nil).Handler()
	req := httptest.NewRequest("POST", "/api/v1/screenshot", strings.NewReader("<xml/>"))
	req.Header.Set("Content-Type", "application/xml")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 415 {
		t.Fatalf("expected 415, got %d", rec.Code)
	}
}

func TestBodyLimit(t *testing.T) {
	h := newTestServer(t, func(c *config.Config) { c.Server.MaxBodyBytes = 64 }).Handler()
	rec := do(t, h, "POST", "/api/v1/screenshot", `{"url":"https://example.com","html":"`+strings.Repeat("x", 200)+`"}`, nil)
	if rec.Code != 413 {
		t.Fatalf("expected 413, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestDisabledFeatures(t *testing.T) {
	h := newTestServer(t, func(c *config.Config) {
		c.Security.DisableEvaluate = true
		c.Security.DisableRawCDP = true
		c.Security.DisableAdminAPI = true
		c.Jobs.Enabled = false
	}).Handler()
	rec := do(t, h, "POST", "/api/v1/evaluate", `{"url":"https://example.com","expression":"1"}`, nil)
	if p := decodeProblem(t, rec); p.Status != 501 || p.Code != "evaluate_disabled" {
		t.Fatalf("evaluate should be disabled: %+v", p)
	}
	// Every other entry point for client supplied JavaScript is closed too.
	for _, body := range []string{
		`{"url":"https://example.com","waitForFunction":"true"}`,
		`{"url":"https://example.com","injectScripts":["1"]}`,
	} {
		rec := do(t, h, "POST", "/api/v1/text", body, nil)
		if p := decodeProblem(t, rec); p.Status != 501 || p.Code != "evaluate_disabled" {
			t.Fatalf("%s should be rejected: %+v", body, p)
		}
	}
	rec = do(t, h, "POST", "/api/v1/sessions", `{"emulation":{"injectScripts":["1"]}}`, nil)
	if p := decodeProblem(t, rec); p.Status != 501 || p.Code != "evaluate_disabled" {
		t.Fatalf("session inject scripts should be rejected: %+v", p)
	}
	if rec := do(t, h, "GET", "/api/v1/admin/config", "", nil); rec.Code != 404 {
		t.Fatalf("admin routes should not exist: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/api/v1/jobs", `{"type":"screenshot","request":{}}`, nil); rec.Code != 404 {
		t.Fatalf("jobs routes should not exist: %d", rec.Code)
	}
	if rec := do(t, h, "POST", "/api/v1/sessions/x/pages/y/cdp", `{"method":"Page.enable"}`, nil); rec.Code != 404 {
		t.Fatalf("cdp route should not exist: %d", rec.Code)
	}
	rec = do(t, h, "GET", "/api/v1/capabilities", "", nil)
	var caps Capabilities
	_ = json.Unmarshal(rec.Body.Bytes(), &caps)
	if caps.Evaluate || caps.RawCDP || caps.Admin || caps.Jobs {
		t.Fatalf("capabilities should reflect disabled features: %+v", caps)
	}
}

func TestDecodeQuery(t *testing.T) {
	var req ScreenshotRequest
	q, _ := url.ParseQuery("url=https://example.com&fullPage=true&quality=80&viewport.width=800&viewport.height=600&device=iPhone+14+Pro&extraHeaders.X-Debug=1&hideSelectors=.a,.b&format=webp&timeout=5000&blockResourceTypes=image,font")
	if err := decodeQuery(q, &req); err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://example.com" || !req.FullPage || req.Quality != 80 || req.Format != "webp" {
		t.Fatalf("flat fields %+v", req.ScreenshotOptions)
	}
	if req.Viewport == nil || req.Viewport.Width != 800 || req.Viewport.Height != 600 {
		t.Fatalf("nested pointer %+v", req.Viewport)
	}
	if req.Device != "iPhone 14 Pro" || req.ExtraHeaders["X-Debug"] != "1" || len(req.HideSelectors) != 2 || req.Timeout != 5000 || len(req.BlockResourceTypes) != 2 {
		t.Fatalf("decoded %+v", req)
	}
	q, _ = url.ParseQuery("url=x&viewport=1")
	if err := decodeQuery(q, &req); err == nil {
		t.Fatal("assigning a scalar to an object must fail")
	}
	q, _ = url.ParseQuery("fullPage=maybe")
	if err := decodeQuery(q, &req); err == nil {
		t.Fatal("bad bool must fail")
	}
	q, _ = url.ParseQuery("fullPage")
	var r2 ScreenshotRequest
	if err := decodeQuery(q, &r2); err != nil || !r2.FullPage {
		t.Fatalf("bare flag should mean true: %v %v", err, r2.FullPage)
	}
}

func TestProblemMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{BadRequest("x"), 400, "invalid_argument"},
		{NotFound("x"), 404, "not_found"},
		{browser.NewError(browser.CodeTimeout, "t"), 504, browser.CodeTimeout},
		{browser.NewError(browser.CodeNavigationFailed, "n"), 502, browser.CodeNavigationFailed},
		{browser.NewError(browser.CodeJSException, "j"), 422, browser.CodeJSException},
		{browser.NewError(browser.CodeLimitExceeded, "l"), 429, browser.CodeLimitExceeded},
		{browser.NewError(browser.CodeSessionClosed, "s"), 409, browser.CodeSessionClosed},
		{browser.NewError(browser.CodeBrowserUnavailable, "b"), 503, browser.CodeBrowserUnavailable},
		{io.ErrUnexpectedEOF, 400, "invalid_argument"},
		{&http.MaxBytesError{Limit: 10}, 413, "payload_too_large"},
	}
	for _, c := range cases {
		p := toProblem(c.err, "/x", "rid")
		if p.Status != c.status || p.Code != c.code {
			t.Errorf("%v: got %d %s want %d %s", c.err, p.Status, p.Code, c.status, c.code)
		}
		if p.Instance != "/x" || p.RequestID != "rid" || !strings.HasPrefix(p.Type, problemTypeBase) {
			t.Errorf("incomplete problem %+v", p)
		}
	}
}

func TestStepUnmarshal(t *testing.T) {
	var steps []Step
	if err := json.Unmarshal([]byte(`[{"type":"click","selector":"#a","name":"first","optional":true,"timeout":500},{"type":"sleep","ms":10}]`), &steps); err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 || steps[0].Type != "click" || steps[0].Name != "first" || !steps[0].Optional || steps[0].Timeout != 500 {
		t.Fatalf("steps %+v", steps)
	}
	o, err := decodeStep[browser.ClickOptions](steps[0].Params)
	if err != nil || o.Selector != "#a" {
		t.Fatalf("decode params: %v %+v", err, o)
	}
	if _, err := decodeStep[browser.ClickOptions](json.RawMessage(`{"type":"click","bogus":1}`)); err == nil {
		t.Fatal("unknown step field must fail")
	}
	b, _ := json.Marshal(steps[1])
	if string(b) != `{"type":"sleep","ms":10}` {
		t.Fatalf("marshal should keep params: %s", b)
	}
}

func TestActionCatalogueMatchesStepDefs(t *testing.T) {
	srv := newTestServer(t, nil)
	cat := srv.actionCatalogue()
	defs := srv.stepDefs()
	if len(cat) != len(defs) {
		t.Fatalf("catalogue %d defs %d", len(cat), len(defs))
	}
	schemas := srv.Spec().Components.Schemas
	for _, a := range cat {
		if a.Params == "" {
			continue
		}
		if _, ok := schemas.Get(a.Params); !ok {
			t.Errorf("step %s references unknown schema %s", a.Type, a.Params)
		}
	}
}

func TestClientIPTrustedProxies(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.Server.TrustedProxies = []string{"10.0.0.0/8"} })
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.1.1.1:5555"
	req.Header.Set("X-Forwarded-For", "203.0.113.5, 10.2.2.2")
	if ip := srv.clientIP(req); ip != "203.0.113.5" {
		t.Fatalf("forwarded ip %q", ip)
	}
	req.RemoteAddr = "198.51.100.7:5555"
	if ip := srv.clientIP(req); ip != "198.51.100.7" {
		t.Fatalf("untrusted proxy must not be honoured: %q", ip)
	}
}

func TestFairSlotQueue(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) {
		c.Security.MaxConcurrentRequests = 1
		c.Security.MaxConcurrentPerClient = 1
		c.Security.QueueTimeout = config.Duration(50 * time.Millisecond)
	})
	ctx := context.Background()
	release, err := srv.acquireSlot(ctx, "key:a")
	if err != nil {
		t.Fatal(err)
	}
	// The same client is capped and told so with a 429.
	_, err = srv.acquireSlot(ctx, "key:a")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTooManyRequests || apiErr.Code != "too_many_concurrent" {
		t.Fatalf("expected too_many_concurrent, got %v", err)
	}
	// Another client waits for the single slot and gets a 503 when it times out.
	_, err = srv.acquireSlot(ctx, "key:b")
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for a busy pool, got %v", err)
	}
	release()
	rel2, err := srv.acquireSlot(ctx, "key:b")
	if err != nil {
		t.Fatalf("slot should be free: %v", err)
	}
	rel2()
	h := srv.health()
	if h.Slots.Total != 1 || h.Slots.Used != 0 || h.Slots.Waiting != 0 {
		t.Fatalf("unexpected slot health %+v", h.Slots)
	}
}

func TestRedisRateLimitConfig(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Security.RateLimit.Enabled = true
	cfg.Security.RateLimit.Redis.Enabled = true
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "redis.address") {
		t.Fatalf("expected a validation error for the missing address, got %v", err)
	}
	cfg.Security.RateLimit.Redis.Address = "redis://:secret@localhost:1/0"
	cfg.Security.RateLimit.Redis.Password = "secret"
	red := cfg.Redacted()
	if strings.Contains(red.Security.RateLimit.Redis.Address, "secret") || red.Security.RateLimit.Redis.Password != "****" {
		t.Fatalf("redis credentials leaked: %+v", red.Security.RateLimit.Redis)
	}
	if _, err := New(Options{Config: cfg, Engine: mustEngine(t, cfg), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
		t.Fatal("an unreachable redis must fail server construction")
	}
}

func mustEngine(t *testing.T, cfg *config.Config) *browser.Engine {
	t.Helper()
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return eng
}
