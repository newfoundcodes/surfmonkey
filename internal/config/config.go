// Package config defines the Surfmonkey configuration model and the layered
// loading logic: built-in defaults, then a YAML/JSON file, then environment
// variables (SURFMONKEY_*), then command line flags.
package config

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// EnvPrefix is the prefix of every environment variable Surfmonkey reads.
const EnvPrefix = "SURFMONKEY"

// Duration is a time.Duration that marshals to and from human readable
// strings ("30s", "5m") in YAML, JSON and environment variables.
type Duration time.Duration

// Std returns the value as a time.Duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

// String implements fmt.Stringer.
func (d Duration) String() string { return time.Duration(d).String() }

// MarshalText implements encoding.TextMarshaler.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler. It accepts Go duration
// strings and bare numbers interpreted as milliseconds.
func (d *Duration) UnmarshalText(text []byte) error {
	s := strings.TrimSpace(string(text))
	if s == "" {
		*d = 0
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		var ms float64
		if _, scanErr := fmt.Sscanf(s, "%g", &ms); scanErr != nil {
			return fmt.Errorf("invalid duration %q: %w", s, err)
		}
		v = time.Duration(ms * float64(time.Millisecond))
	}
	if v < 0 {
		return fmt.Errorf("duration %q must not be negative", s)
	}
	*d = Duration(v)
	return nil
}

// MarshalJSON implements json.Marshaler.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON implements json.Unmarshaler.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		return d.UnmarshalText([]byte(s))
	}
	var ms float64
	if err := json.Unmarshal(b, &ms); err != nil {
		return fmt.Errorf("invalid duration %s", string(b))
	}
	*d = Duration(time.Duration(ms * float64(time.Millisecond)))
	return nil
}

var tenantNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

var (
	keyNameRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$`)
	keyHashRe    = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	nodeNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	cookieNameRe = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_` + "`" + `|~-]+$`)
)

// hostRuleRe validates Chromium --host-resolver-rules entries.
//
// Chromium reads the flag as rules separated by commas and words separated by white space, so a word may
// hold neither: a comma inside a rule would end it and start another one nobody validated.
var hostRuleRe = regexp.MustCompile(`(?i)^(MAP[ \t]+[^\s,[:cntrl:]]+[ \t]+[^\s,[:cntrl:]]+|EXCLUDE[ \t]+[^\s,[:cntrl:]]+)$`)

// ValidHostRule reports whether a browser.hostRules entry has the form Chromium takes: MAP host target[:port]
// or EXCLUDE pattern.
func ValidHostRule(rule string) bool {
	return hostRuleRe.MatchString(strings.TrimSpace(rule))
}

// HostRulesFlag is the value of the --host-resolver-rules flag for the configured rules.
func HostRulesFlag(rules []string) string {
	trimmed := make([]string, len(rules))
	for i, r := range rules {
		trimmed[i] = strings.TrimSpace(r)
	}
	return strings.Join(trimmed, ", ")
}

// Config is the root configuration document.
type Config struct {
	Profile   string          `yaml:"profile" json:"profile" env:"PROFILE" flag:"profile" enum:"development,production" doc:"Preset of settings: development (pages on localhost can be opened, debug logging, no key needed) or production (the hardening checklist, JSON logs, an audit trail, no anonymous access). It sits under the configuration file, the environment and flags, so each of them overrides what it sets; surfmonkey config profiles lists the values."`
	DataDir   string          `yaml:"dataDir" json:"dataDir" env:"DATA_DIR" flag:"data-dir" fspath:"dir" doc:"Directory for state that outlives a process: the job database and session snapshots. Defaults to the per-user state directory (~/.local/state/surfmonkey on Linux, ~/Library/Application Support/surfmonkey on macOS, %LocalAppData%\\surfmonkey\\state on Windows)."`
	Server    ServerConfig    `yaml:"server" json:"server" doc:"HTTP server settings."`
	Browser   BrowserConfig   `yaml:"browser" json:"browser" doc:"Chromium process and pool settings."`
	Sessions  SessionsConfig  `yaml:"sessions" json:"sessions" doc:"Stateful browser session settings."`
	Security  SecurityConfig  `yaml:"security" json:"security" doc:"Authentication, URL policy and rate limiting."`
	Limits    LimitsConfig    `yaml:"limits" json:"limits" doc:"Hard limits that protect the server."`
	Jobs      JobsConfig      `yaml:"jobs" json:"jobs" doc:"Asynchronous job queue settings."`
	Cache     CacheConfig     `yaml:"cache" json:"cache" doc:"Optional cache of the results of one-shot requests, for read-heavy use that tolerates stale pages."`
	Logging   LoggingConfig   `yaml:"logging" json:"logging" doc:"Logging settings."`
	Metrics   MetricsConfig   `yaml:"metrics" json:"metrics" doc:"Prometheus metrics settings."`
	Telemetry TelemetryConfig `yaml:"telemetry" json:"telemetry" doc:"Tracing and profiling."`
	Docs      DocsConfig      `yaml:"docs" json:"docs" doc:"Embedded API documentation settings."`
}

// ServerConfig configures the HTTP listener.
type ServerConfig struct {
	Host               string            `yaml:"host" json:"host" env:"HOST" flag:"host" doc:"Interface to bind. Use 0.0.0.0 to listen on all interfaces."`
	Port               int               `yaml:"port" json:"port" env:"PORT" flag:"port" min:"0" max:"65535" doc:"TCP port to listen on."`
	PublicURL          string            `yaml:"publicUrl" json:"publicUrl" env:"PUBLIC_URL" flag:"public-url" doc:"Externally reachable base URL, used in the OpenAPI document and job callbacks."`
	ReadTimeout        Duration          `yaml:"readTimeout" json:"readTimeout" env:"READ_TIMEOUT" flag:"read-timeout" doc:"Maximum duration for reading the entire request."`
	WriteTimeout       Duration          `yaml:"writeTimeout" json:"writeTimeout" env:"WRITE_TIMEOUT" flag:"write-timeout" doc:"Maximum duration before timing out writes of the response. Zero disables it (recommended for long-running operations and SSE)."`
	IdleTimeout        Duration          `yaml:"idleTimeout" json:"idleTimeout" env:"IDLE_TIMEOUT" flag:"idle-timeout" doc:"Maximum time to wait for the next request on a keep-alive connection."`
	ShutdownTimeout    Duration          `yaml:"shutdownTimeout" json:"shutdownTimeout" env:"SHUTDOWN_TIMEOUT" flag:"shutdown-timeout" doc:"Grace period for in-flight requests during shutdown."`
	DrainDelay         Duration          `yaml:"drainDelay" json:"drainDelay" env:"DRAIN_DELAY" flag:"drain-delay" doc:"On SIGTERM, how long to keep serving after the readiness probe starts failing before the listener closes, so load balancers notice the instance is leaving. New sessions are refused during the delay."`
	SessionHandoff     Duration          `yaml:"sessionHandoff" json:"sessionHandoff" env:"SESSION_HANDOFF" flag:"session-handoff" doc:"On SIGTERM, after the drain delay, how long to wait for open sessions to end before they are closed. Zero closes them right away."`
	DrainGracePeriod   Duration          `yaml:"drainGracePeriod" json:"drainGracePeriod" env:"DRAIN_GRACE_PERIOD" flag:"drain-grace-period" doc:"Default grace period of POST /api/v1/admin/drain when the request names none."`
	RequestTimeout     Duration          `yaml:"requestTimeout" json:"requestTimeout" env:"REQUEST_TIMEOUT" flag:"request-timeout" doc:"Default time budget for a browser operation when the request does not specify one."`
	MaxBodyBytes       int64             `yaml:"maxBodyBytes" json:"maxBodyBytes" env:"MAX_BODY_BYTES" flag:"max-body-bytes" doc:"Maximum accepted request body size in bytes."`
	MaxHeaderBytes     int               `yaml:"maxHeaderBytes" json:"maxHeaderBytes" env:"MAX_HEADER_BYTES" flag:"max-header-bytes" min:"4096" doc:"Maximum size of a request's line and headers together; larger requests are refused with 431 before a handler runs."`
	MaxHeaderCount     int               `yaml:"maxHeaderCount" json:"maxHeaderCount" env:"MAX_HEADER_COUNT" flag:"max-header-count" min:"8" doc:"Maximum number of header fields in a request (431 beyond it)."`
	StreamWriteTimeout Duration          `yaml:"streamWriteTimeout" json:"streamWriteTimeout" env:"STREAM_WRITE_TIMEOUT" flag:"stream-write-timeout" doc:"Deadline for each write of a streaming response (events, screencasts, NDJSON batches): a client that stops reading is disconnected after this long instead of holding the connection and its page open. Zero disables it."`
	TrustedProxies     []string          `yaml:"trustedProxies" json:"trustedProxies" env:"TRUSTED_PROXIES" flag:"trusted-proxies" doc:"CIDR ranges of reverse proxies whose X-Forwarded-For header is trusted."`
	NodeName           string            `yaml:"nodeName" json:"nodeName" env:"NODE_NAME" flag:"node-name" doc:"Name of this instance, sent as the Surfmonkey-Node header on every response and reported in session, job and health documents, so load balancers and surfmonkey proxy can route session requests to the node that holds the session. Defaults to the host name." example:"render-2"`
	Affinity           AffinityConfig    `yaml:"affinity" json:"affinity" doc:"Session affinity cookie for cookie-aware load balancers."`
	TLS                TLSConfig         `yaml:"tls" json:"tls" doc:"TLS termination settings."`
	CORS               CORSConfig        `yaml:"cors" json:"cors" doc:"Cross-Origin Resource Sharing settings."`
	Compression        CompressionConfig `yaml:"compression" json:"compression" doc:"Response compression for text and JSON bodies."`
	Idempotency        IdempotencyConfig `yaml:"idempotency" json:"idempotency" doc:"Replay protection for POST requests carrying an Idempotency-Key header."`
}

// AffinityConfig emits a cookie naming the node that holds a session, so
// cookie-aware load balancers (nginx sticky route, HAProxy cookie, Traefik
// sticky.cookie, Kubernetes ingress session-cookie annotations) send the
// following requests of a browser client to the same instance. API clients
// that do not keep cookies use the Surfmonkey-Node header or surfmonkey
// proxy instead.
type AffinityConfig struct {
	Cookie   string   `yaml:"cookie" json:"cookie" env:"COOKIE" flag:"cookie" doc:"Cookie name; empty disables the cookie. The value is the node name. Set on session creation and on every session-scoped response." example:"surfmonkey_node"`
	Path     string   `yaml:"path" json:"path" env:"PATH" flag:"path" doc:"Cookie path."`
	Secure   bool     `yaml:"secure" json:"secure" env:"SECURE" flag:"secure" doc:"Set the Secure attribute (HTTPS only)."`
	MaxAge   Duration `yaml:"maxAge" json:"maxAge" env:"MAX_AGE" flag:"max-age" doc:"Cookie lifetime; zero makes it a browser-session cookie."`
	SameSite string   `yaml:"sameSite" json:"sameSite" env:"SAME_SITE" flag:"same-site" enum:"lax,strict,none" doc:"SameSite attribute: lax, strict or none (none requires secure)."`
}

// CompressionConfig controls gzip/brotli response encoding.
type CompressionConfig struct {
	Enabled  bool `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Compress JSON, text, HTML, XML, SVG and JavaScript responses when the client sends Accept-Encoding (gzip or br). Images, PDFs, videos and event streams are never compressed."`
	MinBytes int  `yaml:"minBytes" json:"minBytes" env:"MIN_BYTES" flag:"min-bytes" doc:"Bodies smaller than this are sent uncompressed."`
	Level    int  `yaml:"level" json:"level" env:"LEVEL" flag:"level" doc:"Compression level 1 (fastest) to 9 (smallest); applies to gzip and, scaled, to brotli."`
}

// CacheableOperations are the one-shot operations whose results the render cache can keep, named by their path
// after /api/v1 (the GET and the POST of one path share a name). They only read the page they open, so a
// result is a fair answer to the same request later. The other one-shot operations are left out on purpose:
// evaluate, automate, fetch and compare act on pages or on the world; cookies, console, har and performance
// report what happened during this load, which is the thing a cache would hide; render can return any of
// those; record films a stretch of time; pdf/merge and pdf/info take documents and not pages. Everything that
// uses a session is never cached.
var CacheableOperations = []string{
	"accessibility", "content", "extract", "find", "forms", "headings", "images", "info", "links",
	"metadata", "mhtml", "pdf", "query", "screenshot", "seo", "structured-data", "tables", "text",
}

// CacheConfig controls the render cache: a copy of the answer to a one-shot request, kept in memory for a
// while and handed out again to a request that is the same in everything that can change the answer.
type CacheConfig struct {
	Enabled       bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Keep the answer to a one-shot request for cache.ttl and give it to the next request that is the same, without opening the page again. Off by default: a cached answer shows the page as it was when it was rendered. Requests that name a session or a page, run actions, send a body or keep their page are never cached, and neither are answers to a page that failed or answered 400 or above."`
	TTL           Duration `yaml:"ttl" json:"ttl" env:"TTL" flag:"ttl" doc:"How long a stored answer is given out. A hit does not extend it. A request can ask for a fresher one with Cache-Control: max-age=N or no-cache."`
	MaxEntries    int      `yaml:"maxEntries" json:"maxEntries" env:"MAX_ENTRIES" flag:"max-entries" min:"1" doc:"Most answers kept at the same time; the one used longest ago is dropped first."`
	MaxBytes      int64    `yaml:"maxBytes" json:"maxBytes" env:"MAX_BYTES" flag:"max-bytes" min:"1" doc:"Most memory the kept answers may take together; the ones used longest ago are dropped first."`
	MaxEntryBytes int64    `yaml:"maxEntryBytes" json:"maxEntryBytes" env:"MAX_ENTRY_BYTES" flag:"max-entry-bytes" min:"1" doc:"Answers larger than this are sent as usual and not kept (a long PDF is not held in memory to be offered again)."`
	Operations    []string `yaml:"operations" json:"operations" env:"OPERATIONS" flag:"operations" itemEnum:"accessibility,content,extract,find,forms,headings,images,info,links,metadata,mhtml,pdf,query,screenshot,seo,structured-data,tables,text" doc:"One-shot operations whose answers are kept, by their path after /api/v1 (screenshot covers POST and GET). Default: every operation that only reads a page."`
}

// IdempotencyConfig controls the Idempotency-Key replay cache.
type IdempotencyConfig struct {
	Enabled      bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Honour Idempotency-Key on session, page, job and batch creation: a repeated key returns the stored response instead of running the request again."`
	TTL          Duration `yaml:"ttl" json:"ttl" env:"TTL" flag:"ttl" doc:"How long a stored response can be replayed."`
	MaxEntries   int      `yaml:"maxEntries" json:"maxEntries" env:"MAX_ENTRIES" flag:"max-entries" doc:"Maximum keys kept in memory; the oldest are evicted first."`
	MaxBodyBytes int      `yaml:"maxBodyBytes" json:"maxBodyBytes" env:"MAX_BODY_BYTES" flag:"max-body-bytes" doc:"Responses larger than this are not stored (the request still runs; a replay re-executes it)."`
}

