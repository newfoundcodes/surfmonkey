package api

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// HealthResponse is returned by the health endpoints.
type HealthResponse struct {
	Status        string            `json:"status" doc:"ok or degraded." example:"ok"`
	Node          string            `json:"node,omitempty" doc:"Instance name (server.nodeName)."`
	Version       string            `json:"version" doc:"Server version."`
	UptimeSeconds float64           `json:"uptimeSeconds" doc:"Seconds since start."`
	Browser       BrowserHealth     `json:"browser" doc:"Browser pool state."`
	Sessions      int               `json:"sessions" doc:"Live sessions."`
	Slots         SlotHealth        `json:"slots" doc:"Browser slot usage."`
	Checks        map[string]string `json:"checks" doc:"Individual check results."`
	Time          time.Time         `json:"time" doc:"Server time."`
}

// BrowserHealth summarises the pool.
type BrowserHealth struct {
	Healthy   bool             `json:"healthy" doc:"At least one browser process answers."`
	Instances int              `json:"instances" doc:"Configured processes."`
	Alive     int              `json:"alive" doc:"Processes alive."`
	Product   string           `json:"product,omitempty" doc:"Browser product string."`
	Protocol  string           `json:"protocolVersion,omitempty" doc:"DevTools protocol version."`
	Source    string           `json:"source,omitempty" doc:"bundled when the browser embedded in the Surfmonkey binary runs, system for a separately installed browser." example:"bundled"`
	Sandbox   bool             `json:"sandbox" doc:"The Chromium sandbox is active."`
	OpenPages int64            `json:"openPages" doc:"Open pages."`
	Embedded  *EmbeddedSummary `json:"embedded,omitempty" doc:"Summary of the embedded browser when source is bundled."`
}

// EmbeddedSummary is the short description of the embedded browser build
// carried by health responses (the full manifest is in /api/v1/system/info).
type EmbeddedSummary struct {
	Name     string `json:"name" doc:"Browser build name." example:"chrome-headless-shell"`
	Version  string `json:"version" doc:"Chromium version." example:"158.0.8127.36"`
	Platform string `json:"platform" doc:"Chrome for Testing platform of the embedded build." example:"linux64"`
	Emulated bool   `json:"emulated,omitempty" doc:"The build runs through CPU emulation on this architecture (Windows on Arm)."`
}

// SlotHealth reports browser slot usage.
type SlotHealth struct {
	Used    int `json:"used" doc:"Slots in use."`
	Total   int `json:"total" doc:"Total slots."`
	Waiting int `json:"waiting" doc:"Requests queued for a slot."`
}

// SystemInfo describes the running server.
type SystemInfo struct {
	Version    version.Info           `json:"version" doc:"Build information."`
	StartedAt  time.Time              `json:"startedAt" doc:"Start time."`
	Uptime     string                 `json:"uptime" doc:"Human readable uptime."`
	Hostname   string                 `json:"hostname,omitempty" doc:"Server host name."`
	GoRoutines int                    `json:"goroutines" doc:"Active goroutines."`
	Memory     MemoryInfo             `json:"memory" doc:"Go runtime memory."`
	Browser    BrowserHealth          `json:"browser" doc:"Browser pool state."`
	Executable string                 `json:"browserExecutable,omitempty" doc:"Resolved browser binary."`
	Runtime    browser.RuntimeInfo    `json:"browserRuntime" doc:"Where the browser executable comes from (embedded or system), sandbox state and embedded build details."`
	Instances  []browser.InstanceInfo `json:"instances" doc:"Browser processes."`
	Auth       bool                   `json:"authRequired" doc:"API keys are required."`
	Operations int                    `json:"operations" doc:"Number of API operations."`
	Features   Capabilities           `json:"capabilities" doc:"Enabled features."`
}

// MemoryInfo is a subset of runtime.MemStats.
type MemoryInfo struct {
	AllocBytes  uint64 `json:"allocBytes" doc:"Live heap bytes."`
	SysBytes    uint64 `json:"sysBytes" doc:"Bytes obtained from the OS."`
	NumGC       uint32 `json:"numGc" doc:"Completed GC cycles."`
	HeapObjects uint64 `json:"heapObjects" doc:"Live heap objects."`
}

