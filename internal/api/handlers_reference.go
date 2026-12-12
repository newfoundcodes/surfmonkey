package api

import (
	"sort"

	"github.com/newfoundcodes/surfmonkey/internal/blockpresets"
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
	Retry       string `json:"retry" doc:"Whether a retry can help: no, yes (after Retry-After or a short wait), maybe (with a change to the request) or later (when capacity frees up)."`
	Runbook     string `json:"runbook" doc:"Documentation page with the diagnosis steps and fixes for this code."`
	Action      string `json:"action,omitempty" doc:"What to do, in one line."`
}

// docsSite is the base of the documentation; runbook links live under it.
const docsSite = "https://surfmonkey.newfoundcodes.com"

// runbooks maps codes to the page with the fix. Codes without an entry
// link to their row of the error code reference.
var runbooks = map[string][3]string{ // code -> {retry, path, action}
	browser.CodeInvalidArgument:    {"no", "/api/errors/#handling-errors-in-clients", "Fix the request; detail names the field and the limit."},
	"unauthorized":                 {"no", "/api/authentication/#sending-credentials", "Send a valid key in the configured header or as a bearer token; expired and disabled keys say so in detail."},
	"forbidden":                    {"no", "/api/authentication/#admin-endpoints", "Use a key with the admin scope, or call from loopback on servers without keys."},
	"insufficient_scope":           {"no", "/api/authentication/#scopes", "Use a key that holds the scope named in details.required, or grant it."},
	browser.CodeURLDenied:          {"no", "/configuration/security/#url-policy", "The URL policy or an allow-list refused the host; details and the log name the reason. Widen allowedHosts or allowLocalhost deliberately, never by disabling blockPrivateNetworks."},
	browser.CodeNotFound:           {"no", "/guides/sessions/#lifecycle-and-cleanup", "The object expired or belongs to another tenant; create it again."},
	"script_not_found":             {"no", "/configuration/security/#registered-scripts", "Register the script under security.scripts.dir and reload, or use an id from GET /api/v1/scripts."},
	browser.CodeElementNotFound:    {"maybe", "/guides/selectors-and-frames/#choosing-a-selector", "Wait for the element (waitForSelector, a wait step) or fix the selector; check frames."},
	browser.CodeConflict:           {"maybe", "/api/errors/#handling-errors-in-clients", "Stop the conflicting activity first (a running recording, a drain)."},
	browser.CodeSessionClosed:      {"maybe", "/guides/sessions/#lifecycle-and-cleanup", "The session hit its TTL or the browser restarted; create a new session and touch long-lived ones."},
	"payload_too_large":            {"no", "/configuration/server/#body-and-header-limits", "Shrink the body or raise server.maxBodyBytes."},
	"headers_too_large":            {"no", "/configuration/server/#body-and-header-limits", "Send fewer or smaller headers, or raise server.maxHeaderCount / maxHeaderBytes."},
	browser.CodeJSException:        {"no", "/guides/automation/#patterns", "The page's JavaScript threw; details carry the message and stack."},
	"assertion_failed":             {"no", "/guides/automation/#waiting-and-control-flow", "The assert step was falsy; details carry the value."},
	"step_failed":                  {"maybe", "/guides/automation/#a-script", "details.step names the failing step and its own error; fix that step or mark it optional."},
	"rate_limited":                 {"yes", "/api/authentication/#rate-limiting", "Wait Retry-After seconds; raise security.rateLimit for trusted clients."},
	"too_many_concurrent":          {"later", "/concepts/concurrency-and-limits/#fairness-between-clients", "Finish or cancel one of this client's running requests; raise security.maxConcurrentPerClient if the client is trusted."},
	"idempotency_key_reused":       {"no", "/api/conventions/#idempotency-keys", "A different request reused the key; use a new key per distinct request."},
	"idempotency_in_progress":      {"yes", "/api/conventions/#idempotency-keys", "The first request with this key is still running; retry after it finishes."},
	"deadline_exceeded":            {"maybe", "/guides/jobs/#scheduling-and-deadlines", "Give the job a later deadline or a larger timeout; check queue latency."},
	browser.CodeLimitExceeded:      {"later", "/concepts/concurrency-and-limits/#browser-slots", "A sessions, pages, rules or queue cap was hit; close what you no longer need or raise the limit."},
	"draining":                     {"yes", "/operations/guards-and-breaker/#operating-it", "The instance is shutting down or paused; send new work to another node and retry after Retry-After."},
	"insufficient_resources":       {"yes", "/operations/guards-and-breaker/#resource-guards", "Free disk, /dev/shm or browser memory is below its threshold; clear space or raise the threshold, then retry."},
	"interrupted":                  {"maybe", "/guides/jobs/#what-survives-a-restart", "A restart cut the job; resubmit it."},
	"quota_exceeded":               {"later", "/guides/tenants-and-quotas/#when-a-window-is-exhausted", "The tenant's daily or monthly quota is used up; wait for resetAt or raise the quota."},
	"quota_unavailable":            {"yes", "/guides/tenants-and-quotas/#where-the-counters-live", "The quota counter (Redis) is unreachable and the server fails closed; restore Redis or set failOpen."},
	"queue_unavailable":            {"yes", "/guides/jobs/#several-nodes-one-queue", "The shared job queue (Redis) is unreachable; retry shortly and check Redis."},
	"tokens_disabled":              {"no", "/api/authentication/#short-lived-tokens-for-urls", "Enable security.tokens or use a key header."},
	browser.CodeInternal:           {"maybe", "/operations/troubleshooting/#getting-help", "Check the server log with the request id and trace id; report it with both if it repeats."},
	browser.CodeUnsupported:        {"no", "/api/conventions/#feature-detection", "The feature is off or missing in this browser build; GET /api/v1/capabilities says which."},
	"evaluate_disabled":            {"no", "/configuration/security/#registered-scripts", "Client JavaScript is disabled here; use a registered script id."},
	"cdp_disabled":                 {"no", "/guides/raw-cdp/#turning-it-off", "Raw CDP is disabled here (security.disableRawCdp)."},
	browser.CodeNavigationFailed:   {"maybe", "/operations/troubleshooting/#captures", "The browser could not load the page; details.navigation.errorText names the network error. Check DNS, TLS and the proxy; transient errors are worth one retry."},
	browser.CodeHTTPError:          {"maybe", "/concepts/navigation/#the-navigation-result", "The document answered 4xx/5xx and failOnHttpError was set; drop the flag to render error pages."},
	browser.CodeBrowserUnavailable: {"yes", "/concepts/concurrency-and-limits/#browser-slots", "No slot came free within security.queueTimeout or no browser is healthy; retry after Retry-After, add capacity or lower per-request work."},
	browser.CodeTooManyRedirects:   {"no", "/configuration/limits/#egress-controls", "The redirect chain exceeded limits.maxRedirects; details list the hops."},
	browser.CodeResourceTooLarge:   {"no", "/configuration/limits/#egress-controls", "The document is larger than limits.maxResourceBytes; raise the limit for this deployment or render another page."},
	browser.CodeCaptureTooLarge:    {"no", "/configuration/limits/#large-documents", "Ask for binary output without metadata and info, which is sent as it is read and has no size limit, or raise limits.maxResponseBodyBytes."},
	browser.CodeHostCircuitOpen:    {"yes", "/operations/guards-and-breaker/#circuit-breaker", "The target host keeps failing and is short-circuited; wait Retry-After or close the circuit through the admin API."},
	browser.CodeTimeout:            {"maybe", "/guides/waiting/#how-timeouts-compose", "Raise timeout, pick a cheaper waitUntil, or wait for a specific element instead of the whole page."},
	browser.CodeProtocol:           {"maybe", "/guides/raw-cdp/#page-level", "The DevTools protocol refused the command; details carry its message."},
	browser.CodeCanceled:           {"no", "/api/conventions/#time-budget-of-a-request", "The client went away; nothing to retry on the server side."},
}