// Addr returns the host:port the server binds to.
func (s ServerConfig) Addr() string { return net.JoinHostPort(s.Host, fmt.Sprint(s.Port)) }

// TLSConfig configures HTTPS.
type TLSConfig struct {
	Enabled    bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Serve HTTPS instead of HTTP."`
	CertFile   string   `yaml:"certFile" json:"certFile" env:"CERT_FILE" flag:"cert-file" fspath:"file" doc:"Path to the PEM encoded certificate chain."`
	KeyFile    string   `yaml:"keyFile" json:"keyFile" env:"KEY_FILE" flag:"key-file" fspath:"file" doc:"Path to the PEM encoded private key."`
	MinVersion string   `yaml:"minVersion" json:"minVersion" env:"MIN_VERSION" flag:"min-version" enum:"1.2,1.3" doc:"Lowest TLS version accepted: 1.2 or 1.3."`
	ClientCAs  []string `yaml:"clientCAs" json:"clientCAs" env:"CLIENT_CAS" flag:"client-cas" fspath:"file" doc:"PEM files (bundles allowed) with the authorities client certificates must chain to. Setting any turns on mutual TLS: connections without a valid client certificate are refused unless clientAuth is optional."`
	ClientAuth string   `yaml:"clientAuth" json:"clientAuth" env:"CLIENT_AUTH" flag:"client-auth" enum:"require,optional" doc:"require (default with clientCAs): every connection must present a certificate signed by one of the clientCAs; optional: a certificate is verified when presented and the connection is accepted without one."`
}

// ScriptsConfig points at the directory of pre-registered scripts.
type ScriptsConfig struct {
	Dir string `yaml:"dir" json:"dir" env:"DIR" flag:"dir" fspath:"dir" doc:"Directory of *.js files. The file name without .js is the script id (letters, digits, dot, underscore, hyphen); the first comment line is its description. Scripts are read at start and again on SIGHUP or POST /api/v1/admin/reload. A file may hold an expression, statements or a function (functions take the request's args)."`
}

// EgressConfig controls what the browser sends to third parties.
type EgressConfig struct {
	ThirdPartyCredentials bool `yaml:"thirdPartyCredentials" json:"thirdPartyCredentials" env:"THIRD_PARTY_CREDENTIALS" flag:"third-party-credentials" doc:"Send client supplied credentials to sites other than the one a navigation was addressed to. When false, requests and redirects to another registrable domain go without the Authorization, Proxy-Authorization and Cookie headers the client set, and HTTP authentication challenges from third parties are cancelled instead of answered with the page's credentials."`
}

// ClientCertConfig maps a verified client certificate to an identity, so
// mutual TLS can replace API keys for services that already carry
// certificates (service meshes, SPIFFE). A request that presents a key
// still authenticates with the key; the certificate is then transport
// security only.
type ClientCertConfig struct {
	Name     string   `yaml:"name" json:"name" doc:"Identity name used in the audit log and listings."`
	Subjects []string `yaml:"subjects" json:"subjects" doc:"Patterns matched against the certificate's subject common name, DNS and URI subject alternative names (globs such as *.render.svc or spiffe://cluster/ns/render/*)."`
	Scopes   []string `yaml:"scopes" json:"scopes" itemEnum:"capture,sessions,cdp,admin" doc:"capture, sessions, cdp, admin; empty = capture and sessions."`
	Tenant   string   `yaml:"tenant" json:"tenant" doc:"Tenant the identity belongs to."`
}

// CORSConfig configures CORS handling.
type CORSConfig struct {
	Enabled          bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Enable CORS headers."`
	AllowedOrigins   []string `yaml:"allowedOrigins" json:"allowedOrigins" env:"ALLOWED_ORIGINS" flag:"allowed-origins" doc:"Origins allowed to call the API. Use * for any origin."`
	AllowedMethods   []string `yaml:"allowedMethods" json:"allowedMethods" env:"ALLOWED_METHODS" flag:"allowed-methods" doc:"HTTP methods allowed for cross-origin requests."`
	AllowedHeaders   []string `yaml:"allowedHeaders" json:"allowedHeaders" env:"ALLOWED_HEADERS" flag:"allowed-headers" doc:"Request headers allowed for cross-origin requests."`
	ExposedHeaders   []string `yaml:"exposedHeaders" json:"exposedHeaders" env:"EXPOSED_HEADERS" flag:"exposed-headers" doc:"Response headers exposed to browsers."`
	AllowCredentials bool     `yaml:"allowCredentials" json:"allowCredentials" env:"ALLOW_CREDENTIALS" flag:"allow-credentials" doc:"Allow credentials on cross-origin requests."`
	MaxAge           Duration `yaml:"maxAge" json:"maxAge" env:"MAX_AGE" flag:"max-age" doc:"How long browsers may cache preflight responses."`
}

// BrowserConfig configures the Chromium processes.
type BrowserConfig struct {
	Source                  string         `yaml:"source" json:"source" env:"SOURCE" flag:"source" enum:"auto,bundled,system" doc:"Which browser to run: auto uses the Chromium build embedded in the Surfmonkey binary when present and falls back to a system installation; bundled requires the embedded browser; system only uses browser.path or an installed browser."`
	Path                    string         `yaml:"path" json:"path" env:"PATH" flag:"path" fspath:"file" doc:"Path to a Chromium/Chrome executable. Selects a system browser instead of the embedded one when set; auto-detected when empty and no browser is embedded."`
	BundleDir               string         `yaml:"bundleDir" json:"bundleDir" env:"BUNDLE_DIR" flag:"bundle-dir" fspath:"dir" doc:"Directory the embedded browser is unpacked into on first start. Defaults to the per user cache directory (for example ~/.cache/surfmonkey/browser)."`
	CleanOnStart            bool           `yaml:"cleanOnStart" json:"cleanOnStart" env:"CLEAN_ON_START" flag:"clean-on-start" doc:"After a successful start, remove temporary unpack directories older than an hour left behind by interrupted starts (bundleDir/.tmp-*). Other browser versions are kept; surfmonkey browser clean removes those."`
	Headless                bool           `yaml:"headless" json:"headless" env:"HEADLESS" flag:"headless" doc:"Run the browser without a visible window. The embedded chrome-headless-shell cannot show a window: with headless=false a system browser is used when one is installed, otherwise start-up fails with a hint."`
	NoSandbox               bool           `yaml:"noSandbox" json:"noSandbox" env:"NO_SANDBOX" flag:"no-sandbox" doc:"Disable the Chromium sandbox (required when running as root, e.g. in containers)."`
	SandboxFallback         bool           `yaml:"sandboxFallback" json:"sandboxFallback" env:"SANDBOX_FALLBACK" flag:"sandbox-fallback" doc:"Linux only: when the browser fails to start with the sandbox enabled (running as root, user namespaces restricted), or exits within seconds of starting, retry once without it. The fallback is logged and reported by the system endpoints."`
	DisableGPU              bool           `yaml:"disableGpu" json:"disableGpu" env:"DISABLE_GPU" flag:"disable-gpu" doc:"Disable GPU hardware acceleration."`
	IgnoreCertificateErrors bool           `yaml:"ignoreCertificateErrors" json:"ignoreCertificateErrors" env:"IGNORE_CERTIFICATE_ERRORS" flag:"ignore-certificate-errors" doc:"Ignore TLS certificate errors for all pages."`
	Args                    []string       `yaml:"args" json:"args" env:"ARGS" flag:"args" doc:"Additional command line switches passed to Chromium (e.g. --lang=en-US). A --disable-features entry adds to the default list instead of replacing it."`
	Hardened                bool           `yaml:"hardened" json:"hardened" env:"HARDENED" flag:"hardened" doc:"Run Chromium with the server hardening profile: no traffic the browser starts on its own (component, variations and optimisation-hint downloads, field trials, media routing, crash and domain-reliability reports, network-time and safe-browsing lookups), no local integrations (background mode, speech, printing, cloud import, keychains) and no prompts; device APIs (WebUSB, WebHID, WebBluetooth, Web Serial, WebNFC, WebAuthn, FedCM) and advertising APIs (Topics, FLEDGE, attribution reporting, shared storage) are turned off. Pages render exactly as before. surfmonkey browser flags prints the switches."`
	Env                     []string       `yaml:"env" json:"env" env:"ENV" flag:"env" doc:"Additional environment variables for the Chromium process (KEY=VALUE)."`
	UserDataDir             string         `yaml:"userDataDir" json:"userDataDir" env:"USER_DATA_DIR" flag:"user-data-dir" fspath:"dir" doc:"Profile directory. A temporary directory is used when empty."`
	DownloadDir             string         `yaml:"downloadDir" json:"downloadDir" env:"DOWNLOAD_DIR" flag:"download-dir" fspath:"dir" doc:"Directory where page downloads are stored. A temporary directory is used when empty."`
	Proxy                   string         `yaml:"proxy" json:"proxy" env:"PROXY" flag:"proxy" secret:"true" doc:"Default proxy server (e.g. http://proxy:3128 or socks5://proxy:1080). Accepts file: and exec: providers because the URL may carry credentials."`
	ProxyBypass             string         `yaml:"proxyBypass" json:"proxyBypass" env:"PROXY_BYPASS" flag:"proxy-bypass" doc:"Comma separated hosts that bypass the proxy."`
	Language                string         `yaml:"language" json:"language" env:"LANGUAGE" flag:"language" doc:"Default Accept-Language value."`
	UserAgent               string         `yaml:"userAgent" json:"userAgent" env:"USER_AGENT" flag:"user-agent" doc:"Default User-Agent override. The browser default is used when empty."`
	PoolSize                int            `yaml:"poolSize" json:"poolSize" env:"POOL_SIZE" flag:"pool-size" min:"1" max:"64" doc:"Number of Chromium processes started up front and kept running (the pool's minimum)."`
	MaxPoolSize             int            `yaml:"maxPoolSize" json:"maxPoolSize" env:"MAX_POOL_SIZE" flag:"max-pool-size" min:"0" max:"256" doc:"Upper bound for the pool: when every process is at maxPagesPerBrowser, extra processes are started on demand up to this many. Zero or poolSize keeps the pool fixed."`
	IdleRetireAfter         Duration       `yaml:"idleRetireAfter" json:"idleRetireAfter" env:"IDLE_RETIRE_AFTER" flag:"idle-retire-after" doc:"Processes started on demand are stopped again after being idle (no open pages) for this long."`
	RecycleAfterPages       int            `yaml:"recycleAfterPages" json:"recycleAfterPages" env:"RECYCLE_AFTER_PAGES" flag:"recycle-after-pages" doc:"Restart a browser process after it opened this many pages. Zero disables recycling."`
	RecycleAfter            Duration       `yaml:"recycleAfter" json:"recycleAfter" env:"RECYCLE_AFTER" flag:"recycle-after" doc:"Restart a browser process once it is older than this. The process stops taking new pages and is replaced when its last page closes. Zero disables age based recycling."`
	MaxRSSMB                int            `yaml:"maxRssMb" json:"maxRssMb" env:"MAX_RSS_MB" flag:"max-rss-mb" doc:"Restart a browser process whose process tree (browser, renderers, GPU) uses more resident memory than this many MiB. Checked every few seconds; the process drains first. Linux only, zero disables."`
	HostRules               []string       `yaml:"hostRules" json:"hostRules" env:"HOST_RULES" flag:"host-rules" doc:"Chromium host resolver rules applied to every page, e.g. MAP staging.example.com 10.0.0.5, MAP *.test 127.0.0.1:8080, EXCLUDE localhost. Lets pages resolve names without touching DNS." example:"[\"MAP app.local 127.0.0.1\"]"`
	StartupTimeout          Duration       `yaml:"startupTimeout" json:"startupTimeout" env:"STARTUP_TIMEOUT" flag:"startup-timeout" doc:"Maximum time to wait for a browser process to become ready."`
	RestartBackoff          Duration       `yaml:"restartBackoff" json:"restartBackoff" env:"RESTART_BACKOFF" flag:"restart-backoff" doc:"Delay before restarting a crashed browser process."`
	DefaultViewport         ViewportConfig `yaml:"defaultViewport" json:"defaultViewport" doc:"Viewport applied to new pages unless the request overrides it."`
	DefaultTimezone         string         `yaml:"defaultTimezone" json:"defaultTimezone" env:"DEFAULT_TIMEZONE" flag:"default-timezone" doc:"IANA timezone applied to new pages. Browser default when empty."`
	DefaultLocale           string         `yaml:"defaultLocale" json:"defaultLocale" env:"DEFAULT_LOCALE" flag:"default-locale" doc:"Locale applied to new pages. Browser default when empty."`
	BlockedURLs             []string       `yaml:"blockedUrls" json:"blockedUrls" env:"BLOCKED_URLS" flag:"blocked-urls" doc:"URL patterns blocked on every page (Chromium wildcard syntax)."`
	MaxPagesPerBrowser      int            `yaml:"maxPagesPerBrowser" json:"maxPagesPerBrowser" env:"MAX_PAGES_PER_BROWSER" flag:"max-pages-per-browser" doc:"Maximum simultaneously open pages per browser process."`
	WarmPages               int            `yaml:"warmPages" json:"warmPages" env:"WARM_PAGES" flag:"warm-pages" min:"0" max:"16" doc:"Blank pages kept ready in each of the pool's browser processes, every one in a browser context of its own. A one-shot request takes one instead of creating its context and page and setting them up, which takes about 40 ms off the request with the embedded browser (a little over half of that on a machine with two cores, which also makes the next ready page while the request runs); the context is thrown away with the request, so nothing carries over from one request to the next. A ready page is a renderer process, about 12 MB with the embedded browser and 35 MB with a full Chromium, and comes on top of maxPagesPerBrowser. Zero keeps no page ready."`
}

// ViewportConfig is the default viewport.
type ViewportConfig struct {
	Width             int     `yaml:"width" json:"width" env:"WIDTH" flag:"width" doc:"Viewport width in CSS pixels."`
	Height            int     `yaml:"height" json:"height" env:"HEIGHT" flag:"height" doc:"Viewport height in CSS pixels."`
	DeviceScaleFactor float64 `yaml:"deviceScaleFactor" json:"deviceScaleFactor" env:"DEVICE_SCALE_FACTOR" flag:"device-scale-factor" doc:"Device pixel ratio."`
	Mobile            bool    `yaml:"mobile" json:"mobile" env:"MOBILE" flag:"mobile" doc:"Emulate a mobile viewport (meta viewport, overlay scrollbars)."`
}