// AuthCapability describes the authentication model.
type AuthCapability struct {
	Required    bool     `json:"required" doc:"Requests need an API key."`
	Scopes      []string `json:"scopes" doc:"Scopes a key may hold."`
	Tokens      bool     `json:"tokens" doc:"POST /api/v1/auth/tokens mints short-lived tokens for URLs."`
	TokenMaxTTL string   `json:"tokenMaxTtl,omitempty" doc:"Longest token lifetime."`
	QueryKeys   bool     `json:"queryKeys" doc:"Long-lived keys are accepted as ?api_key= (deprecated); tokens are always accepted as ?token=."`
	Header      string   `json:"header" doc:"Header carrying the key."`
	MutualTLS   string   `json:"mutualTls,omitempty" doc:"Client certificates: require or optional when server.tls.clientCAs is set."`
}

// QuotaCapability advertises the operation quotas in force.
type QuotaCapability struct {
	Store   string `json:"store" doc:"Counter backend (memory, redis)."`
	Daily   int64  `json:"daily,omitempty" doc:"Default operations per UTC day (0 = unlimited)."`
	Monthly int64  `json:"monthly,omitempty" doc:"Default operations per calendar month (0 = unlimited)."`
}

// Capabilities lists optional features.
type Capabilities struct {
	Jobs            bool                  `json:"jobs" doc:"Asynchronous jobs API."`
	Evaluate        bool                  `json:"evaluate" doc:"Client supplied JavaScript."`
	RawCDP          bool                  `json:"rawCdp" doc:"Raw DevTools protocol passthrough."`
	Admin           bool                  `json:"admin" doc:"Admin endpoints."`
	Metrics         bool                  `json:"metrics" doc:"Prometheus metrics."`
	Docs            bool                  `json:"docs" doc:"Interactive documentation."`
	SSE             bool                  `json:"events" doc:"Server-Sent Events."`
	FileURLs        bool                  `json:"fileUrls" doc:"file:// navigation."`
	DataURLs        bool                  `json:"dataUrls" doc:"data: navigation."`
	PrivateNetworks bool                  `json:"privateNetworks" doc:"Navigation to private networks."`
	Formats         []string              `json:"imageFormats" doc:"Screenshot formats."`
	WaitUntil       []string              `json:"waitUntil" doc:"Supported navigation wait strategies."`
	Actions         []string              `json:"actions" doc:"Supported automation step types."`
	JobTypes        []string              `json:"jobTypes" doc:"Supported job types."`
	APIVersion      int                   `json:"apiVersion" doc:"Major API version served under /api/v1."`
	Browser         BrowserCapabilities   `json:"browser" doc:"What the running browser build supports."`
	Transport       TransportCapabilities `json:"transport" doc:"Transport level features."`
	SelectorEngines []string              `json:"selectorEngines" doc:"Selector engine prefixes accepted wherever a selector is expected."`
	ElementStates   []string              `json:"elementStates" doc:"States accepted by waits (state) and clicks (waitFor)."`
	Features        []string              `json:"features" doc:"Feature flags clients can test for by name."`
	ResultStore     string                `json:"resultStore,omitempty" doc:"Backend holding job results (memory, dir, s3)."`
	JobStore        string                `json:"jobStore,omitempty" doc:"Backend persisting job records between restarts (memory, sqlite)."`
	Quotas          *QuotaCapability      `json:"quotas,omitempty" doc:"Operation quotas when security.quotas is enabled."`
	Node            string                `json:"node" doc:"Instance name (server.nodeName), also sent as the Surfmonkey-Node header on every response."`
	Auth            *AuthCapability       `json:"auth,omitempty" doc:"How callers authenticate: scopes, tokens and whether keys are accepted in URLs."`
	AffinityCookie  string                `json:"affinityCookie,omitempty" doc:"Name of the session affinity cookie when server.affinity.cookie is set."`
}