// decorateErrorCodes fills retry advice and runbook links from the table.
func decorateErrorCodes(codes []ErrorCodeInfo) []ErrorCodeInfo {
	out := make([]ErrorCodeInfo, len(codes))
	for i, c := range codes {
		if rb, ok := runbooks[c.Code]; ok {
			c.Retry, c.Runbook, c.Action = rb[0], docsSite+rb[1], rb[2]
		} else {
			c.Retry, c.Runbook = "maybe", docsSite+"/reference/error-codes/#"+c.Code
		}
		out[i] = c
	}
	return out
}

// runbookFor returns the runbook link of a code for problem documents.
func runbookFor(code string) string {
	if rb, ok := runbooks[code]; ok {
		return docsSite + rb[1]
	}
	return ""
}

var paperFormats = []PaperFormat{
	{"Letter", 8.5, 11, 215.9, 279.4}, {"Legal", 8.5, 14, 215.9, 355.6}, {"Tabloid", 11, 17, 279.4, 431.8}, {"Ledger", 17, 11, 431.8, 279.4},
	{"A0", 33.1, 46.8, 841, 1189}, {"A1", 23.4, 33.1, 594, 841}, {"A2", 16.54, 23.4, 420, 594}, {"A3", 11.7, 16.54, 297, 420}, {"A4", 8.27, 11.7, 210, 297}, {"A5", 5.83, 8.27, 148, 210}, {"A6", 4.13, 5.83, 105, 148},
}