// SessionsConfig configures stateful sessions.
type SessionsConfig struct {
	Max                      int                      `yaml:"max" json:"max" env:"MAX" flag:"max" doc:"Maximum number of concurrently alive sessions."`
	DefaultTTL               Duration                 `yaml:"defaultTtl" json:"defaultTtl" env:"DEFAULT_TTL" flag:"default-ttl" doc:"Idle time after which a session is reaped unless the client specifies a TTL."`
	MaxTTL                   Duration                 `yaml:"maxTtl" json:"maxTtl" env:"MAX_TTL" flag:"max-ttl" doc:"Upper bound for client requested TTLs."`
	MaxPagesPerSession       int                      `yaml:"maxPagesPerSession" json:"maxPagesPerSession" env:"MAX_PAGES_PER_SESSION" flag:"max-pages-per-session" doc:"Maximum pages (tabs) per session."`
	ReapInterval             Duration                 `yaml:"reapInterval" json:"reapInterval" env:"REAP_INTERVAL" flag:"reap-interval" doc:"How often expired sessions are collected."`
	MaxConsoleEntries        int                      `yaml:"maxConsoleEntries" json:"maxConsoleEntries" env:"MAX_CONSOLE_ENTRIES" flag:"max-console-entries" doc:"Console messages buffered per page."`
	MaxNetworkEntries        int                      `yaml:"maxNetworkEntries" json:"maxNetworkEntries" env:"MAX_NETWORK_ENTRIES" flag:"max-network-entries" doc:"Network requests buffered per page."`
	MaxWebSocketFrames       int                      `yaml:"maxWebSocketFrames" json:"maxWebSocketFrames" env:"MAX_WEBSOCKET_FRAMES" flag:"max-websocket-frames" doc:"WebSocket frames buffered per connection; older frames are dropped first."`
	MaxWebSocketPayloadBytes int                      `yaml:"maxWebSocketPayloadBytes" json:"maxWebSocketPayloadBytes" env:"MAX_WEBSOCKET_PAYLOAD_BYTES" flag:"max-websocket-payload-bytes" doc:"Bytes kept per WebSocket frame payload; longer payloads are truncated and flagged."`
	MaxDialogEntries         int                      `yaml:"maxDialogEntries" json:"maxDialogEntries" env:"MAX_DIALOG_ENTRIES" flag:"max-dialog-entries" doc:"Dialog records buffered per page."`
	MaxEventSubscribers      int                      `yaml:"maxEventSubscribers" json:"maxEventSubscribers" env:"MAX_EVENT_SUBSCRIBERS" flag:"max-event-subscribers" doc:"Maximum concurrent SSE subscribers per page."`
	EventBufferSize          int                      `yaml:"eventBufferSize" json:"eventBufferSize" env:"EVENT_BUFFER_SIZE" flag:"event-buffer-size" doc:"Buffered events per SSE subscriber before slow clients drop events."`
	Persistence              SessionPersistenceConfig `yaml:"persistence" json:"persistence" doc:"Snapshot sessions at shutdown and restore them at start."`
}

// SessionPersistenceConfig makes sessions survive a restart, best effort:
// at shutdown (and optionally on an interval) every session's cookies, web
// storage, open page URLs and emulation are written to a JSON file in the
// data directory; at start the sessions come back with the same ids, TTLs
// and pages. Pages reopen at their last URL but their in-page state
// (scroll, form input, JavaScript) does not. The file holds credentials in
// the clear (cookies, proxy passwords), which is why this is opt-in and the
// file is created with mode 0600.
type SessionPersistenceConfig struct {
	Enabled               bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Write a snapshot of every session at shutdown and restore it at start."`
	Path                  string   `yaml:"path" json:"path" env:"PATH" flag:"path" fspath:"file" doc:"Snapshot file (default <dataDir>/sessions.json)."`
	Interval              Duration `yaml:"interval" json:"interval" env:"INTERVAL" flag:"interval" doc:"Also snapshot periodically so a crash loses at most this much (0 = only at shutdown)."`
	RestorePages          bool     `yaml:"restorePages" json:"restorePages" env:"RESTORE_PAGES" flag:"restore-pages" doc:"Reopen pages at their last URL; otherwise they come back blank with their ids."`
	NavigateTimeout       Duration `yaml:"navigateTimeout" json:"navigateTimeout" env:"NAVIGATE_TIMEOUT" flag:"navigate-timeout" doc:"Time budget per page reopened at start and per session's storage export at shutdown."`
	IncludeSessionStorage bool     `yaml:"includeSessionStorage" json:"includeSessionStorage" env:"INCLUDE_SESSION_STORAGE" flag:"include-session-storage" doc:"Also capture sessionStorage of open pages."`
}

// SecurityConfig configures authentication and abuse protection.
type SecurityConfig struct {
	APIKeys                []string           `yaml:"apiKeys" json:"apiKeys" env:"API_KEYS" flag:"api-keys" secret:"true" doc:"API keys accepted for regular endpoints. Anonymous access is allowed when empty. Entries may be file:<path> or exec:<command> providers."`
	AdminKeys              []string           `yaml:"adminKeys" json:"adminKeys" env:"ADMIN_KEYS" flag:"admin-keys" secret:"true" doc:"API keys accepted for admin endpoints. Falls back to apiKeys when empty. Entries may be file:<path> or exec:<command> providers."`
	APIKeyHeader           string             `yaml:"apiKeyHeader" json:"apiKeyHeader" env:"API_KEY_HEADER" flag:"api-key-header" doc:"Header carrying the API key. Authorization: Bearer is always accepted too."`
	AllowQueryKey          bool               `yaml:"allowQueryKey" json:"allowQueryKey" env:"ALLOW_QUERY_KEY" flag:"allow-query-key" doc:"Deprecated: also accept long-lived API keys as the api_key query parameter. Mint short-lived tokens (POST /api/v1/auth/tokens) and pass them as ?token= instead; they are always accepted in URLs."`
	DisableAdminAPI        bool               `yaml:"disableAdminApi" json:"disableAdminApi" env:"DISABLE_ADMIN_API" flag:"disable-admin-api" doc:"Do not register the /api/v1/admin endpoints."`
	DisableRawCDP          bool               `yaml:"disableRawCdp" json:"disableRawCdp" env:"DISABLE_RAW_CDP" flag:"disable-raw-cdp" doc:"Do not register the raw Chrome DevTools Protocol passthrough endpoints."`
	DisableEvaluate        bool               `yaml:"disableEvaluate" json:"disableEvaluate" env:"DISABLE_EVALUATE" flag:"disable-evaluate" doc:"Reject requests that execute client supplied JavaScript. Scripts registered under security.scripts.dir stay available by id."`
	Scripts                ScriptsConfig      `yaml:"scripts" json:"scripts" doc:"JavaScript pre-registered on the server, runnable by id even when client JavaScript is disabled."`
	SecureHeaders          bool               `yaml:"secureHeaders" json:"secureHeaders" env:"SECURE_HEADERS" flag:"secure-headers" doc:"Add defensive HTTP response headers."`
	MaxConcurrentRequests  int                `yaml:"maxConcurrentRequests" json:"maxConcurrentRequests" env:"MAX_CONCURRENT_REQUESTS" flag:"max-concurrent-requests" doc:"Maximum browser operations executed at the same time."`
	MaxConcurrentPerClient int                `yaml:"maxConcurrentPerClient" json:"maxConcurrentPerClient" env:"MAX_CONCURRENT_PER_CLIENT" flag:"max-concurrent-per-client" doc:"Browser slots one client (API key, or IP without keys) may hold at the same time; zero means no cap. Waiting requests are served round-robin between clients either way, so one busy caller cannot starve the others."`
	QueueTimeout           Duration           `yaml:"queueTimeout" json:"queueTimeout" env:"QUEUE_TIMEOUT" flag:"queue-timeout" doc:"How long a request may wait for a free browser slot before 503."`
	URLPolicy              URLPolicyConfig    `yaml:"urlPolicy" json:"urlPolicy" doc:"Rules deciding which URLs pages may open."`
	RateLimit              RateLimitConfig    `yaml:"rateLimit" json:"rateLimit" doc:"Token bucket rate limiting."`
	Quotas                 QuotaConfig        `yaml:"quotas" json:"quotas" doc:"Daily and monthly operation quotas per tenant, API key or client address."`
	Tenants                []TenantConfig     `yaml:"tenants" json:"tenants" doc:"Named API keys with their own defaults, allowed hosts and limits (YAML only). Tenant keys are accepted like apiKeys; sessions and jobs are scoped to the tenant that created them."`
	ClientCertificates     []ClientCertConfig `yaml:"clientCertificates" json:"clientCertificates" doc:"Identities for verified client certificates when server.tls.clientCAs is set (YAML only)."`
	Egress                 EgressConfig       `yaml:"egress" json:"egress" doc:"What leaves the browser towards sites other than the one a request was addressed to."`
	Keys                   []KeyConfig        `yaml:"keys" json:"keys" doc:"Named API keys with scopes, expiry, allowed hosts and optional tenant membership (YAML only). Store the sha256 of a key instead of the key itself with hash; surfmonkey keys hash prints it. Keys created through the admin API live in keysFile instead."`
	KeysFile               string             `yaml:"keysFile" json:"keysFile" env:"KEYS_FILE" flag:"keys-file" fspath:"file" doc:"JSON file holding the keys created, rotated and revoked through /api/v1/admin/keys, plus last-used times (default <dataDir>/keys.json, mode 0600)."`
	KeyRotationGrace       Duration           `yaml:"keyRotationGrace" json:"keyRotationGrace" env:"KEY_ROTATION_GRACE" flag:"key-rotation-grace" doc:"Default time a rotated-out secret stays valid after POST /api/v1/admin/keys/{name}/rotate."`
	Tokens                 TokenConfig        `yaml:"tokens" json:"tokens" doc:"Short-lived signed tokens minted by POST /api/v1/auth/tokens for URLs (EventSource, WebSocket, downloads)."`
}

// QuotaConfig sets operation quotas that apply to every caller unless a
// tenant overrides them. An operation is a one-shot render, a session or
// page creation, a page action, a job submission or one entry of a batch;
// reads of state (listing, status, health) are free. The subject is the
// tenant, else the API key, else the client address. Counters live in
// memory, or in Redis when security.rateLimit.redis is enabled, so every
// replica shares them. Admins are never counted.
type QuotaConfig struct {
	Enabled bool  `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Count browser operations per subject per UTC day and calendar month, report usage in RateLimit headers and answer 429 quota_exceeded above the limits."`
	Daily   int64 `yaml:"daily" json:"daily" env:"DAILY" flag:"daily" doc:"Operations allowed per subject per UTC day (0 = unlimited)."`
	Monthly int64 `yaml:"monthly" json:"monthly" env:"MONTHLY" flag:"monthly" doc:"Operations allowed per subject per calendar month (0 = unlimited)."`
}

// TenantConfig describes one named API client.
type TenantConfig struct {
	Name         string            `yaml:"name" json:"name" doc:"Unique name (letters, digits, dot, dash, underscore); appears in logs, metrics, session and job documents."`
	Keys         []string          `yaml:"keys" json:"keys" secret:"true" doc:"API keys of the tenant; several keys allow rotation. Entries may be file:<path> or exec:<command> providers."`
	Admin        bool              `yaml:"admin" json:"admin" doc:"The tenant's keys may call admin endpoints."`
	Scopes       []string          `yaml:"scopes" json:"scopes" itemEnum:"capture,sessions,cdp" doc:"Scopes of the tenant's own keys (capture, sessions, cdp); empty = capture, sessions and cdp. Named keys that belong to the tenant carry their own scopes."`
	Defaults     TenantDefaults    `yaml:"defaults" json:"defaults" doc:"Values applied to requests that do not set them."`
	AllowedHosts []string          `yaml:"allowedHosts" json:"allowedHosts" doc:"Glob patterns of hosts the tenant may navigate to, checked on top of security.urlPolicy. Empty allows every host the policy allows."`
	Limits       TenantLimits      `yaml:"limits" json:"limits" doc:"Caps for this tenant; zero values inherit the global settings."`
	Metadata     map[string]string `yaml:"metadata" json:"metadata" doc:"Free form labels returned by the admin tenant listing."`
}

// TokenConfig configures short-lived tokens. A token acts as the key that
// minted it for a bounded time, optionally for one session or path only,
// and never carries the admin scope.
type TokenConfig struct {
	Enabled    bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Accept and mint tokens."`
	Secret     string   `yaml:"secret" json:"secret" env:"SECRET" flag:"secret" secret:"true" doc:"HMAC secret the tokens are signed with (32+ random characters); share it between the nodes of a cluster. Generated at start when empty, so tokens then stop working at a restart or on another node."`
	MaxTTL     Duration `yaml:"maxTtl" json:"maxTtl" env:"MAX_TTL" flag:"max-ttl" doc:"Longest lifetime a client may ask for."`
	DefaultTTL Duration `yaml:"defaultTtl" json:"defaultTtl" env:"DEFAULT_TTL" flag:"default-ttl" doc:"Lifetime when the request names none."`
}

// KeyConfig is a named API key in the configuration file. Scopes limit what
// the key may call: capture (one-shot renders, batches, automation, jobs),
// sessions (sessions and pages), cdp (raw DevTools passthrough) and admin.
// A key without scopes gets capture and sessions.
type KeyConfig struct {
	Name         string            `yaml:"name" json:"name" doc:"Unique name (letters, digits, dot, dash, underscore, @); appears in the audit log, metrics and listings."`
	Key          string            `yaml:"key" json:"key" secret:"true" doc:"The secret in the clear (at least 16 characters), or a file:/exec: provider. Prefer hash in committed files."`
	Hash         string            `yaml:"hash" json:"hash" doc:"sha256:<hex> of the secret, as printed by surfmonkey keys hash; the secret itself never has to be on disk." example:"sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"`
	Scopes       []string          `yaml:"scopes" json:"scopes" itemEnum:"capture,sessions,cdp,admin" doc:"capture, sessions, cdp, admin; empty = capture and sessions." example:"[\"capture\",\"sessions\"]"`
	ExpiresAt    *time.Time        `yaml:"expiresAt" json:"expiresAt" doc:"The key stops working at this time (RFC 3339)."`
	AllowedHosts []string          `yaml:"allowedHosts" json:"allowedHosts" doc:"Glob patterns of hosts this key may navigate to, on top of the URL policy and the tenant's list."`
	Tenant       string            `yaml:"tenant" json:"tenant" doc:"Name of the tenant the key belongs to; its defaults, limits, quota and scoping apply."`
	Disabled     bool              `yaml:"disabled" json:"disabled" doc:"Keep the entry but refuse the key."`
	Metadata     map[string]string `yaml:"metadata" json:"metadata" doc:"Free form labels returned by the admin listing."`
}