// BrowserCapabilities reports features detected from the browser build.
type BrowserCapabilities struct {
	Product        string `json:"product" doc:"Browser product string."`
	Source         string `json:"source" doc:"embedded or system."`
	Flavor         string `json:"flavor,omitempty" doc:"Embedded flavour (chrome-headless-shell or chrome)."`
	Headless       bool   `json:"headless" doc:"Running without a window."`
	Hardened       bool   `json:"hardened" doc:"The hardening profile is on (browser.hardened): device and advertising web APIs are unavailable to pages and the browser starts no traffic of its own."`
	Recording      *bool  `json:"recording,omitempty" doc:"Page.startScreenRecording works (probed on first request; null until known)."`
	Screencast     bool   `json:"screencast" doc:"Live frame streaming."`
	TaggedPDF      bool   `json:"taggedPdf" doc:"Tagged (accessible) PDF generation."`
	WebGPU         bool   `json:"webgpu" doc:"WebGPU available to pages (full Chrome flavour or system browser with GPU)."`
	Extensions     bool   `json:"extensions" doc:"Extension support (full Chrome flavour only)."`
	ProxyAuth      bool   `json:"proxyAuthentication" doc:"Per-session proxy credentials."`
	Popups         bool   `json:"popups" doc:"Popups are adopted as session pages."`
	Clipboard      bool   `json:"clipboard" doc:"Clipboard read/write."`
	Coverage       bool   `json:"coverage" doc:"JavaScript and CSS coverage."`
	HeapSnapshots  bool   `json:"heapSnapshots" doc:"V8 heap snapshots."`
	StorageState   bool   `json:"storageState" doc:"Storage state export/import."`
	Frames         bool   `json:"frames" doc:"Frame scoped operations (frameId / frameSelector)."`
	WebSocketTrace bool   `json:"webSocketCapture" doc:"WebSocket frame capture."`
}

// TransportCapabilities reports HTTP level features.
type TransportCapabilities struct {
	Compression     []string `json:"compression" doc:"Content encodings offered (empty when disabled)."`
	ResponseFormats []string `json:"responseFormats" doc:"Response encodings negotiable with Accept or ?response=."`
	WebSocket       bool     `json:"webSocket" doc:"Session WebSocket channel."`
	SSE             bool     `json:"sse" doc:"Server-Sent Events."`
	IdempotencyKeys bool     `json:"idempotencyKeys" doc:"Idempotency-Key replay protection."`
	ETags           bool     `json:"etags" doc:"Conditional GET with ETag / If-None-Match."`
	Pagination      string   `json:"pagination" doc:"Pagination style of list endpoints."`
	SignedWebhooks  bool     `json:"signedWebhooks" doc:"Job callbacks carry Surfmonkey-Signature headers (a secret is configured)."`
	Projection      bool     `json:"fieldsProjection" doc:"fields= query parameter on JSON responses."`
}

// StatsResponse bundles runtime counters.
type StatsResponse struct {
	Engine   browser.StatsSnapshot `json:"engine" doc:"Browser engine counters."`
	Sessions int                   `json:"sessions" doc:"Live sessions."`
	Slots    SlotHealth            `json:"slots" doc:"Browser slot usage."`
	Jobs     *jobs.Stats           `json:"jobs,omitempty" doc:"Job queue counters."`
	Uptime   float64               `json:"uptimeSeconds" doc:"Seconds since start."`
}

// LimitsResponse exposes the configured limits.
type LimitsResponse struct {
	Limits                config.LimitsConfig    `json:"limits" doc:"Operation limits."`
	RequestTimeoutMs      int64                  `json:"requestTimeoutMs" doc:"Default operation timeout."`
	MaxBodyBytes          int64                  `json:"maxBodyBytes" doc:"Maximum request body."`
	MaxSessions           int                    `json:"maxSessions" doc:"Maximum sessions."`
	MaxPagesPerSession    int                    `json:"maxPagesPerSession" doc:"Maximum pages per session."`
	DefaultSessionTTLMs   int64                  `json:"defaultSessionTtlMs" doc:"Default session TTL."`
	MaxSessionTTLMs       int64                  `json:"maxSessionTtlMs" doc:"Maximum session TTL."`
	MaxConcurrentRequests int                    `json:"maxConcurrentRequests" doc:"Browser slots."`
	RateLimit             config.RateLimitConfig `json:"rateLimit" doc:"Rate limit settings."`
}

