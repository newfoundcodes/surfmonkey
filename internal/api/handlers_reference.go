package api

import (
	"sort"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/devices"
	"github.com/newfoundcodes/surfmonkey/internal/metrics"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// DeviceListResponse lists device presets.
type DeviceListResponse struct {
	Devices    []devices.Device `json:"devices" doc:"Device presets."`
	Count      int              `json:"count" doc:"Number of presets."`
	Categories []string         `json:"categories" doc:"Available categories."`
}

// NetworkPresetListResponse lists network presets.
type NetworkPresetListResponse struct {
	Presets []devices.NetworkPreset `json:"presets" doc:"Network presets."`
}

// KeysResponse lists key names.
type KeysResponse struct {
	Keys      []string `json:"keys" doc:"Key names accepted by press actions."`
	Modifiers []string `json:"modifiers" doc:"Modifier names."`
	Examples  []string `json:"examples" doc:"Example shortcuts."`
}

// NamesResponse lists plain names.
type NamesResponse struct {
	Values []string `json:"values" doc:"Accepted values."`
}

// PaperFormat describes a paper size.
type PaperFormat struct {
	Name         string  `json:"name" doc:"Format name."`
	WidthInches  float64 `json:"widthInches" doc:"Width in inches."`
	HeightInches float64 `json:"heightInches" doc:"Height in inches."`
	WidthMm      float64 `json:"widthMm" doc:"Width in millimetres."`
	HeightMm     float64 `json:"heightMm" doc:"Height in millimetres."`
}

// PaperFormatsResponse lists paper formats.
type PaperFormatsResponse struct {
	Formats []PaperFormat `json:"formats" doc:"Paper formats."`
}

// ActionsCatalogue lists step types.
type ActionsCatalogue struct {
	Actions []ActionInfo `json:"actions" doc:"Step types."`
	Count   int          `json:"count" doc:"Number of step types."`
}

// DeniedMethodsResponse lists refused protocol methods.
type DeniedMethodsResponse struct {
	Methods map[string]string `json:"methods" doc:"Method name to reason."`
}

// ErrorCodesResponse documents error codes.
type ErrorCodesResponse struct {
	Codes []ErrorCodeInfo `json:"codes" doc:"Error codes."`
}

// ErrorCodeInfo documents one error code.
type ErrorCodeInfo struct {
	Code        string `json:"code" doc:"Code value."`
	Status      int    `json:"status" doc:"Typical HTTP status."`
	Description string `json:"description" doc:"Meaning."`
}

var paperFormats = []PaperFormat{
	{"Letter", 8.5, 11, 215.9, 279.4}, {"Legal", 8.5, 14, 215.9, 355.6}, {"Tabloid", 11, 17, 279.4, 431.8}, {"Ledger", 17, 11, 431.8, 279.4},
	{"A0", 33.1, 46.8, 841, 1189}, {"A1", 23.4, 33.1, 594, 841}, {"A2", 16.54, 23.4, 420, 594}, {"A3", 11.7, 16.54, 297, 420}, {"A4", 8.27, 11.7, 210, 297}, {"A5", 5.83, 8.27, 148, 210}, {"A6", 4.13, 5.83, 105, 148},
}

var errorCodes = []ErrorCodeInfo{
	{browser.CodeInvalidArgument, 400, "The request is malformed or a parameter is out of range."},
	{"unauthorized", 401, "The API key is missing or invalid."},
	{"forbidden", 403, "The key lacks admin rights."},
	{browser.CodeURLDenied, 403, "The URL policy refused the URL (scheme, host or private network)."},
	{browser.CodeNotFound, 404, "The session, page, job, rule or download does not exist."},
	{browser.CodeElementNotFound, 404, "No element matched the selector."},
	{browser.CodeConflict, 409, "The resource is in a conflicting state."},
	{browser.CodeSessionClosed, 409, "The page or session was closed."},
	{"payload_too_large", 413, "The request body exceeds server.maxBodyBytes."},
	{"headers_too_large", 431, "The request carries more header fields than server.maxHeaderCount allows; Go's HTTP server answers 431 itself when the request line and headers exceed server.maxHeaderBytes."},
	{browser.CodeJSException, 422, "Client supplied JavaScript threw."},
	{"assertion_failed", 422, "An assert step evaluated to false."},
	{"step_failed", 422, "An automation step failed."},
	{"rate_limited", 429, "The client exceeded the rate limit."},
	{"too_many_concurrent", 429, "The client already holds its maximum number of browser slots (security.maxConcurrentPerClient)."},
	{"idempotency_key_reused", 422, "The Idempotency-Key was already used with a different request body or path."},
	{"deadline_exceeded", 504, "A job's deadline passed before it finished (reported in the job document, not as an HTTP status)."},
	{"idempotency_in_progress", 409, "A request with the same Idempotency-Key is still running; retry after it finishes."},
	{browser.CodeLimitExceeded, 429, "A capacity limit (sessions, pages, rules, queue) was reached."},
	{"draining", 503, "The instance is draining: readiness is off and no new sessions or jobs are accepted; existing sessions keep working. Retry-After says when to try again (elsewhere)."},
	{"insufficient_resources", 503, "A resource guard is tripped (free disk, shared memory or browser memory below the configured threshold); new browser work is refused until it clears. Retry-After is set."},
	{"interrupted", 500, "A server restart interrupted the job while it was running and it was not put back on the queue (reported in the job document)."},
	{"quota_exceeded", 429, "The caller's daily or monthly operation quota is exhausted; details name the window and resetAt, Retry-After the seconds until it resets."},
	{"quota_unavailable", 503, "The quota counter (Redis) is unreachable and the server is configured to fail closed."},
	{"queue_unavailable", 503, "The shared job queue (jobs.queue.backend redis) is unreachable; retry shortly."},
	{"insufficient_scope", 403, "The API key or token does not hold the scope the operation needs (capture, sessions, cdp or admin); details name the required and granted scopes."},
	{"tokens_disabled", 501, "Short-lived tokens are disabled (security.tokens.enabled)."},
	{browser.CodeInternal, 500, "Unexpected failure."},
	{browser.CodeUnsupported, 501, "The feature is disabled or unsupported by the browser."},
	{"evaluate_disabled", 501, "security.disableEvaluate is set and the request carried client supplied JavaScript; scripts registered under security.scripts.dir still run by scriptId."},
	{"script_not_found", 404, "No script with that id is registered under security.scripts.dir; GET /api/v1/scripts lists them."},
	{"cdp_disabled", 501, "security.disableRawCdp is set."},
	{browser.CodeNavigationFailed, 502, "The browser could not load the page (DNS, TLS, connection errors)."},
	{browser.CodeHTTPError, 502, "The document responded with an HTTP error and failOnHttpError was set."},
	{browser.CodeBrowserUnavailable, 503, "No browser process or slot is available."},
	{browser.CodeTooManyRedirects, 502, "The document request followed more redirects than limits.maxRedirects allows; details carry the last URL, the count and the chain."},
	{browser.CodeResourceTooLarge, 502, "The document declared or streamed a body larger than limits.maxResourceBytes; details carry url, bytes and limit. Oversized sub-resources are refused without failing the operation."},
	{browser.CodeHostCircuitOpen, 503, "The target host is short-circuited by the circuit breaker (limits.breaker) after repeated failures or by an administrator; details carry host, retryAfterMs, since, trips and lastFailure, and Retry-After is set."},
	{browser.CodeTimeout, 504, "The operation exceeded its timeout."},
	{browser.CodeProtocol, 500, "The DevTools protocol returned an error."},
	{browser.CodeCanceled, 499, "The client went away."},
}

func (s *Server) registerReferenceRoutes(r *Router) {
	tag := []string{"Reference"}
	r.Handle("GET", "/api/v1/reference/devices", s.handleDevices, openapi.Op{ID: "listDevices", Summary: "List device presets", Description: "Phones, tablets, foldables, laptops, desktops, TVs and crawlers with viewport, scale factor, user agent and touch support. Landscape variants are included.", Tags: tag, Params: []openapi.Param{{Name: "q", Description: "Filter by name or vendor."}, {Name: "category", Description: "Filter by category.", Enum: []string{"phone", "tablet", "foldable", "laptop", "desktop", "tv", "watch"}}}, Responses: []openapi.Resp{{Status: 200, Description: "Devices.", Body: DeviceListResponse{}}}})
	r.Handle("GET", "/api/v1/reference/devices/{name}", s.handleDevice, openapi.Op{ID: "getDevice", Summary: "Get a device preset", Tags: tag, Params: []openapi.Param{{Name: "name", In: "path", Description: "Device name or slug.", Example: "iphone-14-pro"}}, Responses: []openapi.Resp{{Status: 200, Description: "Device.", Body: devices.Device{}}}})
	r.Handle("GET", "/api/v1/reference/network-presets", s.handleNetworkPresets, openapi.Op{ID: "listNetworkPresets", Summary: "List network presets", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Presets.", Body: NetworkPresetListResponse{}}}})
	r.Handle("GET", "/api/v1/reference/network-presets/{name}", s.handleNetworkPreset, openapi.Op{ID: "getNetworkPreset", Summary: "Get a network preset", Tags: tag, Params: []openapi.Param{{Name: "name", In: "path", Description: "Preset name.", Example: "slow-3g"}}, Responses: []openapi.Resp{{Status: 200, Description: "Preset.", Body: devices.NetworkPreset{}}}})
	r.Handle("GET", "/api/v1/reference/keys", s.handleKeys, openapi.Op{ID: "listKeys", Summary: "List key names", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Keys.", Body: KeysResponse{}}}})
	r.Handle("GET", "/api/v1/reference/resource-types", func(c *Ctx) error { return c.OK(NamesResponse{Values: browser.ResourceTypes()}) }, openapi.Op{ID: "listResourceTypes", Summary: "List resource types", Description: "Resource types usable in interception rules and blockResourceTypes.", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Resource types.", Body: NamesResponse{}}}})
	r.Handle("GET", "/api/v1/reference/error-reasons", func(c *Ctx) error { return c.OK(NamesResponse{Values: browser.ErrorReasons()}) }, openapi.Op{ID: "listErrorReasons", Summary: "List network error reasons", Description: "Error reasons usable by block interception rules.", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Error reasons.", Body: NamesResponse{}}}})
	r.Handle("GET", "/api/v1/reference/paper-formats", func(c *Ctx) error { return c.OK(PaperFormatsResponse{Formats: paperFormats}) }, openapi.Op{ID: "listPaperFormats", Summary: "List paper formats", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Paper formats.", Body: PaperFormatsResponse{}}}})
	r.Handle("GET", "/api/v1/reference/wait-until", func(c *Ctx) error {
		return c.OK(NamesResponse{Values: waitUntilValues})
	}, openapi.Op{ID: "listWaitUntil", Summary: "List navigation wait strategies", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Strategies.", Body: NamesResponse{}}}})
	r.Handle("GET", "/api/v1/reference/actions", func(c *Ctx) error {
		acts := s.actionCatalogue()
		return c.OK(ActionsCatalogue{Actions: acts, Count: len(acts)})
	}, openapi.Op{ID: "listActions", Summary: "List automation step types", Description: "Every step type accepted by automate, actions and the actions field of one-shot requests, with the schema name of its parameters.", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Step catalogue.", Body: ActionsCatalogue{}}}})
	r.Handle("GET", "/api/v1/reference/actions.schema.json", s.handleActionsSchema, openapi.Op{ID: "actionsSchema", Summary: "JSON Schema of the automation steps", Description: "A standalone JSON Schema (draft 2020-12) describing an array of steps: the common fields plus the parameters of every step type. Point an editor or CI validator at it to check scripts before running them.", Tags: tag, NoAuth: true, Responses: []openapi.Resp{{Status: 200, Description: "JSON Schema document.", ContentType: "application/schema+json"}}})
	r.Handle("GET", "/api/v1/reference/cdp-denied", func(c *Ctx) error { return c.OK(DeniedMethodsResponse{Methods: browser.DeniedRawMethods()}) }, openapi.Op{ID: "listDeniedCdp", Summary: "List refused DevTools methods", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Methods.", Body: DeniedMethodsResponse{}}}})
	r.Handle("GET", "/api/v1/reference/error-codes", func(c *Ctx) error { return c.OK(ErrorCodesResponse{Codes: errorCodes}) }, openapi.Op{ID: "listErrorCodes", Summary: "List error codes", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Error codes.", Body: ErrorCodesResponse{}}}})
	r.Handle("GET", "/api/v1/reference/permissions", func(c *Ctx) error {
		return c.OK(NamesResponse{Values: permissionValues})
	}, openapi.Op{ID: "listPermissions", Summary: "List grantable permissions", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Permissions.", Body: NamesResponse{}}}})
}

func (s *Server) handleDevices(c *Ctx) error {
	list := devices.Search(c.Query("q"), c.Query("category"))
	return c.OK(DeviceListResponse{Devices: list, Count: len(list), Categories: devices.Categories()})
}

func (s *Server) handleDevice(c *Ctx) error {
	d, ok := devices.Lookup(c.Param("name"))
	if !ok {
		return NotFound("device %q not found", c.Param("name"))
	}
	return c.OK(d)
}

func (s *Server) handleNetworkPresets(c *Ctx) error {
	return c.OK(NetworkPresetListResponse{Presets: devices.NetworkPresets()})
}

func (s *Server) handleNetworkPreset(c *Ctx) error {
	p, ok := devices.LookupNetworkPreset(c.Param("name"))
	if !ok {
		return NotFound("network preset %q not found", c.Param("name"))
	}
	return c.OK(p)
}

func (s *Server) handleKeys(c *Ctx) error {
	keys := browser.KeyNames()
	sort.Strings(keys)
	return c.OK(KeysResponse{Keys: keys, Modifiers: []string{"Alt", "Control", "Meta", "Shift"}, Examples: []string{"Enter", "Escape", "Tab", "ArrowDown", "Control+a", "Shift+Tab", "Meta+Enter", "F5"}})
}

// ReferenceCatalogue bundles every catalogue served under /api/v1/reference
// together with the configuration fields. It backs "surfmonkey reference" and
// the documentation generator.
type ReferenceCatalogue struct {
	Version        string                  `json:"version" doc:"Server version."`
	Devices        []devices.Device        `json:"devices" doc:"Device presets."`
	NetworkPresets []devices.NetworkPreset `json:"networkPresets" doc:"Network throttling presets."`
	Keys           KeysResponse            `json:"keys" doc:"Key names."`
	ResourceTypes  []string                `json:"resourceTypes" doc:"Resource types."`
	ErrorReasons   []string                `json:"errorReasons" doc:"Network error reasons."`
	PaperFormats   []PaperFormat           `json:"paperFormats" doc:"Paper formats."`
	WaitUntil      []string                `json:"waitUntil" doc:"Navigation wait strategies."`
	Actions        []ActionInfo            `json:"actions" doc:"Automation step types."`
	DeniedCDP      map[string]string       `json:"cdpDenied" doc:"Refused DevTools methods."`
	ErrorCodes     []ErrorCodeInfo         `json:"errorCodes" doc:"Error codes."`
	Permissions    []string                `json:"permissions" doc:"Grantable permissions."`
	Config         []config.Field          `json:"config" doc:"Configuration fields."`
	Tags           []openapi.Tag           `json:"tags" doc:"API tags."`
	Metrics        []metrics.Description   `json:"metrics" doc:"Prometheus metrics."`
	Headers        []HeaderInfo            `json:"headers" doc:"Response headers."`
}

// HeaderInfo documents a response header.
type HeaderInfo struct {
	Name        string `json:"name" doc:"Header name."`
	Description string `json:"description" doc:"Meaning."`
}

var waitUntilValues = []string{"load", "domcontentloaded", "networkidle", "networkalmostidle", "commit", "none"}

var permissionValues = []string{"accessibility-events", "audio-capture", "background-sync", "camera", "clipboard-read", "clipboard-write", "display-capture", "geolocation", "idle-detection", "local-fonts", "microphone", "midi", "midi-sysex", "nfc", "notifications", "payment-handler", "periodic-background-sync", "push", "sensors", "storage-access", "window-management"}

var responseHeaders = []HeaderInfo{
	{"X-Request-ID", "Unique id of the request; echoed when supplied by the client. Appears in logs and problem documents."},
	{"X-Surfmonkey-Duration", "Server side processing time in milliseconds."},
	{"Server-Timing", "Where the time went, in milliseconds: slot (waiting for a browser slot), setup (session and page), nav (navigation), steps (automation), capture (the screenshot, PDF or extraction itself) and total; browsers show it in the network panel."},
	{"X-Trace-ID", "Trace id of the request: the caller's when it sent traceparent, a new one otherwise. Quote it with X-Request-ID; the same value is in problem documents (traceId) and in request logs."},
	{"traceparent", "W3C trace context of the server span handling the request, so a caller can link its own span to it; sent on every response."},
	{"X-Surfmonkey-Final-URL", "URL of the document after redirects (capture endpoints)."},
	{"X-Surfmonkey-Status", "HTTP status of the document response (capture endpoints)."},
	{"X-Surfmonkey-Width", "Width in pixels of the returned image."},
	{"X-Surfmonkey-Height", "Height in pixels of the returned image."},
	{"X-Surfmonkey-Session", "Id of the ephemeral session used by a one-shot request when keepPage was set."},
	{"X-Surfmonkey-Page", "Id of the page kept open when keepPage was set."},
	{"X-RateLimit-Limit", "Requests per second allowed for the client."},
	{"X-RateLimit-Remaining", "Approximate remaining burst capacity."},
	{"Retry-After", "Seconds to wait before retrying (429 and 503 responses)."},
	{"Location", "URL of the created session, page or job."},
	{"Content-Disposition", "Suggested file name for binary responses."},
	{"Surfmonkey-API-Version", "Major API version served under /api/v1 (currently 1), on every response."},
	{"X-Surfmonkey-Pages", "Page count of a generated PDF when info=true was requested."},
	{"ETag", "Weak validator of GET responses; send it back as If-None-Match to receive 304 Not Modified when nothing changed."},
	{"Cache-Control", "public, max-age=3600 on reference and OpenAPI endpoints, private, no-cache on other tagged GET responses, no-store when security.secureHeaders is on."},
	{"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox on API responses when security.secureHeaders is on; /docs carries its own policy allowing exactly the pinned, integrity-checked reference bundle and connections to this server."},
	{"Permissions-Policy", "Denies every powerful browser feature (camera, geolocation, USB, payment, ...) and advertising signals to documents served by the API, when security.secureHeaders is on."},
	{"Cross-Origin-Opener-Policy", "same-origin when security.secureHeaders is on, and always on /docs."},
	{"Content-Encoding", "gzip or br when the client accepted it and the body was worth compressing (server.compression)."},
	{"Vary", "Accept-Encoding (and Accept when the response format was negotiated)."},
	{"Idempotency-Key", "Echo of the client's key on idempotent POST endpoints."},
	{"Idempotency-Replayed", "true when the response was served from the idempotency cache instead of running the request again."},
	{"Deprecation", "Present on deprecated operations (RFC 9745, @<unix seconds> form)."},
	{"Sunset", "Date after which a deprecated operation may be removed (RFC 8594)."},
	{"Link", "rel=\"deprecation\" points at the versioning policy, rel=\"successor-version\" at the replacement operation (deprecated operations only)."},
	{"Surfmonkey-Signature", "Sent with webhook callbacks: t=<unix seconds>,v1=<hex HMAC-SHA256 of \"<t>.<body>\"> under jobs.webhookSecret or the job's callbackSecret."},
	{"Surfmonkey-Webhook-Id", "Sent with webhook callbacks: <job id>-<attempt>, stable per delivery attempt for deduplication."},
	{"X-Surfmonkey-Job", "Sent with webhook callbacks: the job id."},
	{"X-Surfmonkey-Event", "Sent with webhook callbacks: job.succeeded, job.failed or job.canceled."},
	{"Surfmonkey-Node", "Name of the instance that answered (server.nodeName), on every response; sessions and jobs must be addressed to the node that holds them."},
	{"Set-Cookie", "With server.affinity.cookie, a cookie carrying the node name on session creation and session-scoped responses, for cookie-sticky load balancers."},
	{"RateLimit-Policy", "Quota windows in force (security.quotas): \"daily\";q=<limit>;w=86400, \"monthly\";q=<limit>;w=<seconds>, on every counted response."},
	{"RateLimit", "The tightest quota window: \"<window>\";r=<remaining operations>;t=<seconds until reset>, on every counted response."},
	{"Surfmonkey-Proxy-Node", "Request header understood by surfmonkey proxy: pins the request to the named node."},
}

// Reference returns every catalogue.
func (s *Server) Reference() ReferenceCatalogue {
	keys := browser.KeyNames()
	sort.Strings(keys)
	return ReferenceCatalogue{
		Version:        version.Version,
		Devices:        devices.All(),
		NetworkPresets: devices.NetworkPresets(),
		Keys:           KeysResponse{Keys: keys, Modifiers: []string{"Alt", "Control", "Meta", "Shift"}, Examples: []string{"Enter", "Escape", "Tab", "ArrowDown", "Control+a", "Shift+Tab", "Meta+Enter", "F5"}},
		ResourceTypes:  browser.ResourceTypes(),
		ErrorReasons:   browser.ErrorReasons(),
		PaperFormats:   paperFormats,
		WaitUntil:      waitUntilValues,
		Actions:        s.actionCatalogue(),
		DeniedCDP:      browser.DeniedRawMethods(),
		ErrorCodes:     errorCodes,
		Permissions:    permissionValues,
		Config:         config.Fields(config.Default()),
		Tags:           s.spec.Tags,
		Metrics:        s.metrics.Describe(),
		Headers:        responseHeaders,
	}
}