// TenantDefaults are request defaults for a tenant.
type TenantDefaults struct {
	ViewportWidth     int      `yaml:"viewportWidth" json:"viewportWidth" doc:"Default viewport width."`
	ViewportHeight    int      `yaml:"viewportHeight" json:"viewportHeight" doc:"Default viewport height."`
	DeviceScaleFactor float64  `yaml:"deviceScaleFactor" json:"deviceScaleFactor" doc:"Default device scale factor."`
	UserAgent         string   `yaml:"userAgent" json:"userAgent" doc:"Default user agent."`
	Locale            string   `yaml:"locale" json:"locale" doc:"Default locale."`
	Timezone          string   `yaml:"timezone" json:"timezone" doc:"Default timezone."`
	Timeout           Duration `yaml:"timeout" json:"timeout" doc:"Default operation timeout."`
	WaitUntil         string   `yaml:"waitUntil" json:"waitUntil" enum:"load,domcontentloaded,networkidle,networkalmostidle,commit,none" doc:"Default navigation wait strategy."`
}

// TenantLimits cap a tenant.
type TenantLimits struct {
	RequestsPerSecond  float64 `yaml:"requestsPerSecond" json:"requestsPerSecond" doc:"Token bucket rate for the tenant's keys together (0 = only the global limiter applies)."`
	Burst              int     `yaml:"burst" json:"burst" doc:"Burst of the tenant limiter (defaults to requestsPerSecond)."`
	MaxConcurrent      int     `yaml:"maxConcurrent" json:"maxConcurrent" doc:"Browser slots the tenant may hold at once (0 = security.maxConcurrentPerClient)."`
	MaxSessions        int     `yaml:"maxSessions" json:"maxSessions" doc:"Open sessions the tenant may have (0 = no tenant cap)."`
	MaxPagesPerSession int     `yaml:"maxPagesPerSession" json:"maxPagesPerSession" doc:"Pages per session for the tenant (0 = sessions.maxPagesPerSession)."`
	Daily              int64   `yaml:"daily" json:"daily" doc:"Operations per UTC day (0 = security.quotas.daily, -1 = unlimited)."`
	Monthly            int64   `yaml:"monthly" json:"monthly" doc:"Operations per calendar month (0 = security.quotas.monthly, -1 = unlimited)."`
}

// URLPolicyConfig restricts navigable URLs (SSRF protection).
type URLPolicyConfig struct {
	AllowedSchemes       []string `yaml:"allowedSchemes" json:"allowedSchemes" env:"ALLOWED_SCHEMES" flag:"allowed-schemes" doc:"URL schemes that may be navigated to."`
	AllowedHosts         []string `yaml:"allowedHosts" json:"allowedHosts" env:"ALLOWED_HOSTS" flag:"allowed-hosts" doc:"Glob patterns of hosts that may be navigated to. Any host when empty."`
	DeniedHosts          []string `yaml:"deniedHosts" json:"deniedHosts" env:"DENIED_HOSTS" flag:"denied-hosts" doc:"Glob patterns of hosts that must never be navigated to."`
	BlockPrivateNetworks bool     `yaml:"blockPrivateNetworks" json:"blockPrivateNetworks" env:"BLOCK_PRIVATE_NETWORKS" flag:"block-private-networks" doc:"Refuse hosts that resolve to loopback, link-local or private addresses."`
	AllowLocalhost       bool     `yaml:"allowLocalhost" json:"allowLocalhost" env:"ALLOW_LOCALHOST" flag:"allow-localhost" doc:"Allow localhost even when private networks are blocked."`
	AllowFileURLs        bool     `yaml:"allowFileUrls" json:"allowFileUrls" env:"ALLOW_FILE_URLS" flag:"allow-file-urls" doc:"Allow file:// URLs."`
	AllowDataURLs        bool     `yaml:"allowDataUrls" json:"allowDataUrls" env:"ALLOW_DATA_URLS" flag:"allow-data-urls" doc:"Allow data: URLs."`
	MaxURLLength         int      `yaml:"maxUrlLength" json:"maxUrlLength" env:"MAX_URL_LENGTH" flag:"max-url-length" doc:"Maximum accepted URL length."`
}

// RateLimitConfig configures rate limiting.
type RateLimitConfig struct {
	Enabled           bool           `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Enable rate limiting."`
	RequestsPerSecond float64        `yaml:"requestsPerSecond" json:"requestsPerSecond" env:"REQUESTS_PER_SECOND" flag:"requests-per-second" doc:"Sustained requests per second per client."`
	Burst             int            `yaml:"burst" json:"burst" env:"BURST" flag:"burst" doc:"Burst capacity per client."`
	PerAPIKey         bool           `yaml:"perApiKey" json:"perApiKey" env:"PER_API_KEY" flag:"per-api-key" doc:"Key buckets by API key instead of client IP when a key is present."`
	MaxClients        int            `yaml:"maxClients" json:"maxClients" env:"MAX_CLIENTS" flag:"max-clients" doc:"Maximum tracked clients before the oldest buckets are evicted (in-process limiter)."`
	Redis             RateLimitRedis `yaml:"redis" json:"redis" doc:"Share the limiter between replicas through Redis. Without it every process enforces the limit on its own, so N replicas allow N times the configured rate."`
}

// RateLimitRedis configures the Redis backed limiter.
type RateLimitRedis struct {
	Enabled   bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Keep token buckets in Redis so the limit applies across all replicas."`
	Address   string   `yaml:"address" json:"address" env:"ADDRESS" flag:"address" doc:"Redis host:port or a redis:// / rediss:// URL." example:"redis://cache.internal:6379/0"`
	Username  string   `yaml:"username" json:"username" env:"USERNAME" flag:"username" doc:"Redis ACL user (optional)."`
	Password  string   `yaml:"password" json:"password" env:"PASSWORD" flag:"password" secret:"true" doc:"Redis password (optional)."`
	DB        int      `yaml:"db" json:"db" env:"DB" flag:"db" doc:"Logical database."`
	KeyPrefix string   `yaml:"keyPrefix" json:"keyPrefix" env:"KEY_PREFIX" flag:"key-prefix" doc:"Prefix of the bucket keys." example:"surfmonkey:ratelimit:"`
	TLS       bool     `yaml:"tls" json:"tls" env:"TLS" flag:"tls" doc:"Connect with TLS (implied by rediss:// URLs)."`
	Timeout   Duration `yaml:"timeout" json:"timeout" env:"TIMEOUT" flag:"timeout" doc:"Per decision timeout; slower answers count as Redis failures."`
	FailOpen  bool     `yaml:"failOpen" json:"failOpen" env:"FAIL_OPEN" flag:"fail-open" doc:"When Redis is unreachable, fall back to the in-process limiter instead of rejecting requests."`
}

// BreakerConfig is the circuit breaker for hosts that keep failing: once a
// large enough share of the navigations to a host within the window has
// failed (network errors, timeouts and, optionally, HTTP 5xx documents),
// further navigations to it are refused at once with 503 host_circuit_open
// for a cooling period that doubles with every trip, up to maxCooldown.
// After the cooldown a few probe navigations are let through; one success
// closes the circuit, one failure opens it again. Administrators can
// inspect, reset and trip hosts under /api/v1/admin/breaker.
type BreakerConfig struct {
	Enabled           bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Short-circuit navigations to hosts that keep failing."`
	Window            Duration `yaml:"window" json:"window" env:"WINDOW" flag:"window" doc:"Sliding window over which failures are counted."`
	MinRequests       int      `yaml:"minRequests" json:"minRequests" env:"MIN_REQUESTS" flag:"min-requests" doc:"Navigations to a host within the window before it may trip."`
	FailureRatio      float64  `yaml:"failureRatio" json:"failureRatio" env:"FAILURE_RATIO" flag:"failure-ratio" exclusiveMin:"0" max:"1" doc:"Share of failed navigations (0-1) that trips the host."`
	Cooldown          Duration `yaml:"cooldown" json:"cooldown" env:"COOLDOWN" flag:"cooldown" doc:"How long a host stays open after its first trip; doubles with each consecutive trip."`
	MaxCooldown       Duration `yaml:"maxCooldown" json:"maxCooldown" env:"MAX_COOLDOWN" flag:"max-cooldown" doc:"Longest open period."`
	HalfOpenProbes    int      `yaml:"halfOpenProbes" json:"halfOpenProbes" env:"HALF_OPEN_PROBES" flag:"half-open-probes" doc:"Navigations let through at a time once the cooldown ended, to test the host."`
	CountServerErrors bool     `yaml:"countServerErrors" json:"countServerErrors" env:"COUNT_SERVER_ERRORS" flag:"count-server-errors" doc:"Treat documents answered with HTTP 5xx as failures."`
	MaxHosts          int      `yaml:"maxHosts" json:"maxHosts" env:"MAX_HOSTS" flag:"max-hosts" doc:"Hosts tracked at once; the least recently seen closed host is dropped beyond it."`
	ExemptHosts       []string `yaml:"exemptHosts" json:"exemptHosts" env:"EXEMPT_HOSTS" flag:"exempt-hosts" doc:"Hosts never short-circuited (exact names or *.suffix patterns)." example:"[\"*.internal.example\"]"`
}

// LimitsConfig contains protective limits for browser operations.
type LimitsConfig struct {
	Breaker               BreakerConfig `yaml:"breaker" json:"breaker" doc:"Circuit breaker for hosts that keep failing."`
	MaxViewportWidth      int           `yaml:"maxViewportWidth" json:"maxViewportWidth" env:"MAX_VIEWPORT_WIDTH" flag:"max-viewport-width" doc:"Largest accepted viewport width."`
	MaxViewportHeight     int           `yaml:"maxViewportHeight" json:"maxViewportHeight" env:"MAX_VIEWPORT_HEIGHT" flag:"max-viewport-height" doc:"Largest accepted viewport height."`
	MaxDeviceScaleFactor  float64       `yaml:"maxDeviceScaleFactor" json:"maxDeviceScaleFactor" env:"MAX_DEVICE_SCALE_FACTOR" flag:"max-device-scale-factor" doc:"Largest accepted device scale factor."`
	MaxOperationTimeout   Duration      `yaml:"maxOperationTimeout" json:"maxOperationTimeout" env:"MAX_OPERATION_TIMEOUT" flag:"max-operation-timeout" doc:"Upper bound for client requested timeouts."`
	MaxWaitTimeout        Duration      `yaml:"maxWaitTimeout" json:"maxWaitTimeout" env:"MAX_WAIT_TIMEOUT" flag:"max-wait-timeout" doc:"Upper bound for wait steps (selectors, functions, delays)."`
	MaxBatchSize          int           `yaml:"maxBatchSize" json:"maxBatchSize" env:"MAX_BATCH_SIZE" flag:"max-batch-size" doc:"Maximum operations in one batch request."`
	MaxActionsPerRequest  int           `yaml:"maxActionsPerRequest" json:"maxActionsPerRequest" env:"MAX_ACTIONS_PER_REQUEST" flag:"max-actions-per-request" doc:"Maximum steps in one automation script."`
	MaxScriptLength       int           `yaml:"maxScriptLength" json:"maxScriptLength" env:"MAX_SCRIPT_LENGTH" flag:"max-script-length" doc:"Maximum length of a client supplied JavaScript snippet."`
	MaxHTMLLength         int           `yaml:"maxHtmlLength" json:"maxHtmlLength" env:"MAX_HTML_LENGTH" flag:"max-html-length" doc:"Maximum length of client supplied HTML to render."`
	MaxResponseBodyBytes  int64         `yaml:"maxResponseBodyBytes" json:"maxResponseBodyBytes" env:"MAX_RESPONSE_BODY_BYTES" flag:"max-response-body-bytes" doc:"Largest body held in memory to be returned to a client. It bounds captured resource bodies and the PDFs that have to be held (asked for as base64 or JSON, with metadata or info, merged, or in a batch), which are refused with capture_too_large when larger. A PDF returned as plain bytes is sent as it is read and is not bounded by it."`
	MaxDownloadBytes      int64         `yaml:"maxDownloadBytes" json:"maxDownloadBytes" env:"MAX_DOWNLOAD_BYTES" flag:"max-download-bytes" doc:"Maximum size of a page download kept on disk."`
	MaxUploadBytes        int64         `yaml:"maxUploadBytes" json:"maxUploadBytes" env:"MAX_UPLOAD_BYTES" flag:"max-upload-bytes" doc:"Maximum size of files uploaded into file inputs."`
	MaxUploadFiles        int           `yaml:"maxUploadFiles" json:"maxUploadFiles" env:"MAX_UPLOAD_FILES" flag:"max-upload-files" doc:"Maximum number of files in one upload request."`
	MaxPDFPages           int           `yaml:"maxPdfPages" json:"maxPdfPages" env:"MAX_PDF_PAGES" flag:"max-pdf-pages" doc:"Informational cap communicated to clients for PDF generation."`
	MaxInterceptRules     int           `yaml:"maxInterceptRules" json:"maxInterceptRules" env:"MAX_INTERCEPT_RULES" flag:"max-intercept-rules" doc:"Maximum network interception rules per page."`
	MaxCookies            int           `yaml:"maxCookies" json:"maxCookies" env:"MAX_COOKIES" flag:"max-cookies" doc:"Maximum cookies accepted in one request."`
	MaxHeaders            int           `yaml:"maxHeaders" json:"maxHeaders" env:"MAX_HEADERS" flag:"max-headers" doc:"Maximum custom headers accepted in one request."`
	MaxTracingDuration    Duration      `yaml:"maxTracingDuration" json:"maxTracingDuration" env:"MAX_TRACING_DURATION" flag:"max-tracing-duration" doc:"Maximum duration of a performance trace."`
	MaxRecordingDuration  Duration      `yaml:"maxRecordingDuration" json:"maxRecordingDuration" env:"MAX_RECORDING_DURATION" flag:"max-recording-duration" doc:"Maximum duration of a screen recording."`
	MaxScrollSteps        int           `yaml:"maxScrollSteps" json:"maxScrollSteps" env:"MAX_SCROLL_STEPS" flag:"max-scroll-steps" doc:"Maximum steps when auto-scrolling to trigger lazy content."`
	MaxImageDiffPixels    int64         `yaml:"maxImageDiffPixels" json:"maxImageDiffPixels" env:"MAX_IMAGE_DIFF_PIXELS" flag:"max-image-diff-pixels" doc:"Maximum pixel count accepted by the visual comparison endpoint."`
	MaxConcurrentBatchOps int           `yaml:"maxConcurrentBatchOps" json:"maxConcurrentBatchOps" env:"MAX_CONCURRENT_BATCH_OPS" flag:"max-concurrent-batch-ops" doc:"Operations of one batch executed in parallel."`
	MaxRedirects          int           `yaml:"maxRedirects" json:"maxRedirects" env:"MAX_REDIRECTS" flag:"max-redirects" min:"0" max:"100" doc:"Redirects followed for one document request (navigations and frames) before it fails with too_many_redirects. 0 leaves Chromium's own limit of 20."`
	MaxResourceBytes      int64         `yaml:"maxResourceBytes" json:"maxResourceBytes" env:"MAX_RESOURCE_BYTES" flag:"max-resource-bytes" doc:"Largest response body the browser may fetch for one resource. Responses declaring a larger Content-Length are refused before the body is read; a document streamed past the limit stops the page and fails the operation with resource_too_large. 0 = unlimited."`
	Guards                GuardsConfig  `yaml:"guards" json:"guards" doc:"Resource guards: free disk, shared memory and browser memory thresholds below which the instance reports not ready and refuses new browser work."`
}