// RootResponse is served at /.
type RootResponse struct {
	Name    string            `json:"name" doc:"Product name."`
	Version string            `json:"version" doc:"Version."`
	Tagline string            `json:"tagline" doc:"Description."`
	Links   map[string]string `json:"links" doc:"Useful URLs."`
}

func (s *Server) registerSystemRoutes(r *Router) {
	r.Handle("GET", "/", s.handleRoot, openapi.Op{ID: "root", Summary: "Service descriptor", Description: "Returns the service name, version and links to the documentation and OpenAPI document.", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "Service descriptor.", Body: RootResponse{}}}})
	health := openapi.Op{ID: "health", Summary: "Health check", Description: "Reports whether the browser pool is healthy. Returns 503 when no browser process answers.", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "Healthy.", Body: HealthResponse{}}, {Status: 503, Description: "Degraded; no browser available.", Body: HealthResponse{}}}}
	r.Handle("GET", "/health", s.handleHealth, health)
	hz := health
	hz.ID = "healthz"
	hz.Summary = "Health check (Kubernetes style)"
	r.Handle("GET", "/healthz", s.handleHealth, hz)
	r.Handle("GET", "/readyz", s.handleReady, openapi.Op{ID: "readyz", Summary: "Readiness probe", Description: "Succeeds once at least one browser process is ready to accept work. Returns 503 while the instance is draining (checks.drain names the reason) so load balancers and Kubernetes stop routing new traffic here; /health and /livez keep succeeding during a drain.", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "Ready.", Body: HealthResponse{}}, {Status: 503, Description: "Not ready or draining.", Body: HealthResponse{}}}})
	r.Handle("GET", "/livez", s.handleLive, openapi.Op{ID: "livez", Summary: "Liveness probe", Description: "Always succeeds while the process is running.", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "Alive.", Body: OKResult{}}}})
	r.Handle("GET", "/version", s.handleVersion, openapi.Op{ID: "version", Summary: "Build information", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "Build information.", Body: version.Info{}}}})
	r.Handle("GET", "/api/v1/ping", func(c *Ctx) error { return c.OK(map[string]any{"pong": true, "time": time.Now().UTC()}) }, openapi.Op{ID: "ping", Summary: "Ping", Description: "Cheap authenticated round trip, useful to validate an API key.", Tags: []string{"System"}, Responses: []openapi.Resp{{Status: 200, Description: "Pong."}}})
	r.Handle("GET", "/api/v1/system/info", s.handleSystemInfo, openapi.Op{ID: "systemInfo", Summary: "System information", Description: "Runtime, memory, browser processes and enabled capabilities.", Tags: []string{"System"}, Responses: []openapi.Resp{{Status: 200, Description: "System information.", Body: SystemInfo{}}}})
	r.Handle("GET", "/api/v1/system/stats", s.handleStats, openapi.Op{ID: "systemStats", Summary: "Runtime statistics", Tags: []string{"System"}, Responses: []openapi.Resp{{Status: 200, Description: "Counters.", Body: StatsResponse{}}}})
	r.Handle("GET", "/api/v1/capabilities", s.handleCapabilities, openapi.Op{ID: "capabilities", Summary: "Enabled capabilities", Description: "Lists optional features and supported values so clients can adapt.", Tags: []string{"System"}, Responses: []openapi.Resp{{Status: 200, Description: "Capabilities.", Body: Capabilities{}}}})
	r.Handle("GET", "/api/v1/limits", s.handleLimits, openapi.Op{ID: "limits", Summary: "Configured limits", Tags: []string{"System"}, Responses: []openapi.Resp{{Status: 200, Description: "Limits.", Body: LimitsResponse{}}}})
	r.Handle("GET", "/api/v1/routes", s.handleRoutes, openapi.Op{ID: "routes", Summary: "List routes", Description: "Lists every registered route with its operation id.", Tags: []string{"System"}, Responses: []openapi.Resp{{Status: 200, Description: "Routes.", Body: []Route{}}}})
	if s.cfg.Docs.OpenAPI {
		r.Handle("GET", "/openapi.json", s.handleOpenAPIJSON, openapi.Op{ID: "openapiJson", Summary: "OpenAPI document (JSON)", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "OpenAPI 3.1 document.", ContentType: "application/json"}}})
		r.Handle("GET", "/asyncapi.json", s.handleAsyncAPI, openapi.Op{ID: "asyncapiJson", Summary: "AsyncAPI document", Description: "AsyncAPI 3.0 description of the event stream, screencast, NDJSON batch stream and the session WebSocket.", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "AsyncAPI 3.0 document.", ContentType: "application/json"}}})
		r.Handle("GET", "/openapi.yaml", s.handleOpenAPIYAML, openapi.Op{ID: "openapiYaml", Summary: "OpenAPI document (YAML)", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "OpenAPI 3.1 document.", ContentType: "application/yaml"}}})
	}
	if s.cfg.Docs.Enabled {
		r.Handle("GET", "/docs", s.handleDocs, openapi.Op{ID: "docs", Summary: "Interactive API reference", Description: "Serves a browser based API explorer rendering /openapi.json.", Tags: []string{"System"}, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "HTML page.", ContentType: "text/html"}}})
	}
	if s.cfg.Metrics.Enabled {
		r.Handle("GET", s.cfg.Metrics.Path, s.handleMetrics, openapi.Op{ID: "metrics", Summary: "Prometheus metrics", Description: "Exposes request, browser, session and job metrics in Prometheus text format.", Tags: []string{"System"}, NoAuth: !s.cfg.Metrics.RequireAuth, Responses: []openapi.Resp{{Status: 200, Description: "Metrics.", ContentType: "text/plain; version=0.0.4"}}})
	}
}

