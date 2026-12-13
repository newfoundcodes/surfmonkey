package api

import "github.com/newfoundcodes/surfmonkey/internal/browser"

// docsSite is the base of the documentation; runbook links live under it.
const docsSite = "https://surfmonkey.newfoundcodes.com"

// The advice on a retry that an error code carries.
const (
	retryNo    = "no"    // the same request fails again
	retryYes   = "yes"   // after Retry-After or a short wait
	retryMaybe = "maybe" // with a change to the request, or when what went wrong was transient
	retryLater = "later" // when capacity frees up
)

// errorSpec is everything the API says about one error code: the HTTP status it comes with, whether a
// retry can help, what it means, what to do about it and the page of the documentation that explains
// the fix. It is the one place where a code is defined. The catalogue that GET /api/v1/reference/error-codes
// and the OpenAPI document serve, and the runbook link of a problem document, are derived from it, and
// the tests hold the code that makes the errors, the documentation and the table to what it says.
type errorSpec struct {
	Code        string
	Status      int    // the status of the answer; the one of job documents for the codes that only they carry
	Retry       string // retryNo, retryYes, retryMaybe or retryLater
	Description string
	Action      string // what to do about it, in one line
	Runbook     string // path of a page and heading of the documentation
}

// errorTable lists every code a client can meet, in the order of the catalogue.
var errorTable = []errorSpec{
	{Code: browser.CodeInvalidArgument, Status: 400, Retry: retryNo, Description: "The request is malformed or a parameter is out of range.",
		Action:  "Fix the request; detail names the field and the limit.",
		Runbook: "/api/errors/#handling-errors-in-clients"},
	{Code: "unauthorized", Status: 401, Retry: retryNo, Description: "The API key is missing or invalid.",
		Action:  "Send a valid key in the configured header or as a bearer token; expired and disabled keys say so in detail.",
		Runbook: "/api/authentication/#sending-credentials"},
	{Code: "forbidden", Status: 403, Retry: retryNo, Description: "The key lacks admin rights.",
		Action:  "Use a key with the admin scope, or call from loopback on servers without keys.",
		Runbook: "/api/authentication/#admin-endpoints"},
	{Code: browser.CodeURLDenied, Status: 403, Retry: retryNo, Description: "The URL policy refused the URL (scheme, host or private network).",
		Action:  "The URL policy or an allow-list refused the host; details and the log name the reason. Widen allowedHosts or allowLocalhost deliberately, never by disabling blockPrivateNetworks.",
		Runbook: "/configuration/security/#url-policy"},
	{Code: browser.CodeNotFound, Status: 404, Retry: retryNo, Description: "The session, page, job, rule or download does not exist.",
		Action:  "The object expired or belongs to another tenant; create it again.",
		Runbook: "/guides/sessions/#lifecycle-and-cleanup"},
	{Code: browser.CodeElementNotFound, Status: 404, Retry: retryMaybe, Description: "No element matched the selector.",
		Action:  "Wait for the element (waitForSelector, a wait step) or fix the selector; check frames.",
		Runbook: "/guides/selectors-and-frames/#choosing-a-selector"},
	{Code: browser.CodeConflict, Status: 409, Retry: retryMaybe, Description: "The resource is in a conflicting state.",
		Action:  "Stop the conflicting activity first (a running recording, a drain).",
		Runbook: "/api/errors/#handling-errors-in-clients"},
	{Code: browser.CodeSessionClosed, Status: 409, Retry: retryMaybe, Description: "The page or session was closed.",
		Action:  "The session hit its TTL or the browser restarted; create a new session and touch long-lived ones.",
		Runbook: "/guides/sessions/#lifecycle-and-cleanup"},
	{Code: "result_missing", Status: 410, Retry: retryNo, Description: "The stored result of a finished job is gone: it was deleted, its retention ended, or the process that kept it in memory restarted.",
		Action:  "Submit the job again, and keep results in the dir or s3 store when they must outlive the process.",
		Runbook: "/guides/jobs/#result-storage"},
	{Code: "payload_too_large", Status: 413, Retry: retryNo, Description: "The request body exceeds server.maxBodyBytes.",
		Action:  "Shrink the body or raise server.maxBodyBytes.",
		Runbook: "/configuration/server/#body-and-header-limits"},
	{Code: "unsupported_media_type", Status: 415, Retry: retryNo, Description: "The request body is not JSON: its Content-Type is neither application/json, a +json type nor text/plain.",
		Action:  "Send the body as application/json.",
		Runbook: "/api/conventions/#requests"},
	{Code: "headers_too_large", Status: 431, Retry: retryNo, Description: "The request carries more header fields than server.maxHeaderCount allows; Go's HTTP server answers 431 itself when the request line and headers exceed server.maxHeaderBytes.",
		Action:  "Send fewer or smaller headers, or raise server.maxHeaderCount / maxHeaderBytes.",
		Runbook: "/configuration/server/#body-and-header-limits"},
	{Code: browser.CodeJSException, Status: 422, Retry: retryNo, Description: "Client supplied JavaScript threw.",
		Action:  "The page's JavaScript threw; details carry the message and stack.",
		Runbook: "/guides/automation/#patterns"},
	{Code: "assertion_failed", Status: 422, Retry: retryNo, Description: "An assert step evaluated to false.",
		Action:  "The assert step was falsy; details carry the value.",
		Runbook: "/guides/automation/#waiting-and-control-flow"},
	{Code: "step_failed", Status: 422, Retry: retryMaybe, Description: "An automation step failed. The answer has the status of the step's own error (422 for a failed assertion or a script exception, 504 for a timeout, 404 for an element that is not there, …); details name the step and carry that error.",
		Action:  "details.step names the failing step and its own error; fix that step or mark it optional.",
		Runbook: "/guides/automation/#a-script"},
	{Code: "rate_limited", Status: 429, Retry: retryYes, Description: "The client exceeded the rate limit.",
		Action:  "Wait Retry-After seconds; raise security.rateLimit for trusted clients.",
		Runbook: "/api/authentication/#rate-limiting"},
	{Code: "too_many_concurrent", Status: 429, Retry: retryLater, Description: "The client already holds its maximum number of browser slots (security.maxConcurrentPerClient).",
		Action:  "Finish or cancel one of this client's running requests; raise security.maxConcurrentPerClient if the client is trusted.",
		Runbook: "/concepts/concurrency-and-limits/#fairness-between-clients"},
	{Code: "idempotency_key_reused", Status: 422, Retry: retryNo, Description: "The Idempotency-Key was already used with a different request body or path.",
		Action:  "A different request reused the key; use a new key per distinct request.",
		Runbook: "/api/conventions/#idempotency-keys"},
	{Code: "deadline_exceeded", Status: 504, Retry: retryMaybe, Description: "A job's deadline passed before it finished (reported in the job document, not as an HTTP status).",
		Action:  "Give the job a later deadline or a larger timeout; check queue latency.",
		Runbook: "/guides/jobs/#scheduling-and-deadlines"},
	{Code: "idempotency_in_progress", Status: 409, Retry: retryYes, Description: "A request with the same Idempotency-Key is still running; retry after it finishes.",
		Action:  "The first request with this key is still running; retry after it finishes.",
		Runbook: "/api/conventions/#idempotency-keys"},
	{Code: browser.CodeLimitExceeded, Status: 429, Retry: retryLater, Description: "A capacity limit (sessions, pages, rules, event subscribers, the job queue) was reached.",
		Action:  "A sessions, pages, rules or queue cap was hit; close what you no longer need or raise the limit.",
		Runbook: "/concepts/concurrency-and-limits/#browser-slots"},
	{Code: "draining", Status: 503, Retry: retryYes, Description: "The instance is draining: readiness is off and no new sessions or jobs are accepted; existing sessions keep working. Retry-After says when to try again (elsewhere).",
		Action:  "The instance is shutting down or paused; send new work to another node and retry after Retry-After.",
		Runbook: "/operations/guards-and-breaker/#operating-it"},
	{Code: "insufficient_resources", Status: 503, Retry: retryYes, Description: "A resource guard is tripped (free disk, shared memory or browser memory below the configured threshold); new browser work is refused until it clears. Retry-After is set.",
		Action:  "Free disk, /dev/shm or browser memory is below its threshold; clear space or raise the threshold, then retry.",
		Runbook: "/operations/guards-and-breaker/#resource-guards"},
	{Code: "interrupted", Status: 500, Retry: retryMaybe, Description: "A server restart interrupted the job while it was running and it was not put back on the queue (reported in the job document).",
		Action:  "A restart cut the job; resubmit it.",
		Runbook: "/guides/jobs/#what-survives-a-restart"},
	{Code: "result_too_large", Status: 413, Retry: retryNo, Description: "A job's result is larger than jobs.maxResultBytes (reported in the job document, not as an HTTP status).",
		Action:  "Ask for less (a clip, a lower quality, no metadata) or raise jobs.maxResultBytes.",
		Runbook: "/guides/jobs/#polling"},
	{Code: "result_store_error", Status: 500, Retry: retryMaybe, Description: "The result store could not keep a job's result (reported in the job document, not as an HTTP status).",
		Action:  "Check the store (free space and permissions of jobs.results.dir, the credentials and bucket of s3) and submit the job again.",
		Runbook: "/configuration/jobs/#result-stores"},
	{Code: "quota_exceeded", Status: 429, Retry: retryLater, Description: "The caller's daily or monthly operation quota is exhausted; details name the window and resetAt, Retry-After the seconds until it resets.",
		Action:  "The tenant's daily or monthly quota is used up; wait for resetAt or raise the quota.",
		Runbook: "/guides/tenants-and-quotas/#when-a-window-is-exhausted"},
	{Code: "quota_unavailable", Status: 503, Retry: retryYes, Description: "The quota counter (Redis) is unreachable and the server is configured to fail closed.",
		Action:  "The quota counter (Redis) is unreachable and the server fails closed; restore Redis or set failOpen.",
		Runbook: "/guides/tenants-and-quotas/#where-the-counters-live"},
	{Code: "queue_unavailable", Status: 503, Retry: retryYes, Description: "The shared job queue (jobs.queue.backend redis) is unreachable; retry shortly.",
		Action:  "The shared job queue (Redis) is unreachable; retry shortly and check Redis.",
		Runbook: "/guides/jobs/#several-nodes-one-queue"},
	{Code: "insufficient_scope", Status: 403, Retry: retryNo, Description: "The API key or token does not hold the scope the operation needs (capture, sessions, cdp or admin); details name the required and granted scopes.",
		Action:  "Use a key that holds the scope named in details.required, or grant it.",
		Runbook: "/api/authentication/#scopes"},
	{Code: "tokens_disabled", Status: 501, Retry: retryNo, Description: "Short-lived tokens are disabled (security.tokens.enabled).",
		Action:  "Enable security.tokens or use a key header.",
		Runbook: "/api/authentication/#short-lived-tokens-for-urls"},
	{Code: browser.CodeInternal, Status: 500, Retry: retryMaybe, Description: "Unexpected failure.",
		Action:  "Check the server log with the request id and trace id; report it with both if it repeats.",
		Runbook: "/operations/troubleshooting/#getting-help"},
	{Code: browser.CodeUnsupported, Status: 501, Retry: retryNo, Description: "The feature is disabled or unsupported by the browser.",
		Action:  "The feature is off or missing in this browser build; GET /api/v1/capabilities says which.",
		Runbook: "/api/conventions/#feature-detection"},
	{Code: "evaluate_disabled", Status: 501, Retry: retryNo, Description: "security.disableEvaluate is set and the request carried client supplied JavaScript; scripts registered under security.scripts.dir still run by scriptId.",
		Action:  "Client JavaScript is disabled here; use a registered script id.",
		Runbook: "/configuration/security/#registered-scripts"},
	{Code: "script_not_found", Status: 404, Retry: retryNo, Description: "No script with that id is registered under security.scripts.dir; GET /api/v1/scripts lists them.",
		Action:  "Register the script under security.scripts.dir and reload, or use an id from GET /api/v1/scripts.",
		Runbook: "/configuration/security/#registered-scripts"},
	{Code: "cdp_disabled", Status: 501, Retry: retryNo, Description: "security.disableRawCdp is set.",
		Action:  "Raw CDP is disabled here (security.disableRawCdp).",
		Runbook: "/guides/raw-cdp/#turning-it-off"},
	{Code: browser.CodeNavigationFailed, Status: 502, Retry: retryMaybe, Description: "The browser could not load the page (DNS, TLS, connection errors).",
		Action:  "The browser could not load the page; details.navigation.errorText names the network error. Check DNS, TLS and the proxy; transient errors are worth one retry.",
		Runbook: "/operations/troubleshooting/#captures"},
	{Code: browser.CodeHTTPError, Status: 502, Retry: retryMaybe, Description: "The document responded with an HTTP error and failOnHttpError was set.",
		Action:  "The document answered 4xx/5xx and failOnHttpError was set; drop the flag to render error pages.",
		Runbook: "/concepts/navigation/#the-navigation-result"},
	{Code: browser.CodeBrowserUnavailable, Status: 503, Retry: retryYes, Description: "No browser process or slot is available.",
		Action:  "No slot came free within security.queueTimeout or no browser is healthy; retry after Retry-After, add capacity or lower per-request work.",
		Runbook: "/concepts/concurrency-and-limits/#browser-slots"},
	{Code: browser.CodeTooManyRedirects, Status: 502, Retry: retryNo, Description: "The document request followed more redirects than limits.maxRedirects allows; details carry the last URL, the count and the chain.",
		Action:  "The redirect chain exceeded limits.maxRedirects; details list the hops.",
		Runbook: "/configuration/limits/#egress-controls"},
	{Code: browser.CodeResourceTooLarge, Status: 502, Retry: retryNo, Description: "The document declared or streamed a body larger than limits.maxResourceBytes; details carry url, bytes and limit. Oversized sub-resources are refused without failing the operation.",
		Action:  "The document is larger than limits.maxResourceBytes; raise the limit for this deployment or render another page.",
		Runbook: "/configuration/limits/#egress-controls"},
	{Code: browser.CodeCaptureTooLarge, Status: 413, Retry: retryNo, Description: "A document that has to be held in memory (base64 or JSON output, metadata, info, a merge, a batch) is larger than limits.maxResponseBodyBytes; details carry limit and limitName. Binary output without metadata and info is sent as it is read and has no such limit.",
		Action:  "Ask for binary output without metadata and info, which is sent as it is read and has no size limit, or raise limits.maxResponseBodyBytes.",
		Runbook: "/configuration/limits/#large-documents"},
	{Code: "download_too_large", Status: 413, Retry: retryNo, Description: "A downloaded file is larger than limits.maxDownloadBytes and is not sent through the API.",
		Action:  "Raise limits.maxDownloadBytes for this deployment, or fetch the file from its own URL.",
		Runbook: "/guides/downloads-and-uploads/#downloads"},
	{Code: "image_too_large", Status: 413, Retry: retryNo, Description: "The area that two images are compared over is larger than limits.maxImageDiffPixels allows.",
		Action:  "Compare smaller captures (a clip, or the viewport instead of the full page) or raise limits.maxImageDiffPixels.",
		Runbook: "/guides/visual-comparison/#options"},
	{Code: browser.CodeHostCircuitOpen, Status: 503, Retry: retryYes, Description: "The target host is short-circuited by the circuit breaker (limits.breaker) after repeated failures or by an administrator; details carry host, retryAfterMs, since, trips and lastFailure, and Retry-After is set.",
		Action:  "The target host keeps failing and is short-circuited; wait Retry-After or close the circuit through the admin API.",
		Runbook: "/operations/guards-and-breaker/#circuit-breaker"},
	{Code: browser.CodeTimeout, Status: 504, Retry: retryMaybe, Description: "The operation exceeded its timeout.",
		Action:  "Raise timeout, pick a cheaper waitUntil, or wait for a specific element instead of the whole page.",
		Runbook: "/guides/waiting/#how-timeouts-compose"},
	{Code: browser.CodeProtocol, Status: 500, Retry: retryMaybe, Description: "The DevTools protocol returned an error.",
		Action:  "The DevTools protocol refused the command; details carry its message.",
		Runbook: "/guides/raw-cdp/#page-level"},
	{Code: browser.CodeCanceled, Status: 499, Retry: retryNo, Description: "The client went away, or the job was canceled before it finished.",
		Action:  "The client went away or canceled the job; nothing to retry on the server side.",
		Runbook: "/api/conventions/#time-budget-of-a-request"},
	{Code: "no_nodes", Status: 503, Retry: retryYes, Description: "Answered by surfmonkey proxy: no node is reachable, or every node refused the request.",
		Action:  "Retry after a short wait; /_proxy/status says which nodes are down and why.",
		Runbook: "/deployment/scaling/#surfmonkey-proxy"},
	{Code: "node_unavailable", Status: 503, Retry: retryMaybe, Description: "Answered by surfmonkey proxy: the node that holds the session or job is unreachable.",
		Action:  "Retry when the node is back, or create the session or job again on another node.",
		Runbook: "/deployment/scaling/#surfmonkey-proxy"},
	{Code: "unknown_node", Status: 404, Retry: retryNo, Description: "Answered by surfmonkey proxy: the node named in Surfmonkey-Proxy-Node is not one of its nodes.",
		Action:  "Name a node that /_proxy/status lists, or drop the header.",
		Runbook: "/deployment/scaling/#surfmonkey-proxy"},
	{Code: "upstream_unavailable", Status: 502, Retry: retryMaybe, Description: "Answered by surfmonkey proxy: the node did not answer (connection refused or reset, no answer in time).",
		Action:  "Retry; the proxy marks the node down until its next health probe. A request that creates something may have been carried out, so look before repeating it.",
		Runbook: "/deployment/scaling/#surfmonkey-proxy"},
}

// errorsByCode indexes the table.
var errorsByCode = func() map[string]*errorSpec {
	m := make(map[string]*errorSpec, len(errorTable))
	for i := range errorTable {
		m[errorTable[i].Code] = &errorTable[i]
	}
	return m
}()

// errorCatalogue is the table as the API serves it: in GET /api/v1/reference/error-codes, in the
// reference bundle and in the x-surfmonkey-error-codes extension of the OpenAPI document. Every call
// builds a new slice, so a caller can change what it gets.
func errorCatalogue() []ErrorCodeInfo {
	out := make([]ErrorCodeInfo, len(errorTable))
	for i, e := range errorTable {
		out[i] = ErrorCodeInfo{Code: e.Code, Status: e.Status, Description: e.Description, Retry: e.Retry, Runbook: docsSite + e.Runbook, Action: e.Action}
	}
	return out
}

// runbookFor returns the link to the runbook of a code, for problem documents; it is empty for a code
// that is not in the table.
func runbookFor(code string) string {
	if e, ok := errorsByCode[code]; ok {
		return docsSite + e.Runbook
	}
	return ""
}