// GuardsConfig configures the resource guards.
type GuardsConfig struct {
	Enabled            bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Sample free disk, shared memory and browser memory and refuse new work when a threshold is crossed."`
	Interval           Duration `yaml:"interval" json:"interval" env:"INTERVAL" flag:"interval" doc:"How often the resources are sampled."`
	MinFreeDiskBytes   int64    `yaml:"minFreeDiskBytes" json:"minFreeDiskBytes" env:"MIN_FREE_DISK_BYTES" flag:"min-free-disk-bytes" doc:"Minimum free bytes on the filesystems holding the download, data and browser directories (0 disables the byte threshold)."`
	MinFreeDiskPercent float64  `yaml:"minFreeDiskPercent" json:"minFreeDiskPercent" env:"MIN_FREE_DISK_PERCENT" flag:"min-free-disk-percent" min:"0" max:"100" doc:"Minimum free space on those filesystems as a percentage (0 disables)."`
	MinFreeShmBytes    int64    `yaml:"minFreeShmBytes" json:"minFreeShmBytes" env:"MIN_FREE_SHM_BYTES" flag:"min-free-shm-bytes" doc:"Minimum free bytes on /dev/shm (Linux). Chromium renderers share memory there; a full /dev/shm crashes tabs."`
	MaxBrowserRssMb    int64    `yaml:"maxBrowserRssMb" json:"maxBrowserRssMb" env:"MAX_BROWSER_RSS_MB" flag:"max-browser-rss-mb" doc:"Maximum resident memory of all browser process trees together, in MiB (Linux; 0 disables). Unlike browser.maxRssMb, which recycles one process, this refuses new work for the whole instance."`
	Paths              []string `yaml:"paths" json:"paths" env:"PATHS" flag:"paths" fspath:"dir" doc:"Additional directories whose filesystems are watched with the same thresholds."`
}

// JobsConfig configures the asynchronous job queue.
type JobsConfig struct {
	Enabled          bool              `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Enable the asynchronous jobs API."`
	Workers          int               `yaml:"workers" json:"workers" env:"WORKERS" flag:"workers" doc:"Number of concurrent job workers. With jobs.queue.backend redis, 0 makes a node that accepts and serves jobs but runs none."`
	QueueSize        int               `yaml:"queueSize" json:"queueSize" env:"QUEUE_SIZE" flag:"queue-size" doc:"Maximum queued jobs before 429."`
	Retention        Duration          `yaml:"retention" json:"retention" env:"RETENTION" flag:"retention" doc:"How long finished jobs and their results are kept."`
	MaxResultBytes   int64             `yaml:"maxResultBytes" json:"maxResultBytes" env:"MAX_RESULT_BYTES" flag:"max-result-bytes" doc:"Maximum stored result size per job."`
	CallbackTimeout  Duration          `yaml:"callbackTimeout" json:"callbackTimeout" env:"CALLBACK_TIMEOUT" flag:"callback-timeout" doc:"Timeout for webhook callbacks."`
	CallbackRetries  int               `yaml:"callbackRetries" json:"callbackRetries" env:"CALLBACK_RETRIES" flag:"callback-retries" doc:"Retries for failed webhook callbacks."`
	AllowedCallbacks []string          `yaml:"allowedCallbacks" json:"allowedCallbacks" env:"ALLOWED_CALLBACKS" flag:"allowed-callbacks" doc:"Glob patterns of hosts allowed as webhook targets. Falls back to the URL policy when empty."`
	WebhookSecret    string            `yaml:"webhookSecret" json:"webhookSecret" env:"WEBHOOK_SECRET" flag:"webhook-secret" secret:"true" doc:"Secret used to sign webhook callbacks (Surfmonkey-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256 of \"<t>.<body>\">). Jobs may override it with callbackSecret. Unsigned when empty."`
	MaxDelay         Duration          `yaml:"maxDelay" json:"maxDelay" env:"MAX_DELAY" flag:"max-delay" doc:"How far in the future a job's notBefore may lie."`
	Results          ResultsConfig     `yaml:"results" json:"results" doc:"Where binary job results (screenshots, PDFs, archives) are kept."`
	Persistence      PersistenceConfig `yaml:"persistence" json:"persistence" doc:"Where job records and webhook delivery attempts are kept between restarts."`
	Queue            JobQueueConfig    `yaml:"queue" json:"queue" doc:"Where queued jobs wait: in this process, or in Redis shared by several nodes."`
}

// JobQueueConfig selects the queue backend. With redis, every node of a
// cluster reads the same job records and pulls work from shared Redis
// Streams (one per priority band) through a consumer group: a running job
// is a pending stream entry its node keeps claiming, and a node that stops
// heartbeating loses it to another after the lease. Results must then live
// in a shared result store (jobs.results.backend dir on a shared mount, or
// s3), because any node may run a job and any node may serve its result.
// Job records live in Redis in this mode; jobs.persistence is not used.
type JobQueueConfig struct {
	Backend   string          `yaml:"backend" json:"backend" env:"BACKEND" flag:"backend" enum:"memory,redis" doc:"memory runs jobs on the node that accepted them; redis shares the queue between every node pointed at the same Redis."`
	Redis     RedisConnection `yaml:"redis" json:"redis" doc:"Redis connection for the shared queue. When address is empty, security.rateLimit.redis is used."`
	KeyPrefix string          `yaml:"keyPrefix" json:"keyPrefix" env:"KEY_PREFIX" flag:"key-prefix" doc:"Prefix of the queue keys." example:"surfmonkey:jobs:"`
	Group     string          `yaml:"group" json:"group" env:"GROUP" flag:"group" doc:"Consumer group name; nodes in the same group share the work."`
	Lease     Duration        `yaml:"lease" json:"lease" env:"LEASE" flag:"lease" doc:"How long a running job may go without a heartbeat from its node before another node takes it over. Longer than a GC pause or Redis hiccup, shorter than the time you accept losing on a crash."`
}

// RedisConnection names a Redis server.
type RedisConnection struct {
	Address  string   `yaml:"address" json:"address" env:"ADDRESS" flag:"address" doc:"Redis host:port or a redis:// / rediss:// URL." example:"redis://cache.internal:6379/0"`
	Username string   `yaml:"username" json:"username" env:"USERNAME" flag:"username" doc:"Redis ACL user (optional)."`
	Password string   `yaml:"password" json:"password" env:"PASSWORD" flag:"password" secret:"true" doc:"Redis password (optional)."`
	DB       int      `yaml:"db" json:"db" env:"DB" flag:"db" doc:"Logical database."`
	TLS      bool     `yaml:"tls" json:"tls" env:"TLS" flag:"tls" doc:"Connect with TLS (implied by rediss:// URLs)."`
	Timeout  Duration `yaml:"timeout" json:"timeout" env:"TIMEOUT" flag:"timeout" doc:"Per command timeout."`
}

// PersistenceConfig selects the job record store.
type PersistenceConfig struct {
	Backend            string `yaml:"backend" json:"backend" env:"BACKEND" flag:"backend" enum:"memory,sqlite" doc:"sqlite keeps job records, queue state and webhook attempts in an embedded database so they survive restarts; memory forgets everything when the process stops."`
	Path               string `yaml:"path" json:"path" env:"PATH" flag:"path" fspath:"file" doc:"Database file for the sqlite backend. Defaults to <dataDir>/jobs.db."`
	RequeueInterrupted bool   `yaml:"requeueInterrupted" json:"requeueInterrupted" env:"REQUEUE_INTERRUPTED" flag:"requeue-interrupted" doc:"Put jobs that were running when the server stopped back on the queue (up to two times) instead of failing them with interrupted."`
}

// ResultsConfig selects the job result store.
type ResultsConfig struct {
	Backend    string          `yaml:"backend" json:"backend" env:"BACKEND" flag:"backend" enum:"memory,dir,s3" doc:"memory keeps results in RAM (bounded by maxResultBytes and retention); dir writes them to a directory; s3 uploads them to an S3-compatible bucket and hands out pre-signed download links."`
	Dir        string          `yaml:"dir" json:"dir" env:"DIR" flag:"dir" fspath:"dir" doc:"Directory for the dir backend."`
	PresignTTL Duration        `yaml:"presignTtl" json:"presignTtl" env:"PRESIGN_TTL" flag:"presign-ttl" doc:"Lifetime of pre-signed result links (s3)."`
	S3         ResultsS3Config `yaml:"s3" json:"s3" doc:"S3-compatible object storage settings."`
}

// ResultsS3Config configures the s3 result backend.
type ResultsS3Config struct {
	Endpoint     string `yaml:"endpoint" json:"endpoint" env:"ENDPOINT" flag:"endpoint" doc:"Service endpoint, e.g. https://s3.eu-central-1.amazonaws.com or http://minio:9000."`
	Region       string `yaml:"region" json:"region" env:"REGION" flag:"region" doc:"Signing region (default us-east-1)."`
	Bucket       string `yaml:"bucket" json:"bucket" env:"BUCKET" flag:"bucket" doc:"Bucket name."`
	Prefix       string `yaml:"prefix" json:"prefix" env:"PREFIX" flag:"prefix" doc:"Key prefix inside the bucket." example:"surfmonkey/results"`
	AccessKey    string `yaml:"accessKey" json:"accessKey" env:"ACCESS_KEY" flag:"access-key" secret:"true" doc:"Access key id."`
	SecretKey    string `yaml:"secretKey" json:"secretKey" env:"SECRET_KEY" flag:"secret-key" secret:"true" doc:"Secret access key."`
	SessionToken string `yaml:"sessionToken" json:"sessionToken" env:"SESSION_TOKEN" flag:"session-token" doc:"Session token for temporary credentials."`
	PathStyle    bool   `yaml:"pathStyle" json:"pathStyle" env:"PATH_STYLE" flag:"path-style" doc:"Use path-style addressing (bucket in the path), needed by most self-hosted services."`
	PublicBase   string `yaml:"publicBase" json:"publicBase" env:"PUBLIC_BASE" flag:"public-base" doc:"Scheme and host substituted into pre-signed links when clients reach the storage through a different address than the server does."`
}

// LoggingConfig configures logging.
type LoggingConfig struct {
	Level          string         `yaml:"level" json:"level" env:"LEVEL" flag:"level" enum:"debug,info,warn,error" doc:"Minimum level: debug, info, warn or error."`
	Format         string         `yaml:"format" json:"format" env:"FORMAT" flag:"format" enum:"text,json,native" doc:"Output format: text or json on standard error (or logging.file), or native to hand records to the platform's own log: journald on Linux, the Windows Event Log, the macOS unified log. Native falls back to text on standard error when the facility cannot be reached."`
	RequestLogging bool           `yaml:"requestLogging" json:"requestLogging" env:"REQUEST_LOGGING" flag:"request-logging" doc:"Log one line per HTTP request."`
	BrowserLogging bool           `yaml:"browserLogging" json:"browserLogging" env:"BROWSER_LOGGING" flag:"browser-logging" doc:"Forward Chromium process output to the log."`
	AddSource      bool           `yaml:"addSource" json:"addSource" env:"ADD_SOURCE" flag:"add-source" doc:"Include source file and line in log records."`
	File           string         `yaml:"file" json:"file" env:"FILE" flag:"file" fspath:"file" doc:"Append logs to this file instead of standard error. Rotation is left to the platform (logrotate, newsyslog). Used by the Windows service. Cannot be combined with the native format."`
	Audit          AuditConfig    `yaml:"audit" json:"audit" doc:"Append-only log of authenticated actions, separate from the request log."`
	Sampling       SamplingConfig `yaml:"sampling" json:"sampling" doc:"Log the (redacted) request body of slow and failing requests, at a sampled rate."`
}

// SamplingConfig logs what slow and failing requests asked for.
type SamplingConfig struct {
	Enabled       bool     `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Keep the first maxBodyBytes of every request body and log it, redacted, when the request turns out slow or fails with a 5xx."`
	SlowThreshold Duration `yaml:"slowThreshold" json:"slowThreshold" env:"SLOW_THRESHOLD" flag:"slow-threshold" doc:"Requests that take longer than this are sampled."`
	SlowRate      float64  `yaml:"slowRate" json:"slowRate" env:"SLOW_RATE" flag:"slow-rate" min:"0" max:"1" doc:"Fraction of slow requests logged, 0 to 1."`
	FailureRate   float64  `yaml:"failureRate" json:"failureRate" env:"FAILURE_RATE" flag:"failure-rate" min:"0" max:"1" doc:"Fraction of requests failing with a 5xx logged, 0 to 1."`
	MaxBodyBytes  int      `yaml:"maxBodyBytes" json:"maxBodyBytes" env:"MAX_BODY_BYTES" flag:"max-body-bytes" min:"0" max:"1048576" doc:"How much of each request body is kept for the sample; longer bodies are marked truncated."`
}

// AuditConfig configures the audit log: one JSON line per authenticated
// action with the key or tenant name, scopes, client address, operation,
// target URLs, session and job ids, status, sizes and duration. It is the
// record of who did what with the browser; keep it away from the request
// log and ship it to your SIEM.
type AuditConfig struct {
	Enabled      bool   `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Write the audit log."`
	Path         string `yaml:"path" json:"path" env:"PATH" flag:"path" fspath:"file" doc:"File to append to (default <dataDir>/audit.log, mode 0600, rotated by size)."`
	Stdout       bool   `yaml:"stdout" json:"stdout" env:"STDOUT" flag:"stdout" doc:"Also write events to standard output (for container log shippers); with an empty path, only there."`
	MaxSizeMb    int    `yaml:"maxSizeMb" json:"maxSizeMb" env:"MAX_SIZE_MB" flag:"max-size-mb" doc:"Rotate the file when it grows past this size."`
	MaxFiles     int    `yaml:"maxFiles" json:"maxFiles" env:"MAX_FILES" flag:"max-files" doc:"Rotated files to keep."`
	IncludeReads bool   `yaml:"includeReads" json:"includeReads" env:"INCLUDE_READS" flag:"include-reads" doc:"Also log read-only operations (listings, status polls); by default only operations that make the browser work or change state are logged."`
}