func (s *Server) handleRoot(c *Ctx) error {
	base := s.PublicURL()
	links := map[string]string{"health": base + "/health", "version": base + "/version", "api": base + "/api/v1"}
	if s.cfg.Docs.OpenAPI {
		links["openapi"] = base + "/openapi.json"
		links["asyncapi"] = base + "/asyncapi.json"
		links["actionsSchema"] = base + "/api/v1/reference/actions.schema.json"
	}
	if s.cfg.Docs.Enabled {
		links["docs"] = base + "/docs"
	}
	if s.cfg.Docs.ExternalURL != "" {
		links["documentation"] = s.cfg.Docs.ExternalURL
	}
	return c.OK(RootResponse{Name: "Surfmonkey", Version: version.Version, Tagline: "Headless Chromium as an HTTP API.", Links: links})
}

func (s *Server) health() HealthResponse {
	instances := s.engine.Instances()
	bh := BrowserHealth{Instances: len(instances), Healthy: s.engine.Healthy()}
	for _, i := range instances {
		info := i.Info()
		if info.Healthy {
			bh.Alive++
		}
		bh.OpenPages += info.OpenPages
	}
	v := s.engine.Version()
	bh.Product, bh.Protocol = v.Product, v.ProtocolVersion
	rt := s.engine.Runtime()
	bh.Source, bh.Sandbox = rt.Source, rt.Sandbox
	if rt.Embedded != nil {
		bh.Embedded = &EmbeddedSummary{Name: rt.Embedded.Name, Version: rt.Embedded.Version, Platform: rt.Embedded.Platform, Emulated: rt.Embedded.Emulated}
	}
	checks := map[string]string{"browser": "ok", "sessions": "ok", "slots": "ok"}
	status := "ok"
	if !bh.Healthy {
		checks["browser"] = "no healthy browser process"
		status = "degraded"
	} else if bh.Alive < bh.Instances {
		checks["browser"] = fmt.Sprintf("%d of %d processes alive", bh.Alive, bh.Instances)
		status = "degraded"
	}
	if n := s.engine.Sessions.Count(); n >= s.cfg.Sessions.Max {
		checks["sessions"] = "session limit reached"
		status = "degraded"
	}
	if s.slots.InUse() >= s.slots.Capacity() {
		checks["slots"] = "all browser slots busy"
	}
	if s.guard != nil && !s.guard.OK() {
		checks["resources"] = strings.Join(s.guard.Reasons(), "; ")
		status = "degraded"
	}
	if ds := s.drainStatus(); ds.Draining {
		msg := "draining"
		if ds.Reason != "" {
			msg += ": " + ds.Reason
		}
		if ds.RemainingSeconds > 0 {
			msg += fmt.Sprintf(" (%.0fs of grace left)", ds.RemainingSeconds)
		}
		checks["drain"] = msg
		status = "draining"
	}
	return HealthResponse{Status: status, Node: s.node, Version: version.Version, UptimeSeconds: time.Since(s.started).Seconds(), Browser: bh, Sessions: s.engine.Sessions.Count(), Slots: SlotHealth{Used: s.slots.InUse(), Total: s.slots.Capacity(), Waiting: s.slots.Waiting()}, Checks: checks, Time: time.Now().UTC()}
}