var errorCodes = []ErrorCodeInfo{
	{Code: browser.CodeInvalidArgument, Status: 400, Description: "The request is malformed or a parameter is out of range."},
	{Code: "unauthorized", Status: 401, Description: "The API key is missing or invalid."},
	{Code: "forbidden", Status: 403, Description: "The key lacks admin rights."},
	{Code: browser.CodeURLDenied, Status: 403, Description: "The URL policy refused the URL (scheme, host or private network)."},
	{Code: browser.CodeNotFound, Status: 404, Description: "The session, page, job, rule or download does not exist."},
	{Code: browser.CodeElementNotFound, Status: 404, Description: "No element matched the selector."},
	{Code: browser.CodeConflict, Status: 409, Description: "The resource is in a conflicting state."},
	{Code: browser.CodeSessionClosed, Status: 409, Description: "The page or session was closed."},
	{Code: "payload_too_large", Status: 413, Description: "The request body exceeds server.maxBodyBytes."},
	{Code: "headers_too_large", Status: 431, Description: "The request carries more header fields than server.maxHeaderCount allows; Go's HTTP server answers 431 itself when the request line and headers exceed server.maxHeaderBytes."},
	{Code: browser.CodeJSException, Status: 422, Description: "Client supplied JavaScript threw."},
	{Code: "assertion_failed", Status: 422, Description: "An assert step evaluated to false."},
	{Code: "step_failed", Status: 422, Description: "An automation step failed."},
	{Code: "rate_limited", Status: 429, Description: "The client exceeded the rate limit."},
	{Code: "too_many_concurrent", Status: 429, Description: "The client already holds its maximum number of browser slots (security.maxConcurrentPerClient)."},
	{Code: "idempotency_key_reused", Status: 422, Description: "The Idempotency-Key was already used with a different request body or path."},
	{Code: "deadline_exceeded", Status: 504, Description: "A job's deadline passed before it finished (reported in the job document, not as an HTTP status)."},
	{Code: "idempotency_in_progress", Status: 409, Description: "A request with the same Idempotency-Key is still running; retry after it finishes."},
	{Code: browser.CodeLimitExceeded, Status: 429, Description: "A capacity limit (sessions, pages, rules, queue) was reached."},
	{Code: "draining", Status: 503, Description: "The instance is draining: readiness is off and no new sessions or jobs are accepted; existing sessions keep working. Retry-After says when to try again (elsewhere)."},
	{Code: "insufficient_resources", Status: 503, Description: "A resource guard is tripped (free disk, shared memory or browser memory below the configured threshold); new browser work is refused until it clears. Retry-After is set."},
	{Code: "interrupted", Status: 500, Description: "A server restart interrupted the job while it was running and it was not put back on the queue (reported in the job document)."},
	{Code: "quota_exceeded", Status: 429, Description: "The caller's daily or monthly operation quota is exhausted; details name the window and resetAt, Retry-After the seconds until it resets."},
	{Code: "quota_unavailable", Status: 503, Description: "The quota counter (Redis) is unreachable and the server is configured to fail closed."},
	{Code: "queue_unavailable", Status: 503, Description: "The shared job queue (jobs.queue.backend redis) is unreachable; retry shortly."},
	{Code: "insufficient_scope", Status: 403, Description: "The API key or token does not hold the scope the operation needs (capture, sessions, cdp or admin); details name the required and granted scopes."},
	{Code: "tokens_disabled", Status: 501, Description: "Short-lived tokens are disabled (security.tokens.enabled)."},
	{Code: browser.CodeInternal, Status: 500, Description: "Unexpected failure."},
	{Code: browser.CodeUnsupported, Status: 501, Description: "The feature is disabled or unsupported by the browser."},
	{Code: "evaluate_disabled", Status: 501, Description: "security.disableEvaluate is set and the request carried client supplied JavaScript; scripts registered under security.scripts.dir still run by scriptId."},
	{Code: "script_not_found", Status: 404, Description: "No script with that id is registered under security.scripts.dir; GET /api/v1/scripts lists them."},
	{Code: "cdp_disabled", Status: 501, Description: "security.disableRawCdp is set."},
	{Code: browser.CodeNavigationFailed, Status: 502, Description: "The browser could not load the page (DNS, TLS, connection errors)."},
	{Code: browser.CodeHTTPError, Status: 502, Description: "The document responded with an HTTP error and failOnHttpError was set."},
	{Code: browser.CodeBrowserUnavailable, Status: 503, Description: "No browser process or slot is available."},
	{Code: browser.CodeTooManyRedirects, Status: 502, Description: "The document request followed more redirects than limits.maxRedirects allows; details carry the last URL, the count and the chain."},
	{Code: browser.CodeResourceTooLarge, Status: 502, Description: "The document declared or streamed a body larger than limits.maxResourceBytes; details carry url, bytes and limit. Oversized sub-resources are refused without failing the operation."},
	{Code: browser.CodeCaptureTooLarge, Status: 413, Description: "A document that has to be held in memory (base64 or JSON output, metadata, info, a merge, a batch) is larger than limits.maxResponseBodyBytes; details carry limit and limitName. Binary output without metadata and info is sent as it is read and has no such limit."},
	{Code: browser.CodeHostCircuitOpen, Status: 503, Description: "The target host is short-circuited by the circuit breaker (limits.breaker) after repeated failures or by an administrator; details carry host, retryAfterMs, since, trips and lastFailure, and Retry-After is set."},
	{Code: browser.CodeTimeout, Status: 504, Description: "The operation exceeded its timeout."},
	{Code: browser.CodeProtocol, Status: 500, Description: "The DevTools protocol returned an error."},
	{Code: browser.CodeCanceled, Status: 499, Description: "The client went away."},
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
	r.Handle("GET", "/api/v1/reference/error-codes", func(c *Ctx) error { return c.OK(ErrorCodesResponse{Codes: decorateErrorCodes(errorCodes)}) }, openapi.Op{ID: "listErrorCodes", Summary: "List error codes", Description: "Every code a problem document can carry, with its usual HTTP status, whether a retry can help, what to do and a link to the runbook page.", Tags: tag, Responses: []openapi.Resp{{Status: 200, Description: "Error codes.", Body: ErrorCodesResponse{}}}})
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
	BlockPresets   []blockpresets.Preset   `json:"blockPresets" doc:"Blocking presets: the resource types and the hosts that blockPresets stops."`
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
	{"Cache-Control", "public, max-age=3600 on reference and OpenAPI endpoints, private, no-cache on other tagged GET responses, no-store when security.secureHeaders is on. As a request header on the operations the render cache can keep: no-store (do not use or fill it), no-cache or max-age=0 (render a fresh answer), max-age=N (accept a kept answer at most N seconds old)."},
	{"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox on API responses when security.secureHeaders is on; /docs carries its own policy allowing exactly the pinned, integrity-checked reference bundle and connections to this server."},
	{"Permissions-Policy", "Denies every powerful browser feature (camera, geolocation, USB, payment, ...) to documents served by the API, when security.secureHeaders is on."},
	{"Cross-Origin-Opener-Policy", "same-origin when security.secureHeaders is on, and always on /docs."},
	{"Content-Encoding", "gzip or br when the client accepted it and the body was worth compressing (server.compression)."},
	{"Vary", "Accept-Encoding (and Accept when the response format was negotiated)."},
	{"Idempotency-Key", "Echo of the client's key on idempotent POST endpoints."},
	{"Idempotency-Replayed", "true when the response was served from the idempotency cache instead of running the request again."},
	{"Surfmonkey-Cache", "What the render cache (cache.enabled) did with a request to an operation whose answers it can keep: hit (answered from a kept answer, the page was not opened), miss (rendered, and kept for the next request), refresh (rendered because the request asked for a fresh answer, and kept) or bypass (rendered and not kept, because the request cannot be kept or asked not to be). Absent on errors and while the cache is off."},
	{"Age", "On a render cache hit: seconds since the kept answer was rendered."},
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
		BlockPresets:   blockpresets.All(),
		Keys:           KeysResponse{Keys: keys, Modifiers: []string{"Alt", "Control", "Meta", "Shift"}, Examples: []string{"Enter", "Escape", "Tab", "ArrowDown", "Control+a", "Shift+Tab", "Meta+Enter", "F5"}},
		ResourceTypes:  browser.ResourceTypes(),
		ErrorReasons:   browser.ErrorReasons(),
		PaperFormats:   paperFormats,
		WaitUntil:      waitUntilValues,
		Actions:        s.actionCatalogue(),
		DeniedCDP:      browser.DeniedRawMethods(),
		ErrorCodes:     decorateErrorCodes(errorCodes),
		Permissions:    permissionValues,
		Config:         config.Fields(config.Default()),
		Tags:           s.spec.Tags,
		Metrics:        s.metrics.Describe(),
		Headers:        responseHeaders,
	}
}