// MetricsConfig configures Prometheus metrics.
type MetricsConfig struct {
	Enabled     bool   `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Expose Prometheus metrics."`
	Path        string `yaml:"path" json:"path" env:"PATH" flag:"path" doc:"Path of the metrics endpoint."`
	RequireAuth bool   `yaml:"requireAuth" json:"requireAuth" env:"REQUIRE_AUTH" flag:"require-auth" doc:"Protect the metrics endpoint with the API keys."`
}

// TelemetryConfig configures tracing and profiling.
type TelemetryConfig struct {
	Tracing TracingConfig `yaml:"tracing" json:"tracing" doc:"OpenTelemetry tracing."`
	Pprof   PprofConfig   `yaml:"pprof" json:"pprof" doc:"Go profiling endpoints."`
}

// TracingConfig configures the OpenTelemetry exporter.
type TracingConfig struct {
	Enabled            bool              `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Record spans for requests, slot waits, navigations, captures, steps and jobs and export them. Incoming traceparent headers are honoured and echoed even when disabled."`
	Exporter           string            `yaml:"exporter" json:"exporter" env:"EXPORTER" flag:"exporter" enum:"otlp,otlp-grpc,stdout,none" doc:"otlp (OTLP over HTTP/protobuf, port 4318), otlp-grpc (port 4317), stdout (spans as JSON on stderr, for development) or none."`
	Endpoint           string            `yaml:"endpoint" json:"endpoint" env:"ENDPOINT" flag:"endpoint" doc:"Collector address as host:port or a URL (https://otel.example.com:4318/v1/traces). Empty uses the exporter's default and the OTEL_EXPORTER_OTLP_* environment variables."`
	Insecure           bool              `yaml:"insecure" json:"insecure" env:"INSECURE" flag:"insecure" doc:"Export without TLS (plain HTTP or gRPC)."`
	Headers            map[string]string `yaml:"headers" json:"headers" doc:"Headers sent with every export, such as an authorization token (YAML only)."`
	SampleRatio        float64           `yaml:"sampleRatio" json:"sampleRatio" env:"SAMPLE_RATIO" flag:"sample-ratio" min:"0" max:"1" doc:"Fraction of new traces recorded, 0 to 1; traces that arrive with a sampled traceparent are always recorded."`
	ServiceName        string            `yaml:"serviceName" json:"serviceName" env:"SERVICE_NAME" flag:"service-name" doc:"service.name of the exported resource."`
	Attributes         map[string]string `yaml:"attributes" json:"attributes" doc:"Extra resource attributes, such as deployment.environment (YAML only)."`
	Timeout            Duration          `yaml:"timeout" json:"timeout" env:"TIMEOUT" flag:"timeout" doc:"Deadline for one export batch."`
	PropagateToTargets bool              `yaml:"propagateToTargets" json:"propagateToTargets" env:"PROPAGATE_TO_TARGETS" flag:"propagate-to-targets" doc:"Send the traceparent header with the browser's document requests to target sites, so your own services can join a render's trace. Off by default because it reveals trace ids to third parties."`
}

// PprofConfig configures /debug/pprof.
type PprofConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Serve Go's profiling endpoints under /debug/pprof for callers with the admin scope (surfmonkey profile uses them)."`
}

// DocsConfig configures the embedded documentation endpoints.
type DocsConfig struct {
	Enabled         bool   `yaml:"enabled" json:"enabled" env:"ENABLED" flag:"enabled" doc:"Serve the interactive API reference at /docs."`
	OpenAPI         bool   `yaml:"openapi" json:"openapi" env:"OPENAPI" flag:"openapi" doc:"Serve /openapi.json and /openapi.yaml."`
	Title           string `yaml:"title" json:"title" env:"TITLE" flag:"title" doc:"Title shown in the OpenAPI document."`
	Description     string `yaml:"description" json:"description" env:"DESCRIPTION" flag:"description" doc:"Description shown in the OpenAPI document."`
	ContactName     string `yaml:"contactName" json:"contactName" env:"CONTACT_NAME" flag:"contact-name" doc:"Contact name in the OpenAPI document."`
	ContactURL      string `yaml:"contactUrl" json:"contactUrl" env:"CONTACT_URL" flag:"contact-url" doc:"Contact URL in the OpenAPI document."`
	LicenseName     string `yaml:"licenseName" json:"licenseName" env:"LICENSE_NAME" flag:"license-name" doc:"License name in the OpenAPI document."`
	LicenseURL      string `yaml:"licenseUrl" json:"licenseUrl" env:"LICENSE_URL" flag:"license-url" doc:"License URL in the OpenAPI document."`
	ScriptURL       string `yaml:"scriptUrl" json:"scriptUrl" env:"SCRIPT_URL" flag:"script-url" doc:"Self-hosted copy of Scalar's standalone bundle for /docs instead of the pinned CDN file (air-gapped deployments). The page's Content Security Policy allows exactly this URL."`
	ScriptIntegrity string `yaml:"scriptIntegrity" json:"scriptIntegrity" env:"SCRIPT_INTEGRITY" flag:"script-integrity" doc:"Subresource Integrity value (sha384-...) of the self-hosted bundle; the browser refuses a file that does not match. Empty disables the check for docs.scriptUrl only; the CDN file is always checked."`
	ExternalURL     string `yaml:"externalUrl" json:"externalUrl" env:"EXTERNAL_URL" flag:"external-url" doc:"URL of the full documentation site."`
}

// Default returns the built-in defaults.
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Host:               "127.0.0.1",
			Port:               9876,
			ReadTimeout:        Duration(30 * time.Second),
			WriteTimeout:       0,
			MaxHeaderBytes:     256 << 10,
			MaxHeaderCount:     100,
			StreamWriteTimeout: Duration(30 * time.Second),
			IdleTimeout:        Duration(120 * time.Second),
			ShutdownTimeout:    Duration(20 * time.Second),
			DrainGracePeriod:   Duration(30 * time.Second),
			RequestTimeout:     Duration(60 * time.Second),
			MaxBodyBytes:       32 << 20,
			Affinity:           AffinityConfig{Path: "/", SameSite: "lax"},
			CORS: CORSConfig{
				Enabled:        false,
				AllowedOrigins: []string{"*"},
				AllowedMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
				AllowedHeaders: []string{"Authorization", "Content-Type", "Idempotency-Key", "X-API-Key", "X-Request-ID"},
				ExposedHeaders: []string{"X-Request-ID", "X-Surfmonkey-Duration", "X-Surfmonkey-Final-URL", "X-Surfmonkey-Status", "Surfmonkey-Node", "RateLimit", "RateLimit-Policy", "Retry-After", "Location", "Content-Disposition", "Idempotency-Key", "Idempotency-Replayed", "Surfmonkey-Cache", "Age"},
				MaxAge:         Duration(10 * time.Minute),
			},
			Compression: CompressionConfig{Enabled: true, MinBytes: 1024, Level: 5},
			Idempotency: IdempotencyConfig{Enabled: true, TTL: Duration(24 * time.Hour), MaxEntries: 10000, MaxBodyBytes: 1 << 20},
		},
		Browser: BrowserConfig{
			Source:             "auto",
			Headless:           true,
			SandboxFallback:    true,
			CleanOnStart:       true,
			DisableGPU:         true,
			Language:           "en-US,en",
			PoolSize:           1,
			RecycleAfterPages:  0,
			IdleRetireAfter:    Duration(5 * time.Minute),
			StartupTimeout:     Duration(45 * time.Second),
			RestartBackoff:     Duration(2 * time.Second),
			MaxPagesPerBrowser: 64,
			DefaultViewport: ViewportConfig{
				Width:             1280,
				Height:            800,
				DeviceScaleFactor: 1,
			},
		},
		Sessions: SessionsConfig{
			Max:                      32,
			DefaultTTL:               Duration(10 * time.Minute),
			MaxTTL:                   Duration(2 * time.Hour),
			MaxPagesPerSession:       16,
			ReapInterval:             Duration(30 * time.Second),
			MaxConsoleEntries:        500,
			MaxNetworkEntries:        1000,
			MaxWebSocketFrames:       1000,
			MaxWebSocketPayloadBytes: 65536,
			MaxDialogEntries:         100,
			MaxEventSubscribers:      8,
			EventBufferSize:          256,
			Persistence:              SessionPersistenceConfig{RestorePages: true, NavigateTimeout: Duration(10 * time.Second)},
		},
		Security: SecurityConfig{
			APIKeyHeader:          "X-API-Key",
			KeyRotationGrace:      Duration(10 * time.Minute),
			Tokens:                TokenConfig{Enabled: true, MaxTTL: Duration(time.Hour), DefaultTTL: Duration(10 * time.Minute)},
			Egress:                EgressConfig{ThirdPartyCredentials: true},
			SecureHeaders:         true,
			MaxConcurrentRequests: 8,
			QueueTimeout:          Duration(30 * time.Second),
			URLPolicy: URLPolicyConfig{
				AllowedSchemes:       []string{"http", "https"},
				BlockPrivateNetworks: true,
				AllowLocalhost:       false,
				MaxURLLength:         8192,
			},
			RateLimit: RateLimitConfig{
				Enabled:           false,
				RequestsPerSecond: 20,
				Burst:             40,
				MaxClients:        10000,
				Redis:             RateLimitRedis{KeyPrefix: "surfmonkey:ratelimit:", Timeout: Duration(200 * time.Millisecond), FailOpen: true},
			},
		},
		Limits: LimitsConfig{
			MaxViewportWidth:      10000,
			MaxViewportHeight:     20000,
			MaxDeviceScaleFactor:  4,
			MaxOperationTimeout:   Duration(5 * time.Minute),
			MaxWaitTimeout:        Duration(2 * time.Minute),
			MaxBatchSize:          25,
			MaxActionsPerRequest:  200,
			MaxScriptLength:       256 << 10,
			MaxHTMLLength:         8 << 20,
			MaxResponseBodyBytes:  16 << 20,
			MaxDownloadBytes:      256 << 20,
			MaxUploadBytes:        32 << 20,
			MaxPDFPages:           500,
			MaxInterceptRules:     100,
			MaxCookies:            200,
			MaxHeaders:            100,
			MaxTracingDuration:    Duration(60 * time.Second),
			MaxRecordingDuration:  Duration(60 * time.Second),
			MaxScrollSteps:        200,
			MaxImageDiffPixels:    50_000_000,
			MaxConcurrentBatchOps: 4,
			MaxRedirects:          0,
			MaxResourceBytes:      0,
			MaxUploadFiles:        50,
			Guards: GuardsConfig{
				Enabled:          true,
				Interval:         Duration(5 * time.Second),
				MinFreeDiskBytes: 256 << 20,
				MinFreeShmBytes:  16 << 20,
			},
			Breaker: BreakerConfig{
				Enabled:           true,
				Window:            Duration(time.Minute),
				MinRequests:       20,
				FailureRatio:      0.75,
				Cooldown:          Duration(30 * time.Second),
				MaxCooldown:       Duration(10 * time.Minute),
				HalfOpenProbes:    1,
				CountServerErrors: true,
				MaxHosts:          10000,
			},
		},
		Jobs: JobsConfig{
			Enabled:         true,
			Workers:         2,
			QueueSize:       256,
			Retention:       Duration(30 * time.Minute),
			MaxResultBytes:  64 << 20,
			CallbackTimeout: Duration(15 * time.Second),
			CallbackRetries: 3,
			MaxDelay:        Duration(24 * time.Hour),
			Results:         ResultsConfig{Backend: "memory", PresignTTL: Duration(time.Hour)},
			Persistence:     PersistenceConfig{Backend: "sqlite", RequeueInterrupted: true},
			Queue:           JobQueueConfig{Backend: "memory", KeyPrefix: "surfmonkey:jobs:", Group: "workers", Lease: Duration(time.Minute), Redis: RedisConnection{Timeout: Duration(2 * time.Second)}},
		},
		Cache: CacheConfig{
			TTL:           Duration(5 * time.Minute),
			MaxEntries:    1000,
			MaxBytes:      128 << 20,
			MaxEntryBytes: 8 << 20,
			Operations:    append([]string(nil), CacheableOperations...),
		},
		Logging: LoggingConfig{
			Level:          "info",
			Format:         "text",
			RequestLogging: true,
			Audit:          AuditConfig{MaxSizeMb: 64, MaxFiles: 5},
			Sampling:       SamplingConfig{SlowThreshold: Duration(10 * time.Second), SlowRate: 1, FailureRate: 1, MaxBodyBytes: 4096},
		},
		Telemetry: TelemetryConfig{
			Tracing: TracingConfig{Exporter: "otlp", SampleRatio: 1, ServiceName: "surfmonkey", Timeout: Duration(10 * time.Second)},
			Pprof:   PprofConfig{Enabled: true},
		},
		Metrics: MetricsConfig{
			Enabled: true,
			Path:    "/metrics",
		},
		Docs: DocsConfig{
			Enabled:     true,
			OpenAPI:     true,
			Title:       "Surfmonkey API",
			Description: "HTTP API for driving headless Chromium: screenshots, PDFs, scraping, emulation, sessions and automation.",
			ContactName: "Surfmonkey",
			ContactURL:  "https://github.com/newfoundcodes/surfmonkey",
			LicenseName: "AGPL-3.0-only",
			LicenseURL:  "https://www.gnu.org/licenses/agpl-3.0.html",
			ExternalURL: "https://surfmonkey.newfoundcodes.com",
		},
	}
}