func (s *Server) handleHealth(c *Ctx) error {
	h := s.health()
	if !h.Browser.Healthy {
		return c.JSON(http.StatusServiceUnavailable, h)
	}
	return c.OK(h)
}

// handleReady is the readiness probe: health plus "willing to take new work".
func (s *Server) handleReady(c *Ctx) error {
	h := s.health()
	if !h.Browser.Healthy || s.Draining() || !s.resourcesOK() {
		return c.JSON(http.StatusServiceUnavailable, h)
	}
	return c.OK(h)
}

func (s *Server) handleLive(c *Ctx) error { return c.OK(OKResult{OK: true}) }

func (s *Server) handleVersion(c *Ctx) error { return c.OK(version.Get()) }

func (s *Server) capabilities() Capabilities {
	caps := Capabilities{
		Jobs: s.jobs != nil, Evaluate: !s.cfg.Security.DisableEvaluate, RawCDP: !s.cfg.Security.DisableRawCDP, Admin: !s.cfg.Security.DisableAdminAPI,
		Metrics: s.cfg.Metrics.Enabled, Docs: s.cfg.Docs.Enabled, SSE: true,
		FileURLs: s.cfg.Security.URLPolicy.AllowFileURLs, DataURLs: s.cfg.Security.URLPolicy.AllowDataURLs, PrivateNetworks: !s.cfg.Security.URLPolicy.BlockPrivateNetworks,
		Formats: []string{"png", "jpeg", "webp"}, WaitUntil: []string{"load", "domcontentloaded", "networkidle", "networkalmostidle", "commit", "none"},
		Actions:         s.stepTypes(),
		APIVersion:      1,
		SelectorEngines: []string{"css", "xpath", "text", "role", "testid", "aria", "label", "id", "name", "placeholder", "alt", "title", "nth", "visible"},
		ElementStates:   []string{"attached", "visible", "hidden", "detached", "enabled", "disabled", "selected", "checked", "unchecked"},
	}
	if s.jobs != nil {
		caps.JobTypes = s.jobs.Types()
		caps.ResultStore = s.jobs.ResultStoreName()
		caps.JobStore = s.jobs.StoreName()
	}
	caps.Node = s.node
	caps.AffinityCookie = s.cfg.Server.Affinity.Cookie
	caps.Auth = &AuthCapability{Required: s.authRequired(), Scopes: keys.AllScopes, Tokens: s.cfg.Security.Tokens.Enabled, QueryKeys: s.cfg.Security.AllowQueryKey, Header: s.cfg.Security.APIKeyHeader}
	if s.cfg.Security.Tokens.Enabled {
		caps.Auth.TokenMaxTTL = s.cfg.Security.Tokens.MaxTTL.Std().String()
	}
	if len(s.cfg.Server.TLS.ClientCAs) > 0 {
		caps.Auth.MutualTLS = "require"
		if strings.EqualFold(s.cfg.Server.TLS.ClientAuth, "optional") {
			caps.Auth.MutualTLS = "optional"
		}
	}
	if s.quotas != nil {
		caps.Quotas = &QuotaCapability{Store: s.quotas.Name(), Daily: s.cfg.Security.Quotas.Daily, Monthly: s.cfg.Security.Quotas.Monthly}
	}
	rt := s.engine.Runtime()
	b := BrowserCapabilities{Product: rt.Product, Source: "system", Headless: s.cfg.Browser.Headless, Hardened: rt.Hardened, Screencast: true, TaggedPDF: true, ProxyAuth: true, Popups: true, Clipboard: true, Coverage: true, HeapSnapshots: true, StorageState: true, Frames: true, WebSocketTrace: true}
	if rt.Embedded != nil {
		b.Source = "embedded"
		b.Flavor = rt.Embedded.Name
		b.WebGPU = rt.Embedded.Name == "chrome" && !s.cfg.Browser.DisableGPU
		b.Extensions = rt.Embedded.Name == "chrome"
	} else {
		b.WebGPU = !s.cfg.Browser.DisableGPU
		b.Extensions = true
	}
	if v := s.recordingSupported(); v != nil {
		b.Recording = v
	}
	caps.Browser = b
	tr := TransportCapabilities{ResponseFormats: []string{"json", "cbor", "msgpack", "ndjson"}, WebSocket: true, SSE: true, IdempotencyKeys: s.idem != nil, ETags: true, Pagination: "cursor", SignedWebhooks: s.cfg.Jobs.WebhookSecret != "", Projection: true}
	if s.cfg.Server.Compression.Enabled {
		tr.Compression = []string{"gzip", "br"}
	} else {
		tr.Compression = []string{}
	}
	caps.Transport = tr
	caps.Features = []string{"selector-engines", "frames", "popups", "websocket-capture", "storage-state", "proxy-auth", "screenshot-mask", "pdf-metadata", "pdf-merge", "html-templates", "font-upload", "coverage", "heap-snapshot", "clipboard", "ime", "service-workers", "cache-storage", "pool-elasticity", "host-rules", "screencast", "websocket-api", "idempotency-keys", "etags", "compression", "cursor-pagination", "signed-webhooks", "job-scheduling", "result-store", "job-persistence", "distributed-jobs", "session-snapshots", "scoped-keys", "short-lived-tokens", "mutual-tls", "secret-providers", "audit-log", "quotas", "circuit-breaker", "cbor", "msgpack", "ndjson-batch", "fields-projection", "cookie-import", "actions-schema", "asyncapi"}
	return caps
}

// recordingSupported probes once (on the first capabilities request)
// whether the browser can record screens; nil when the probe failed.
func (s *Server) recordingSupported() *bool {
	s.recordingOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		sess, err := s.engine.Sessions.Create(ctx, browser.SessionOptions{Name: "capability-probe"}, true)
		if err != nil {
			return
		}
		defer func() { _ = s.engine.Sessions.Close(sess.ID, "probe done") }()
		pg, err := sess.NewPage(ctx, browser.PageOptions{RecordNetwork: ptrBool(false), RecordConsole: ptrBool(false)})
		if err != nil {
			return
		}
		supported := pg.StartRecording(ctx, browser.RecordingOptions{}) == nil
		if supported {
			_, _ = pg.StopRecording(ctx)
		}
		s.recordingMu.Lock()
		s.recording = &supported
		s.recordingMu.Unlock()
	})
	s.recordingMu.Lock()
	defer s.recordingMu.Unlock()
	return s.recording
}

func (s *Server) handleCapabilities(c *Ctx) error { return c.OK(s.capabilities()) }

func (s *Server) handleSystemInfo(c *Ctx) error {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	h := s.health()
	instances := s.engine.Instances()
	infos := make([]browser.InstanceInfo, 0, len(instances))
	for _, i := range instances {
		infos = append(infos, i.Info())
	}
	return c.OK(SystemInfo{
		Version:    version.Get(),
		StartedAt:  s.started,
		Uptime:     time.Since(s.started).Round(time.Second).String(),
		Hostname:   hostname(),
		GoRoutines: runtime.NumGoroutine(),
		Memory:     MemoryInfo{AllocBytes: ms.Alloc, SysBytes: ms.Sys, NumGC: ms.NumGC, HeapObjects: ms.HeapObjects},
		Browser:    h.Browser,
		Executable: s.engine.ExecPath(),
		Runtime:    s.engine.Runtime(),
		Instances:  infos,
		Auth:       s.cfg.AuthRequired(),
		Operations: s.spec.Stats().Operations,
		Features:   s.capabilities(),
	})
}