// Validate checks the configuration for inconsistent or dangerous values.
func (c *Config) Validate() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if c.Server.Port < 0 || c.Server.Port > 65535 {
		add("server.port must be between 0 and 65535, got %d", c.Server.Port)
	}
	if n := c.Server.NodeName; n != "" && !nodeNameRe.MatchString(n) {
		add("server.nodeName %q must be 1-63 characters of letters, digits, dots, underscores or hyphens", n)
	}
	if a := c.Server.Affinity; a.Cookie != "" {
		if !cookieNameRe.MatchString(a.Cookie) {
			add("server.affinity.cookie %q is not a valid cookie name", a.Cookie)
		}
		switch strings.ToLower(a.SameSite) {
		case "", "lax", "strict":
		case "none":
			if !a.Secure {
				add("server.affinity.sameSite none requires server.affinity.secure")
			}
		default:
			add("server.affinity.sameSite must be lax, strict or none, got %q", a.SameSite)
		}
		if a.MaxAge < 0 {
			add("server.affinity.maxAge must not be negative")
		}
	}
	if c.Profile != "" {
		if _, ok := LookupProfile(c.Profile); !ok {
			add("profile must be one of %s, got %q", strings.Join(ProfileNames(), ", "), c.Profile)
		}
	}
	if c.Server.Host == "" {
		add("server.host must not be empty")
	}
	if c.Server.MaxBodyBytes <= 0 {
		add("server.maxBodyBytes must be positive")
	}
	if c.Server.MaxHeaderBytes < 4096 {
		add("server.maxHeaderBytes must be at least 4096")
	}
	if c.Server.MaxHeaderCount < 8 {
		add("server.maxHeaderCount must be at least 8")
	}
	if c.Server.StreamWriteTimeout < 0 {
		add("server.streamWriteTimeout must not be negative")
	}
	if c.Limits.MaxUploadFiles <= 0 {
		add("limits.maxUploadFiles must be positive")
	}
	if c.Server.RequestTimeout <= 0 {
		add("server.requestTimeout must be positive")
	}
	if c.Server.TLS.Enabled && (c.Server.TLS.CertFile == "" || c.Server.TLS.KeyFile == "") {
		add("server.tls.certFile and server.tls.keyFile are required when TLS is enabled")
	}
	switch c.Server.TLS.MinVersion {
	case "", "1.2", "1.3":
	default:
		add("server.tls.minVersion must be 1.2 or 1.3")
	}
	switch strings.ToLower(c.Server.TLS.ClientAuth) {
	case "", "require", "optional":
	default:
		add("server.tls.clientAuth must be require or optional")
	}
	if len(c.Server.TLS.ClientCAs) > 0 && !c.Server.TLS.Enabled {
		add("server.tls.clientCAs needs server.tls.enabled")
	}
	if len(c.Security.ClientCertificates) > 0 && len(c.Server.TLS.ClientCAs) == 0 {
		add("security.clientCertificates needs server.tls.clientCAs")
	}
	for i, cc := range c.Security.ClientCertificates {
		if !keyNameRe.MatchString(cc.Name) {
			add("security.clientCertificates[%d].name %q is invalid", i, cc.Name)
		}
		if len(cc.Subjects) == 0 {
			add("security.clientCertificates[%d] (%s) needs at least one subject pattern", i, cc.Name)
		}
		for _, sc := range cc.Scopes {
			switch strings.ToLower(sc) {
			case "capture", "sessions", "cdp", "admin":
			default:
				add("security.clientCertificates[%d] (%s): unknown scope %q", i, cc.Name, sc)
			}
		}
		if cc.Tenant != "" && c.TenantByName(cc.Tenant) == nil {
			add("security.clientCertificates[%d] (%s): tenant %q is not defined", i, cc.Name, cc.Tenant)
		}
	}
	for _, cidr := range c.Server.TrustedProxies {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			if net.ParseIP(cidr) == nil {
				add("server.trustedProxies entry %q is not a CIDR or IP", cidr)
			}
		}
	}
	switch strings.ToLower(c.Browser.Source) {
	case "", "auto", "bundled", "embedded", "system":
	default:
		add("browser.source must be auto, bundled or system")
	}
	if strings.EqualFold(c.Browser.Source, "bundled") && c.Browser.Path != "" {
		add("browser.path cannot be combined with browser.source=bundled")
	}
	if c.Browser.PoolSize <= 0 {
		add("browser.poolSize must be at least 1")
	}
	if c.Browser.PoolSize > 64 {
		add("browser.poolSize must not exceed 64")
	}
	if c.Browser.MaxPoolSize < 0 || c.Browser.MaxPoolSize > 256 {
		add("browser.maxPoolSize must be between 0 and 256")
	}
	if c.Browser.WarmPages < 0 || c.Browser.WarmPages > 16 {
		add("browser.warmPages must be between 0 and 16")
	}
	if c.Browser.MaxPoolSize > 0 && c.Browser.MaxPoolSize < c.Browser.PoolSize {
		add("browser.maxPoolSize must not be smaller than browser.poolSize")
	}
	if c.Browser.MaxRSSMB < 0 {
		add("browser.maxRssMb must not be negative")
	}
	switch strings.ToLower(c.Jobs.Results.Backend) {
	case "", "memory":
	case "dir":
		if c.Jobs.Results.Dir == "" {
			add("jobs.results.dir is required for the dir backend")
		}
	case "s3":
		if c.Jobs.Results.S3.Endpoint == "" || c.Jobs.Results.S3.Bucket == "" {
			add("jobs.results.s3.endpoint and bucket are required for the s3 backend")
		}
		if c.Jobs.Results.S3.AccessKey == "" || c.Jobs.Results.S3.SecretKey == "" {
			add("jobs.results.s3.accessKey and secretKey are required for the s3 backend")
		}
	default:
		add("jobs.results.backend must be memory, dir or s3")
	}
	if b := c.Limits.Breaker; b.Enabled {
		if b.Window <= 0 {
			add("limits.breaker.window must be positive")
		}
		if b.MinRequests <= 0 {
			add("limits.breaker.minRequests must be positive")
		}
		if b.FailureRatio <= 0 || b.FailureRatio > 1 {
			add("limits.breaker.failureRatio must be between 0 (exclusive) and 1")
		}
		if b.Cooldown <= 0 {
			add("limits.breaker.cooldown must be positive")
		}
		if b.MaxCooldown > 0 && b.MaxCooldown < b.Cooldown {
			add("limits.breaker.maxCooldown must not be shorter than cooldown")
		}
		if b.HalfOpenProbes <= 0 {
			add("limits.breaker.halfOpenProbes must be positive")
		}
		if b.MaxHosts <= 0 {
			add("limits.breaker.maxHosts must be positive")
		}
	}
	if g := c.Limits.Guards; g.Enabled {
		if g.Interval <= 0 {
			add("limits.guards.interval must be positive")
		}
		if g.MinFreeDiskBytes < 0 || g.MinFreeShmBytes < 0 || g.MaxBrowserRssMb < 0 {
			add("limits.guards thresholds must not be negative")
		}
		if g.MinFreeDiskPercent < 0 || g.MinFreeDiskPercent > 100 {
			add("limits.guards.minFreeDiskPercent must be between 0 and 100")
		}
	}
	switch strings.ToLower(c.Jobs.Persistence.Backend) {
	case "", "memory", "sqlite":
	default:
		add("jobs.persistence.backend must be memory or sqlite")
	}
	switch strings.ToLower(c.Jobs.Queue.Backend) {
	case "", "memory":
	case "redis":
		if c.Jobs.Enabled {
			if strings.EqualFold(c.Jobs.Results.Backend, "memory") || c.Jobs.Results.Backend == "" {
				add("jobs.queue.backend redis needs a shared result store: set jobs.results.backend to dir (on a shared mount) or s3")
			}
			if strings.TrimSpace(c.Jobs.Queue.Redis.Address) == "" && (!c.Security.RateLimit.Redis.Enabled || strings.TrimSpace(c.Security.RateLimit.Redis.Address) == "") {
				add("jobs.queue.redis.address is required (or enable security.rateLimit.redis to share its connection)")
			}
			if c.Jobs.Queue.Lease <= 0 {
				add("jobs.queue.lease must be positive")
			}
			if c.Jobs.Queue.Group == "" {
				add("jobs.queue.group must not be empty")
			}
		}
	default:
		add("jobs.queue.backend must be memory or redis")
	}
	for i, rule := range c.Browser.HostRules {
		if !ValidHostRule(rule) {
			add("browser.hostRules[%d] must look like MAP host target[:port] or EXCLUDE pattern", i)
		}
	}
	if c.Browser.DefaultViewport.Width <= 0 || c.Browser.DefaultViewport.Height <= 0 {
		add("browser.defaultViewport width and height must be positive")
	}
	if c.Browser.DefaultViewport.DeviceScaleFactor <= 0 {
		add("browser.defaultViewport.deviceScaleFactor must be positive")
	}
	if c.Browser.StartupTimeout <= 0 {
		add("browser.startupTimeout must be positive")
	}
	if c.Browser.MaxPagesPerBrowser <= 0 {
		add("browser.maxPagesPerBrowser must be positive")
	}
	if c.Sessions.Max <= 0 {
		add("sessions.max must be positive")
	}
	if c.Sessions.DefaultTTL <= 0 || c.Sessions.MaxTTL <= 0 {
		add("sessions.defaultTtl and sessions.maxTtl must be positive")
	}
	if c.Sessions.DefaultTTL > c.Sessions.MaxTTL {
		add("sessions.defaultTtl must not exceed sessions.maxTtl")
	}
	if c.Sessions.MaxPagesPerSession <= 0 {
		add("sessions.maxPagesPerSession must be positive")
	}
	if c.Sessions.ReapInterval <= 0 {
		add("sessions.reapInterval must be positive")
	}
	if p := c.Sessions.Persistence; p.Enabled {
		if p.Interval < 0 {
			add("sessions.persistence.interval must not be negative")
		}
		if p.NavigateTimeout <= 0 {
			add("sessions.persistence.navigateTimeout must be positive")
		}
	}
	if c.Security.MaxConcurrentRequests <= 0 {
		add("security.maxConcurrentRequests must be positive")
	}
	if c.Security.APIKeyHeader == "" {
		add("security.apiKeyHeader must not be empty")
	}
	for _, k := range append(append([]string{}, c.Security.APIKeys...), c.Security.AdminKeys...) {
		if len(k) < 8 {
			add("API keys must be at least 8 characters long")
			break
		}
	}
	seenTenants := map[string]bool{}
	seenKeys := map[string]string{}
	for _, k := range c.Security.APIKeys {
		seenKeys[k] = "security.apiKeys"
	}
	for i, t := range c.Security.Tenants {
		switch {
		case strings.TrimSpace(t.Name) == "":
			add("security.tenants[%d].name is required", i)
		case !tenantNameRe.MatchString(t.Name):
			add("security.tenants[%d].name %q may only contain letters, digits, dot, dash and underscore", i, t.Name)
		case seenTenants[t.Name]:
			add("security.tenants[%d].name %q is used twice", i, t.Name)
		}
		seenTenants[t.Name] = true
		if len(t.Keys) == 0 {
			add("security.tenants[%d] (%s) needs at least one key", i, t.Name)
		}
		for _, k := range t.Keys {
			if len(k) < 8 {
				add("security.tenants[%d] (%s): keys must be at least 8 characters long", i, t.Name)
			}
			if owner, dup := seenKeys[k]; dup {
				add("security.tenants[%d] (%s): a key is already used by %s", i, t.Name, owner)
			}
			seenKeys[k] = "tenant " + t.Name
		}
		if t.Limits.RequestsPerSecond < 0 || t.Limits.Burst < 0 || t.Limits.MaxConcurrent < 0 || t.Limits.MaxSessions < 0 || t.Limits.MaxPagesPerSession < 0 {
			add("security.tenants[%d] (%s): limits must not be negative", i, t.Name)
		}
		if t.Limits.Daily < -1 || t.Limits.Monthly < -1 {
			add("security.tenants[%d] (%s): quotas must be -1, 0 or positive", i, t.Name)
		}
		if d := t.Defaults; d.ViewportWidth < 0 || d.ViewportHeight < 0 || d.DeviceScaleFactor < 0 || d.Timeout < 0 {
			add("security.tenants[%d] (%s): defaults must not be negative", i, t.Name)
		}
		if w := t.Defaults.WaitUntil; w != "" {
			switch w {
			case "load", "domcontentloaded", "networkidle", "networkalmostidle", "commit", "none":
			default:
				add("security.tenants[%d] (%s): defaults.waitUntil %q is not a wait strategy", i, t.Name, w)
			}
		}
	}
	seenKeyNames := map[string]bool{}
	for i, k := range c.Security.Keys {
		switch {
		case strings.TrimSpace(k.Name) == "":
			add("security.keys[%d].name is required", i)
		case !keyNameRe.MatchString(k.Name):
			add("security.keys[%d].name %q may only contain letters, digits, dot, dash, underscore and @", i, k.Name)
		case seenKeyNames[k.Name]:
			add("security.keys[%d].name %q is used twice", i, k.Name)
		}
		seenKeyNames[k.Name] = true
		switch {
		case k.Key != "" && k.Hash != "":
			add("security.keys[%d] (%s): set key or hash, not both", i, k.Name)
		case k.Key == "" && k.Hash == "":
			add("security.keys[%d] (%s): key or hash is required", i, k.Name)
		case k.Key != "" && len(k.Key) < 16:
			add("security.keys[%d] (%s): keys must be at least 16 characters long", i, k.Name)
		case k.Hash != "" && !keyHashRe.MatchString(strings.ToLower(k.Hash)):
			add("security.keys[%d] (%s): hash must be sha256:<64 hex digits>", i, k.Name)
		}
		if k.Key != "" {
			if owner, dup := seenKeys[k.Key]; dup {
				add("security.keys[%d] (%s): the key is already used by %s", i, k.Name, owner)
			}
			seenKeys[k.Key] = "key " + k.Name
		}
		for _, sc := range k.Scopes {
			switch strings.ToLower(sc) {
			case "capture", "sessions", "cdp", "admin":
			default:
				add("security.keys[%d] (%s): unknown scope %q (capture, sessions, cdp, admin)", i, k.Name, sc)
			}
		}
		if k.Tenant != "" && !seenTenants[k.Tenant] {
			add("security.keys[%d] (%s): tenant %q is not defined in security.tenants", i, k.Name, k.Tenant)
		}
	}
	for i, t := range c.Security.Tenants {
		for _, sc := range t.Scopes {
			switch strings.ToLower(sc) {
			case "capture", "sessions", "cdp":
			case "admin":
				add("security.tenants[%d] (%s): use admin: true instead of the admin scope", i, t.Name)
			default:
				add("security.tenants[%d] (%s): unknown scope %q (capture, sessions, cdp)", i, t.Name, sc)
			}
		}
	}
	if c.Security.KeyRotationGrace < 0 {
		add("security.keyRotationGrace must not be negative")
	}
	if a := c.Logging.Audit; a.Enabled {
		if a.MaxSizeMb <= 0 || a.MaxFiles <= 0 {
			add("logging.audit.maxSizeMb and maxFiles must be positive")
		}
	}
	if t := c.Security.Tokens; t.Enabled {
		if t.MaxTTL <= 0 || t.DefaultTTL <= 0 {
			add("security.tokens.maxTtl and defaultTtl must be positive")
		}
		if t.DefaultTTL > t.MaxTTL {
			add("security.tokens.defaultTtl must not exceed maxTtl")
		}
		if t.Secret != "" && len(t.Secret) < 16 {
			add("security.tokens.secret must be at least 16 characters")
		}
	}
	if c.Security.Quotas.Daily < 0 || c.Security.Quotas.Monthly < 0 {
		add("security.quotas.daily and monthly must not be negative")
	}
	if len(c.Security.URLPolicy.AllowedSchemes) == 0 {
		add("security.urlPolicy.allowedSchemes must not be empty")
	}
	if c.Security.RateLimit.Enabled {
		if c.Security.RateLimit.RequestsPerSecond <= 0 {
			add("security.rateLimit.requestsPerSecond must be positive when rate limiting is enabled")
		}
		if c.Security.RateLimit.Burst <= 0 {
			add("security.rateLimit.burst must be positive when rate limiting is enabled")
		}
		if c.Security.RateLimit.Redis.Enabled && strings.TrimSpace(c.Security.RateLimit.Redis.Address) == "" {
			add("security.rateLimit.redis.address is required when the Redis limiter is enabled")
		}
	}
	if c.Security.MaxConcurrentPerClient < 0 {
		add("security.maxConcurrentPerClient must not be negative")
	}
	if c.Security.MaxConcurrentPerClient > 0 && c.Security.MaxConcurrentRequests > 0 && c.Security.MaxConcurrentPerClient > c.Security.MaxConcurrentRequests {
		add("security.maxConcurrentPerClient cannot exceed security.maxConcurrentRequests")
	}
	if c.Limits.MaxViewportWidth <= 0 || c.Limits.MaxViewportHeight <= 0 {
		add("limits.maxViewportWidth and limits.maxViewportHeight must be positive")
	}
	if c.Limits.MaxOperationTimeout <= 0 || c.Limits.MaxOperationTimeout < c.Server.RequestTimeout {
		add("limits.maxOperationTimeout must be positive and at least server.requestTimeout")
	}
	if c.Limits.MaxRedirects < 0 || c.Limits.MaxRedirects > 100 {
		add("limits.maxRedirects must be between 0 and 100")
	}
	if c.Limits.MaxResourceBytes < 0 {
		add("limits.maxResourceBytes must not be negative")
	}
	if c.Limits.MaxBatchSize <= 0 {
		add("limits.maxBatchSize must be positive")
	}
	if c.Limits.MaxActionsPerRequest <= 0 {
		add("limits.maxActionsPerRequest must be positive")
	}
	if c.Jobs.Enabled {
		if c.Jobs.Workers < 0 || c.Jobs.Workers == 0 && !strings.EqualFold(c.Jobs.Queue.Backend, "redis") {
			add("jobs.workers must be positive when jobs are enabled (0 is allowed only with jobs.queue.backend redis, for a node that accepts jobs without running them)")
		}
		if c.Jobs.QueueSize <= 0 {
			add("jobs.queueSize must be positive when jobs are enabled")
		}
	}
	if c.Cache.TTL <= 0 {
		add("cache.ttl must be positive")
	}
	if c.Cache.MaxEntries < 1 {
		add("cache.maxEntries must be at least 1")
	}
	if c.Cache.MaxBytes < 1 {
		add("cache.maxBytes must be at least 1")
	}
	if c.Cache.MaxEntryBytes < 1 {
		add("cache.maxEntryBytes must be at least 1")
	}
	for _, name := range c.Cache.Operations {
		if !slices.Contains(CacheableOperations, name) {
			add("cache.operations: %q is not an operation that can be cached (%s)", name, strings.Join(CacheableOperations, ", "))
		}
	}
	if c.Cache.Enabled && len(c.Cache.Operations) == 0 {
		add("cache.operations is empty, so nothing would be kept: list the operations to cache or leave cache.enabled off")
	}
	switch strings.ToLower(c.Logging.Level) {
	case "debug", "info", "warn", "warning", "error":
	default:
		add("logging.level must be one of debug, info, warn, error; got %q", c.Logging.Level)
	}
	switch strings.ToLower(c.Logging.Format) {
	case "text", "json":
	case "native":
		if strings.TrimSpace(c.Logging.File) != "" {
			add("logging.file cannot be combined with logging.format native: native records go to the platform's log, not to a file (clear logging.file or use text or json)")
		}
	default:
		add("logging.format must be text, json or native; got %q", c.Logging.Format)
	}
	if sm := c.Logging.Sampling; sm.Enabled {
		if sm.SlowRate < 0 || sm.SlowRate > 1 || sm.FailureRate < 0 || sm.FailureRate > 1 {
			add("logging.sampling rates must be between 0 and 1")
		}
		if sm.MaxBodyBytes < 0 || sm.MaxBodyBytes > 1<<20 {
			add("logging.sampling.maxBodyBytes must be between 0 and 1048576")
		}
	}
	switch strings.ToLower(c.Telemetry.Tracing.Exporter) {
	case "", "none", "otlp", "otlp-http", "otlphttp", "http", "otlp-grpc", "otlpgrpc", "grpc", "stdout":
	default:
		add("telemetry.tracing.exporter must be otlp, otlp-grpc, stdout or none")
	}
	if r := c.Telemetry.Tracing.SampleRatio; r < 0 || r > 1 {
		add("telemetry.tracing.sampleRatio must be between 0 and 1")
	}
	if c.Telemetry.Tracing.Timeout < 0 {
		add("telemetry.tracing.timeout must not be negative")
	}
	if c.Metrics.Enabled && !strings.HasPrefix(c.Metrics.Path, "/") {
		add("metrics.path must start with /")
	}
	return errors.Join(errs...)
}