func (s *Server) handleStats(c *Ctx) error {
	resp := StatsResponse{Engine: s.engine.Stats.Snapshot(), Sessions: s.engine.Sessions.Count(), Slots: SlotHealth{Used: s.slots.InUse(), Total: s.slots.Capacity(), Waiting: s.slots.Waiting()}, Uptime: time.Since(s.started).Seconds()}
	if s.jobs != nil {
		st := s.jobs.Stats()
		resp.Jobs = &st
	}
	return c.OK(resp)
}

func (s *Server) handleLimits(c *Ctx) error {
	return c.OK(LimitsResponse{
		Limits:                s.cfg.Limits,
		RequestTimeoutMs:      s.cfg.Server.RequestTimeout.Std().Milliseconds(),
		MaxBodyBytes:          s.cfg.Server.MaxBodyBytes,
		MaxSessions:           s.cfg.Sessions.Max,
		MaxPagesPerSession:    s.cfg.Sessions.MaxPagesPerSession,
		DefaultSessionTTLMs:   s.cfg.Sessions.DefaultTTL.Std().Milliseconds(),
		MaxSessionTTLMs:       s.cfg.Sessions.MaxTTL.Std().Milliseconds(),
		MaxConcurrentRequests: s.cfg.Security.MaxConcurrentRequests,
		RateLimit:             s.cfg.Security.RateLimit,
	})
}

func (s *Server) handleRoutes(c *Ctx) error { return c.OK(s.router.Routes()) }

func (s *Server) handleOpenAPIJSON(c *Ctx) error {
	c.W.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.W.Header().Set("Cache-Control", "public, max-age=300")
	c.W.WriteHeader(http.StatusOK)
	_, err := c.W.Write(s.specJSON)
	return err
}

func (s *Server) handleOpenAPIYAML(c *Ctx) error {
	c.W.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	c.W.Header().Set("Cache-Control", "public, max-age=300")
	c.W.WriteHeader(http.StatusOK)
	_, err := c.W.Write(s.specYAML)
	return err
}

func (s *Server) handleMetrics(c *Ctx) error {
	c.W.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	c.W.WriteHeader(http.StatusOK)
	_, err := s.metrics.WriteTo(c.W)
	return err
}

const docsHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s – API reference</title>
<meta name="description" content="Interactive API reference for Surfmonkey.">
<link rel="icon" href="data:image/svg+xml,%%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%%3E%%3Crect width='32' height='32' rx='8' fill='%%235e6ad2'/%%3E%%3Ctext x='16' y='22' font-size='18' text-anchor='middle' fill='white' font-family='sans-serif'%%3ES%%3C/text%%3E%%3C/svg%%3E">
<style>body{margin:0;background:#0b0c10}</style>
</head>
<body>
<script id="api-reference" data-url="%s/openapi.json" data-configuration='{"theme":"deepSpace","layout":"modern","darkMode":true,"hideDownloadButton":false,"searchHotKey":"k","metaData":{"title":"%s"}}'></script>
<script src="https://cdn.jsdelivr.net/npm/@scalar/api-reference"></script>
<noscript>JavaScript is required to render the API reference. The raw document is available at <a href="%s/openapi.json">/openapi.json</a>.</noscript>
</body>
</html>`

func (s *Server) handleDocs(c *Ctx) error {
	c.W.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.W.Header().Set("Content-Security-Policy", "default-src 'self' https://cdn.jsdelivr.net; script-src 'self' 'unsafe-inline' 'unsafe-eval' https://cdn.jsdelivr.net; style-src 'self' 'unsafe-inline' https://cdn.jsdelivr.net https://fonts.googleapis.com; font-src https://fonts.gstatic.com https://cdn.jsdelivr.net data:; img-src 'self' data: https:; connect-src 'self' "+strings.TrimRight(s.PublicURL(), "/")+" https://cdn.jsdelivr.net; frame-ancestors 'none'")
	c.W.WriteHeader(http.StatusOK)
	base := s.PublicURL()
	_, err := fmt.Fprintf(c.W, docsHTML, s.cfg.Docs.Title, base, s.cfg.Docs.Title, base)
	return err
}