// Clone returns a deep copy of the configuration.
func (c *Config) Clone() *Config {
	b, _ := json.Marshal(c)
	var out Config
	_ = json.Unmarshal(b, &out)
	return &out
}

// SlogLevel parses logging.level (debug, info, warn, error); anything else
// is info.
func (l LoggingConfig) SlogLevel() slog.Level {
	switch strings.ToLower(strings.TrimSpace(l.Level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

// Redacted returns a copy with secrets masked, suitable for display.
func (c *Config) Redacted() *Config {
	out := c.Clone()
	mask := func(keys []string) []string {
		res := make([]string, len(keys))
		for i, k := range keys {
			if len(k) <= 4 {
				res[i] = "****"
				continue
			}
			res[i] = k[:2] + strings.Repeat("*", len(k)-4) + k[len(k)-2:]
		}
		return res
	}
	out.Security.APIKeys = mask(out.Security.APIKeys)
	out.Security.AdminKeys = mask(out.Security.AdminKeys)
	for i := range out.Security.Tenants {
		out.Security.Tenants[i].Keys = mask(out.Security.Tenants[i].Keys)
	}
	if out.Browser.Proxy != "" {
		out.Browser.Proxy = redactURLUserInfo(out.Browser.Proxy)
	}
	if out.Security.RateLimit.Redis.Password != "" {
		out.Security.RateLimit.Redis.Password = "****"
	}
	if out.Jobs.Queue.Redis.Password != "" {
		out.Jobs.Queue.Redis.Password = "****"
	}
	if out.Security.Tokens.Secret != "" {
		out.Security.Tokens.Secret = "****"
	}
	if len(out.Telemetry.Tracing.Headers) > 0 {
		masked := make(map[string]string, len(out.Telemetry.Tracing.Headers))
		for k := range out.Telemetry.Tracing.Headers {
			masked[k] = "****"
		}
		out.Telemetry.Tracing.Headers = masked
	}
	if len(out.Security.Keys) > 0 {
		keysCopy := make([]KeyConfig, len(out.Security.Keys))
		copy(keysCopy, out.Security.Keys)
		for i := range keysCopy {
			if keysCopy[i].Key != "" {
				keysCopy[i].Key = "****"
			}
		}
		out.Security.Keys = keysCopy
	}
	if out.Jobs.Queue.Redis.Address != "" {
		out.Jobs.Queue.Redis.Address = redactURLUserInfo(out.Jobs.Queue.Redis.Address)
	}
	if out.Jobs.WebhookSecret != "" {
		out.Jobs.WebhookSecret = "****"
	}
	if out.Jobs.Results.S3.SecretKey != "" {
		out.Jobs.Results.S3.SecretKey = "****"
	}
	if out.Jobs.Results.S3.SessionToken != "" {
		out.Jobs.Results.S3.SessionToken = "****"
	}
	if out.Security.RateLimit.Redis.Address != "" {
		out.Security.RateLimit.Redis.Address = redactURLUserInfo(out.Security.RateLimit.Redis.Address)
	}
	return out
}

func redactURLUserInfo(raw string) string {
	at := strings.LastIndex(raw, "@")
	if at < 0 {
		return raw
	}
	scheme := strings.Index(raw, "://")
	if scheme < 0 {
		return "***@" + raw[at+1:]
	}
	return raw[:scheme+3] + "***@" + raw[at+1:]
}

// AuthRequired reports whether regular endpoints need an API key.
func (c *Config) AuthRequired() bool {
	return len(c.Security.APIKeys) > 0 || len(c.Security.Tenants) > 0 || len(c.Security.Keys) > 0
}

// AuditLogPath returns the audit log file.
func (c *Config) AuditLogPath() string {
	if p := strings.TrimSpace(c.Logging.Audit.Path); p != "" {
		return os.ExpandEnv(p)
	}
	return filepath.Join(c.ResolvedDataDir(), "audit.log")
}

// KeysFilePath returns the file for keys managed through the admin API.
func (c *Config) KeysFilePath() string {
	if p := strings.TrimSpace(c.Security.KeysFile); p != "" {
		return os.ExpandEnv(p)
	}
	return filepath.Join(c.ResolvedDataDir(), "keys.json")
}

// Tenant returns the tenant owning key, or nil.
func (c *Config) Tenant(key string) *TenantConfig {
	if key == "" {
		return nil
	}
	for i := range c.Security.Tenants {
		for _, k := range c.Security.Tenants[i].Keys {
			if subtle.ConstantTimeCompare([]byte(k), []byte(key)) == 1 {
				return &c.Security.Tenants[i]
			}
		}
	}
	return nil
}

// TenantByName returns the tenant with the given name, or nil.
func (c *Config) TenantByName(name string) *TenantConfig {
	for i := range c.Security.Tenants {
		if c.Security.Tenants[i].Name == name {
			return &c.Security.Tenants[i]
		}
	}
	return nil
}

// EffectiveAdminKeys returns the keys accepted for admin endpoints: the
// configured admin keys (falling back to the plain API keys) plus the keys
// of admin tenants.
func (c *Config) EffectiveAdminKeys() []string {
	var keys []string
	if len(c.Security.AdminKeys) > 0 {
		keys = append(keys, c.Security.AdminKeys...)
	} else {
		keys = append(keys, c.Security.APIKeys...)
	}
	for _, t := range c.Security.Tenants {
		if t.Admin {
			keys = append(keys, t.Keys...)
		}
	}
	return keys
}

// LoadFile reads a YAML or JSON configuration file into cfg (merging over the
// existing values).
func LoadFile(cfg *Config, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config file: %w", err)
	}
	return Unmarshal(cfg, data, filepath.Ext(path))
}

// Unmarshal merges a configuration document into cfg. The format is chosen
// from ext (".json" or ".yaml"/".yml"); YAML is a superset of JSON so unknown
// extensions fall back to YAML.
func Unmarshal(cfg *Config, data []byte, ext string) error {
	switch strings.ToLower(ext) {
	case ".json":
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(cfg); err != nil {
			return fmt.Errorf("parse json config: %w", err)
		}
	default:
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(cfg); err != nil {
			if errors.Is(err, errEOF()) || strings.Contains(err.Error(), "EOF") && len(strings.TrimSpace(string(data))) == 0 {
				return nil
			}
			return fmt.Errorf("parse yaml config: %w", err)
		}
	}
	return nil
}

func errEOF() error { return errors.New("EOF") }

// DiscoverFile returns the first configuration file found at the conventional
// locations, or "" when none exists.
func DiscoverFile() string {
	candidates := []string{
		"surfmonkey.yaml", "surfmonkey.yml", "surfmonkey.json",
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		candidates = append(candidates, filepath.Join(xdg, "surfmonkey", "config.yaml"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".config", "surfmonkey", "config.yaml"),
			filepath.Join(home, ".surfmonkey.yaml"),
		)
	}
	candidates = append(candidates, "/etc/surfmonkey/config.yaml", "/etc/surfmonkey/config.yml", "/etc/surfmonkey/config.json")
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// MarshalYAML renders the configuration as a commented YAML document.
func (c *Config) MarshalYAMLDocument() ([]byte, error) {
	var node yaml.Node
	if err := node.Encode(c); err != nil {
		return nil, err
	}
	annotate(&node, "")
	out, err := yaml.Marshal(&node)
	if err != nil {
		return nil, err
	}
	header := "# Surfmonkey configuration.\n# Every value can also be set with environment variables (SURFMONKEY_SECTION_KEY)\n# or command line flags (--section.key). See the documentation for details.\n\n"
	return append([]byte(header), out...), nil
}

// annotate adds the doc tags as YAML comments.
func annotate(n *yaml.Node, path string) {
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		annotate(n.Content[0], path)
		return
	}
	if n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		val := n.Content[i+1]
		p := key.Value
		if path != "" {
			p = path + "." + key.Value
		}
		if doc := docFor(p); doc != "" {
			key.HeadComment = doc
		}
		annotate(val, p)
	}
}

// DefaultDataDir returns the directory used for state that outlives a
// process when dataDir is not configured: the per-user state directory
// ($XDG_STATE_HOME or ~/.local/state/surfmonkey on Linux, ~/Library/Application
// Support/surfmonkey on macOS, %LocalAppData%\surfmonkey\state on Windows) or,
// without a home directory, a directory below the system temporary directory.
func DefaultDataDir() string {
	switch runtime.GOOS {
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, "Library", "Application Support", "surfmonkey")
		}
	case "windows":
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return filepath.Join(dir, "surfmonkey", "state")
		}
	default:
		if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
			return filepath.Join(dir, "surfmonkey")
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, ".local", "state", "surfmonkey")
		}
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("surfmonkey-%d", os.Getuid()), "state")
}

// ResolvedNodeName returns server.nodeName or the host name.
func (c *Config) ResolvedNodeName() string {
	if n := strings.TrimSpace(c.Server.NodeName); n != "" {
		return n
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "surfmonkey"
	}
	if len(host) > 63 {
		host = host[:63]
	}
	return host
}

// ResolvedDataDir returns the configured data directory or the default.
func (c *Config) ResolvedDataDir() string {
	if strings.TrimSpace(c.DataDir) == "" {
		return DefaultDataDir()
	}
	return os.ExpandEnv(c.DataDir)
}

// JobQueueRedis returns the Redis connection of the shared job queue:
// jobs.queue.redis, or the rate limiter's Redis when no address is set.
func (c *Config) JobQueueRedis() RedisConnection {
	r := c.Jobs.Queue.Redis
	if strings.TrimSpace(r.Address) != "" {
		return r
	}
	rl := c.Security.RateLimit.Redis
	return RedisConnection{Address: rl.Address, Username: rl.Username, Password: rl.Password, DB: rl.DB, TLS: rl.TLS, Timeout: r.Timeout}
}

// SessionSnapshotPath returns the file sessions are snapshotted to.
func (c *Config) SessionSnapshotPath() string {
	if p := strings.TrimSpace(c.Sessions.Persistence.Path); p != "" {
		return os.ExpandEnv(p)
	}
	return filepath.Join(c.ResolvedDataDir(), "sessions.json")
}

// JobDatabasePath returns the sqlite file for job persistence.
func (c *Config) JobDatabasePath() string {
	if p := strings.TrimSpace(c.Jobs.Persistence.Path); p != "" {
		return os.ExpandEnv(p)
	}
	return filepath.Join(c.ResolvedDataDir(), "jobs.db")
}
