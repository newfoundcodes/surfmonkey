package browser

import (
	"encoding/json"
	"math"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/pdfx"
)

// Millis is a duration expressed in milliseconds in JSON.
type Millis int64

// Duration converts the value to a time.Duration.
func (m Millis) Duration() time.Duration { return time.Duration(m) * time.Millisecond }

// Viewport describes the emulated screen.
type Viewport struct {
	Width             int     `json:"width" doc:"Viewport width in CSS pixels." example:"1280" min:"1" max:"10000"`
	Height            int     `json:"height" doc:"Viewport height in CSS pixels." example:"800" min:"1" max:"20000"`
	DeviceScaleFactor float64 `json:"deviceScaleFactor,omitempty" doc:"Device pixel ratio. Defaults to 1." example:"2"`
	Mobile            bool    `json:"mobile,omitempty" doc:"Emulate a mobile device (viewport meta tag, overlay scrollbars, text autosizing)."`
	HasTouch          bool    `json:"hasTouch,omitempty" doc:"Enable touch event emulation."`
	Landscape         bool    `json:"landscape,omitempty" doc:"Use landscape orientation when mobile."`
}

// Geolocation overrides navigator.geolocation.
type Geolocation struct {
	Latitude  float64 `json:"latitude" doc:"Latitude in degrees." example:"37.7749"`
	Longitude float64 `json:"longitude" doc:"Longitude in degrees." example:"-122.4194"`
	Accuracy  float64 `json:"accuracy,omitempty" doc:"Accuracy in meters. Defaults to 1."`
}

// Validate rejects coordinates that do not exist, so that they are reported as the caller's mistake.
func (g Geolocation) Validate() error {
	if g.Latitude < -90 || g.Latitude > 90 || math.IsNaN(g.Latitude) {
		return NewError(CodeInvalidArgument, "latitude must be between -90 and 90")
	}
	if g.Longitude < -180 || g.Longitude > 180 || math.IsNaN(g.Longitude) {
		return NewError(CodeInvalidArgument, "longitude must be between -180 and 180")
	}
	if g.Accuracy < 0 || math.IsNaN(g.Accuracy) {
		return NewError(CodeInvalidArgument, "accuracy must not be negative")
	}
	return nil
}

// NetworkConditions throttles the network.
type NetworkConditions struct {
	Offline            bool    `json:"offline,omitempty" doc:"Emulate a disconnected network."`
	LatencyMs          float64 `json:"latencyMs,omitempty" doc:"Minimum latency in milliseconds."`
	DownloadThroughput float64 `json:"downloadThroughput,omitempty" doc:"Maximum download throughput in bytes per second. -1 disables throttling."`
	UploadThroughput   float64 `json:"uploadThroughput,omitempty" doc:"Maximum upload throughput in bytes per second. -1 disables throttling."`
	ConnectionType     string  `json:"connectionType,omitempty" doc:"Connection type reported to the page." enum:"none,cellular2g,cellular3g,cellular4g,bluetooth,ethernet,wifi,wimax,other"`
}

// connectionTypes are the connection types the protocol knows.
var connectionTypes = map[string]bool{"none": true, "cellular2g": true, "cellular3g": true, "cellular4g": true, "bluetooth": true, "ethernet": true, "wifi": true, "wimax": true, "other": true}

// Validate rejects values the browser would refuse, so that they are reported as the caller's mistake.
func (c NetworkConditions) Validate() error {
	if c.ConnectionType != "" && !connectionTypes[c.ConnectionType] {
		return NewError(CodeInvalidArgument, "connectionType %q is not one of none, cellular2g, cellular3g, cellular4g, bluetooth, ethernet, wifi, wimax, other", c.ConnectionType)
	}
	if c.LatencyMs < 0 {
		return NewError(CodeInvalidArgument, "latencyMs must not be negative")
	}
	if c.DownloadThroughput < -1 || c.UploadThroughput < -1 {
		return NewError(CodeInvalidArgument, "downloadThroughput and uploadThroughput must be -1 (unthrottled) or a number of bytes per second")
	}
	return nil
}

// Credentials are HTTP authentication credentials.
type Credentials struct {
	Username string `json:"username" doc:"User name for HTTP Basic/Digest authentication."`
	Password string `json:"password" doc:"Password for HTTP Basic/Digest authentication."`
}

// Cookie is a browser cookie.
type Cookie struct {
	Name     string  `json:"name" doc:"Cookie name." example:"session"`
	Value    string  `json:"value" doc:"Cookie value."`
	URL      string  `json:"url,omitempty" doc:"Request URL used to derive domain and path when they are omitted."`
	Domain   string  `json:"domain,omitempty" doc:"Cookie domain." example:"example.com"`
	Path     string  `json:"path,omitempty" doc:"Cookie path. Defaults to /."`
	Expires  float64 `json:"expires,omitempty" doc:"Expiry as seconds since the Unix epoch. -1 or 0 means a session cookie."`
	HTTPOnly bool    `json:"httpOnly,omitempty" doc:"Cookie is not accessible to JavaScript."`
	Secure   bool    `json:"secure,omitempty" doc:"Cookie is only sent over HTTPS."`
	SameSite string  `json:"sameSite,omitempty" doc:"SameSite attribute." enum:"Strict,Lax,None"`
	Session  bool    `json:"session,omitempty" doc:"True for session cookies (read only)."`
	Size     int64   `json:"size,omitempty" doc:"Cookie size in bytes (read only)."`
	Priority string  `json:"priority,omitempty" doc:"Cookie priority (read only)." enum:"Low,Medium,High"`
}

// RGBA is a colour with alpha.
type RGBA struct {
	R int     `json:"r" doc:"Red channel 0-255." min:"0" max:"255"`
	G int     `json:"g" doc:"Green channel 0-255." min:"0" max:"255"`
	B int     `json:"b" doc:"Blue channel 0-255." min:"0" max:"255"`
	A float64 `json:"a" doc:"Alpha channel 0-1." min:"0" max:"1"`
}

// InterceptRule describes how matching network requests are handled.
type InterceptRule struct {
	ID            string            `json:"id,omitempty" doc:"Rule identifier. Generated when empty."`
	URLPattern    string            `json:"urlPattern,omitempty" doc:"Glob pattern matched against the request URL (* and ? wildcards). Matches everything when empty." example:"*://*.doubleclick.net/*"`
	URLRegex      string            `json:"urlRegex,omitempty" doc:"RE2 regular expression matched against the request URL."`
	ResourceTypes []string          `json:"resourceTypes,omitempty" doc:"Only match these resource types (Document, Stylesheet, Image, Media, Font, Script, TextTrack, XHR, Fetch, EventSource, WebSocket, Manifest, Other)."`
	Methods       []string          `json:"methods,omitempty" doc:"Only match these HTTP methods."`
	Action        string            `json:"action" doc:"What to do with matching requests." enum:"block,fulfill,modify,continue,delay" example:"block"`
	ErrorReason   string            `json:"errorReason,omitempty" doc:"Network error used by the block action." enum:"Failed,Aborted,TimedOut,AccessDenied,ConnectionClosed,ConnectionReset,ConnectionRefused,ConnectionAborted,ConnectionFailed,NameNotResolved,InternetDisconnected,AddressUnreachable,BlockedByClient,BlockedByResponse"`
	Status        int               `json:"status,omitempty" doc:"Response status for the fulfill action." example:"200"`
	Headers       map[string]string `json:"headers,omitempty" doc:"Response headers (fulfill) or request headers to set (modify)."`
	RemoveHeaders []string          `json:"removeHeaders,omitempty" doc:"Request headers to remove (modify)."`
	Body          string            `json:"body,omitempty" doc:"Response body for fulfill, or request body for modify."`
	BodyBase64    bool              `json:"bodyBase64,omitempty" doc:"Body is base64 encoded binary."`
	ContentType   string            `json:"contentType,omitempty" doc:"Content-Type header for the fulfill action." example:"application/json"`
	URL           string            `json:"url,omitempty" doc:"Rewrite the request URL (modify)."`
	Method        string            `json:"method,omitempty" doc:"Override the request method (modify)."`
	DelayMs       int               `json:"delayMs,omitempty" doc:"Delay before the request continues (delay action, or combined with modify/continue)."`
	Once          bool              `json:"once,omitempty" doc:"Remove the rule after its first match."`
	Hits          int64             `json:"hits,omitempty" doc:"Number of requests that matched this rule (read only)."`
}

// EmulationOptions configure how a page presents itself to websites.
type EmulationOptions struct {
	Device              string             `json:"device,omitempty" doc:"Name of a device preset from GET /api/v1/reference/devices. Sets viewport, user agent and touch support." example:"iPhone 14 Pro"`
	Viewport            *Viewport          `json:"viewport,omitempty" doc:"Viewport override. Applied after the device preset."`
	UserAgent           string             `json:"userAgent,omitempty" doc:"User-Agent override."`
	AcceptLanguage      string             `json:"acceptLanguage,omitempty" doc:"Accept-Language header value." example:"de-DE,de;q=0.9"`
	Platform            string             `json:"platform,omitempty" doc:"navigator.platform override." example:"Win32"`
	Locale              string             `json:"locale,omitempty" doc:"Locale override (Intl, navigator.language)." example:"fr-FR"`
	Timezone            string             `json:"timezone,omitempty" doc:"IANA timezone override." example:"Europe/Berlin"`
	Geolocation         *Geolocation       `json:"geolocation,omitempty" doc:"Geolocation override. Also grants the geolocation permission."`
	ColorScheme         string             `json:"colorScheme,omitempty" doc:"prefers-color-scheme media feature." enum:"light,dark,no-preference"`
	ReducedMotion       string             `json:"reducedMotion,omitempty" doc:"prefers-reduced-motion media feature." enum:"reduce,no-preference"`
	ForcedColors        string             `json:"forcedColors,omitempty" doc:"forced-colors media feature." enum:"active,none"`
	Contrast            string             `json:"contrast,omitempty" doc:"prefers-contrast media feature." enum:"more,less,no-preference"`
	ReducedTransparency string             `json:"reducedTransparency,omitempty" doc:"prefers-reduced-transparency media feature." enum:"reduce,no-preference"`
	Media               string             `json:"media,omitempty" doc:"CSS media type to emulate." enum:"screen,print"`
	JavaScriptEnabled   *bool              `json:"javaScriptEnabled,omitempty" doc:"Disable JavaScript execution when false."`
	Network             *NetworkConditions `json:"network,omitempty" doc:"Network throttling. Mutually exclusive with networkPreset."`
	NetworkPreset       string             `json:"networkPreset,omitempty" doc:"Name of a network preset from GET /api/v1/reference/network-presets." example:"slow-3g"`
	CPUThrottlingRate   float64            `json:"cpuThrottlingRate,omitempty" doc:"CPU slowdown factor (1 = no throttling, 4 = four times slower)." example:"4"`
	HideScrollbars      bool               `json:"hideScrollbars,omitempty" doc:"Hide scrollbars."`
	VisionDeficiency    string             `json:"visionDeficiency,omitempty" doc:"Simulate a vision deficiency." enum:"none,blurredVision,reducedContrast,achromatopsia,deuteranopia,protanopia,tritanopia"`
	AutoDarkMode        *bool              `json:"autoDarkMode,omitempty" doc:"Force Chromium's automatic dark mode."`
	Permissions         []string           `json:"permissions,omitempty" doc:"Permissions granted to the page origin (geolocation, notifications, camera, microphone, clipboard-read, clipboard-write, midi, ...)."`
	IgnoreHTTPSErrors   bool               `json:"ignoreHttpsErrors,omitempty" doc:"Ignore TLS certificate errors."`
	BypassCSP           bool               `json:"bypassCsp,omitempty" doc:"Bypass the page Content-Security-Policy (needed to inject scripts on strict sites)."`
	HardwareConcurrency int                `json:"hardwareConcurrency,omitempty" doc:"navigator.hardwareConcurrency override."`
	BackgroundColor     *RGBA              `json:"backgroundColor,omitempty" doc:"Default background colour. Use alpha 0 for transparent screenshots."`
	DisableCache        bool               `json:"disableCache,omitempty" doc:"Disable the HTTP cache."`
	ServiceWorkers      string             `json:"serviceWorkers,omitempty" doc:"allow (default) or block: blocking makes navigator.serviceWorker.register reject and bypasses workers that are already installed for the origin." enum:"allow,block"`
	BypassServiceWorker *bool              `json:"bypassServiceWorker,omitempty" doc:"Send the page's requests straight to the network even when a service worker controls the origin."`
	ExtraHeaders        map[string]string  `json:"extraHeaders,omitempty" doc:"Headers sent with every request made by the page." example:"{\"X-Debug\":\"1\"}"`
	BlockURLs           []string           `json:"blockUrls,omitempty" doc:"URL patterns to block (Chromium wildcard syntax)." example:"[\"*.google-analytics.com*\"]"`
	BlockResourceTypes  []string           `json:"blockResourceTypes,omitempty" doc:"Resource types to block (Image, Stylesheet, Font, Media, Script, XHR, Fetch, WebSocket, ...)."`
	BlockPresets        []string           `json:"blockPresets,omitempty" doc:"Named sets of requests to block: fast-text (images, media and fonts) and no-trackers (advertising, analytics and tracking hosts from the list that comes with Surfmonkey). They add to blockUrls, blockResourceTypes and browser.blockedUrls, and stay on for as long as the page does; a popup is a page of its own." enum:"fast-text,no-trackers" example:"[\"no-trackers\"]"`
	Credentials         *Credentials       `json:"credentials,omitempty" doc:"HTTP authentication credentials."`
	InjectScripts       []string           `json:"injectScripts,omitempty" doc:"JavaScript sources evaluated in every new document before any page script."`
	InjectScriptIDs     []string           `json:"injectScriptIds,omitempty" doc:"Ids of scripts pre-registered on the server (security.scripts.dir) evaluated in every new document, in addition to injectScripts; allowed even when client JavaScript is disabled." example:"[\"cookie-banner\"]"`
	InjectStyles        []string           `json:"injectStyles,omitempty" doc:"CSS sources injected into every new document."`
	Fonts               []FontFace         `json:"fonts,omitempty" doc:"Web fonts made available to every document as @font-face rules (uploaded as base64 or referenced by URL), for rendering HTML with brand fonts without installing them on the server."`
	Cookies             []Cookie           `json:"cookies,omitempty" doc:"Cookies set before navigating."`
	InterceptRules      []InterceptRule    `json:"interceptRules,omitempty" doc:"Network interception rules applied before navigating."`
	TouchEmulation      *bool              `json:"touchEmulation,omitempty" doc:"Force touch event emulation on or off."`
	FocusEmulation      *bool              `json:"focusEmulation,omitempty" doc:"Pretend the page is always focused."`
	DocumentCookieOff   bool               `json:"documentCookieDisabled,omitempty" doc:"Make document.cookie inaccessible to scripts."`
	ScriptExecutionOff  bool               `json:"-"`
	UserAgentClientHint *UAClientHints     `json:"userAgentMetadata,omitempty" doc:"User-Agent client hints (Sec-CH-UA-*) sent alongside the user agent."`
}

// FontFace describes a font to register with @font-face.
type FontFace struct {
	Family        string `json:"family" doc:"font-family name pages refer to." example:"Brand Sans"`
	ContentBase64 string `json:"contentBase64,omitempty" doc:"Font file (woff2, woff, ttf, otf) base64 encoded. Mutually exclusive with url."`
	URL           string `json:"url,omitempty" doc:"URL of the font file (fetched by the browser, subject to the URL policy)."`
	Format        string `json:"format,omitempty" doc:"Font format hint (woff2, woff, truetype, opentype). Derived from the data or URL when empty." enum:"woff2,woff,truetype,opentype"`
	Weight        string `json:"weight,omitempty" doc:"font-weight descriptor, e.g. 400 or 100 900." example:"400"`
	Style         string `json:"style,omitempty" doc:"font-style descriptor." enum:"normal,italic,oblique"`
	Display       string `json:"display,omitempty" doc:"font-display descriptor." enum:"auto,block,swap,fallback,optional"`
	UnicodeRange  string `json:"unicodeRange,omitempty" doc:"unicode-range descriptor." example:"U+0000-00FF"`
}

// UAClientHints configures Sec-CH-UA headers.
type UAClientHints struct {
	Platform        string `json:"platform" doc:"Platform brand." example:"Windows"`
	PlatformVersion string `json:"platformVersion,omitempty" doc:"Platform version." example:"10.0.0"`
	Architecture    string `json:"architecture,omitempty" doc:"CPU architecture." example:"x86"`
	Model           string `json:"model,omitempty" doc:"Device model."`
	Mobile          bool   `json:"mobile,omitempty" doc:"Mobile hint."`
	Brands          []struct {
		Brand   string `json:"brand" doc:"Brand name." example:"Chromium"`
		Version string `json:"version" doc:"Major version." example:"120"`
	} `json:"brands,omitempty" doc:"Brand list."`
}

// NavigateOptions control how a page is loaded.
type NavigateOptions struct {
	URL             string            `json:"url,omitempty" doc:"Absolute URL to open. Mutually exclusive with html." example:"https://example.com"`
	HTML            string            `json:"html,omitempty" doc:"Render this HTML instead of fetching a URL."`
	BaseURL         string            `json:"baseUrl,omitempty" doc:"Origin used when rendering html so that relative resources resolve." example:"https://example.com/"`
	Method          string            `json:"method,omitempty" doc:"HTTP method for the document request." enum:"GET,POST,PUT,PATCH,DELETE,HEAD,OPTIONS"`
	Body            string            `json:"body,omitempty" doc:"Request body for the document request."`
	BodyBase64      bool              `json:"bodyBase64,omitempty" doc:"Body is base64 encoded."`
	Headers         map[string]string `json:"headers,omitempty" doc:"Headers for the document request (also applied to subsequent requests when extraHeaders is empty)." example:"{\"Authorization\":\"Bearer token\"}"`
	Referer         string            `json:"referer,omitempty" doc:"Referer header for the navigation."`
	WaitUntil       string            `json:"waitUntil,omitempty" doc:"Lifecycle event that completes the navigation." enum:"load,domcontentloaded,networkidle,networkalmostidle,commit,none" example:"networkidle"`
	WaitForSelector string            `json:"waitForSelector,omitempty" doc:"CSS selector that must be present before continuing." example:"#app"`
	WaitForVisible  bool              `json:"waitForVisible,omitempty" doc:"Also require waitForSelector to be visible."`
	WaitForFunction string            `json:"waitForFunction,omitempty" doc:"JavaScript expression polled until truthy." example:"window.__ready === true"`
	WaitForTimeout  Millis            `json:"waitForTimeout,omitempty" doc:"Extra delay in milliseconds after the page loaded." example:"500"`
	WaitForURL      string            `json:"waitForUrl,omitempty" doc:"Glob the final URL must match (useful after redirects or SPA routing)."`
	Timeout         Millis            `json:"timeout,omitempty" doc:"Navigation timeout in milliseconds. Defaults to the server request timeout." example:"30000"`
	FailOnHTTPError bool              `json:"failOnHttpError,omitempty" doc:"Fail when the document response status is 400 or higher."`
	FailOnNetError  *bool             `json:"failOnNetworkError,omitempty" doc:"Fail when the navigation results in a network error (default true). Set false to capture Chromium error pages."`
}

// RedirectHop is one hop of a redirect chain.
type RedirectHop struct {
	URL      string `json:"url" doc:"URL that redirected."`
	Status   int    `json:"status" doc:"HTTP status of the redirect response."`
	Location string `json:"location,omitempty" doc:"Target of the redirect."`
}

// TLSInfo describes the TLS connection of the main document.
type TLSInfo struct {
	Protocol             string   `json:"protocol" doc:"TLS protocol version." example:"TLS 1.3"`
	Cipher               string   `json:"cipher" doc:"Cipher suite."`
	KeyExchange          string   `json:"keyExchange,omitempty" doc:"Key exchange algorithm."`
	Issuer               string   `json:"issuer" doc:"Certificate issuer."`
	SubjectName          string   `json:"subjectName" doc:"Certificate subject."`
	SANList              []string `json:"sanList,omitempty" doc:"Subject alternative names."`
	ValidFrom            int64    `json:"validFrom" doc:"Not-before as Unix seconds."`
	ValidTo              int64    `json:"validTo" doc:"Not-after as Unix seconds."`
	CertificateID        int64    `json:"certificateId,omitempty" doc:"Browser internal certificate id."`
	SecurityState        string   `json:"securityState,omitempty" doc:"Security state reported by the browser."`
	EncryptedClientHello bool     `json:"encryptedClientHello,omitempty" doc:"Whether ECH was used."`
}

// NavigateResult summarises a completed navigation.
type NavigateResult struct {
	URL          string            `json:"url" doc:"Final URL after redirects." example:"https://example.com/"`
	RequestedURL string            `json:"requestedUrl,omitempty" doc:"URL that was requested."`
	Title        string            `json:"title,omitempty" doc:"Document title."`
	Status       int               `json:"status,omitempty" doc:"HTTP status of the document response." example:"200"`
	StatusText   string            `json:"statusText,omitempty" doc:"HTTP status text."`
	Headers      map[string]string `json:"headers,omitempty" doc:"Response headers of the document."`
	MimeType     string            `json:"mimeType,omitempty" doc:"Document MIME type." example:"text/html"`
	Charset      string            `json:"charset,omitempty" doc:"Document charset."`
	RemoteIP     string            `json:"remoteIp,omitempty" doc:"IP address the document was fetched from."`
	RemotePort   int               `json:"remotePort,omitempty" doc:"Remote port."`
	Protocol     string            `json:"protocol,omitempty" doc:"Network protocol (h2, http/1.1, ...)."`
	FromCache    bool              `json:"fromCache,omitempty" doc:"Document served from cache."`
	Redirects    []RedirectHop     `json:"redirects,omitempty" doc:"Redirect chain."`
	TLS          *TLSInfo          `json:"tls,omitempty" doc:"TLS details when the document was fetched over HTTPS."`
	ErrorText    string            `json:"errorText,omitempty" doc:"Network error text when the navigation failed (e.g. net::ERR_NAME_NOT_RESOLVED)."`
	LoaderID     string            `json:"loaderId,omitempty" doc:"Loader id of the navigation."`
	DurationMs   int64             `json:"durationMs" doc:"Time spent navigating and waiting."`
	Timing       *NavigationTiming `json:"timing,omitempty" doc:"Navigation timing captured from the page."`
}

// NavigationTiming is a subset of the Navigation Timing API.
type NavigationTiming struct {
	DomainLookupMs      float64 `json:"domainLookupMs" doc:"DNS lookup time."`
	ConnectMs           float64 `json:"connectMs" doc:"TCP (and TLS) connect time."`
	TTFBMs              float64 `json:"ttfbMs" doc:"Time to first byte."`
	ResponseMs          float64 `json:"responseMs" doc:"Response download time."`
	DomInteractiveMs    float64 `json:"domInteractiveMs" doc:"Time until DOM interactive."`
	DomContentLoadedMs  float64 `json:"domContentLoadedMs" doc:"Time until DOMContentLoaded."`
	DomCompleteMs       float64 `json:"domCompleteMs" doc:"Time until DOM complete."`
	LoadEventMs         float64 `json:"loadEventMs" doc:"Time until the load event finished."`
	FirstPaintMs        float64 `json:"firstPaintMs,omitempty" doc:"First paint."`
	FirstContentfulMs   float64 `json:"firstContentfulPaintMs,omitempty" doc:"First contentful paint."`
	LargestContentfulMs float64 `json:"largestContentfulPaintMs,omitempty" doc:"Largest contentful paint (if observed)."`
	TransferSize        int64   `json:"transferSize,omitempty" doc:"Transfer size of the document."`
	ResourceCount       int     `json:"resourceCount" doc:"Number of resource timing entries."`
	ResourceBytes       int64   `json:"resourceBytes" doc:"Total transfer size of resources."`
}

// Rect is a rectangle in CSS pixels.
type Rect struct {
	X      float64 `json:"x" doc:"Left offset."`
	Y      float64 `json:"y" doc:"Top offset."`
	Width  float64 `json:"width" doc:"Width."`
	Height float64 `json:"height" doc:"Height."`
	Scale  float64 `json:"scale,omitempty" doc:"Scale factor applied to the clip. Defaults to 1."`
}

// FrameRef scopes an operation to a frame other than the main one. Either
// field selects the frame; both empty means the main frame.
type FrameRef struct {
	FrameID       string `json:"frameId,omitempty" doc:"Run inside this frame (ids come from GET …/frames and frame events) instead of the main frame."`
	FrameSelector string `json:"frameSelector,omitempty" doc:"Run inside the frame of the <iframe> matching this selector, resolved in the main frame (chain selectors with >> for nested frames)." example:"iframe#checkout"`
}

// IsMain reports whether the reference points at the main frame.
func (f FrameRef) IsMain() bool { return f.FrameID == "" && f.FrameSelector == "" }

// ElementRef identifies one element: a selector and the frame it lives in.
//
// Selectors accept several engines, chained with " >> ": css (default, with
// ">>>" to pierce open shadow roots), xpath, text=…, role=button[name=Save],
// testid=…, aria=…, label=…, id=…, name=…, placeholder=…, alt=…, title=…,
// plus the filters nth=N and visible=true.
type ElementRef struct {
	Selector string `json:"selector" doc:"Selector of the element: CSS by default, or an engine prefix such as text=, role=, testid=, xpath= chained with >>." example:"#email"`
	FrameRef
}

// ScreenshotOptions configure image capture.
type ScreenshotOptions struct {
	Format   string `json:"format,omitempty" doc:"Image format." enum:"png,jpeg,webp" example:"png"`
	Quality  int    `json:"quality,omitempty" doc:"Compression quality 0-100 for jpeg and webp." example:"85" min:"0" max:"100"`
	FullPage bool   `json:"fullPage,omitempty" doc:"Capture the whole scrollable page instead of the viewport."`
	Selector string `json:"selector,omitempty" doc:"Capture only the first element matching this selector (CSS, text=, role=, … see ElementRef)." example:"#hero"`
	FrameRef
	Clip                  *Rect    `json:"clip,omitempty" doc:"Capture only this region (page coordinates)."`
	OmitBackground        bool     `json:"omitBackground,omitempty" doc:"Make the default white background transparent (png/webp)."`
	CaptureBeyondViewport *bool    `json:"captureBeyondViewport,omitempty" doc:"Allow capturing content outside the viewport. Defaults to true for fullPage/clip/selector."`
	OptimizeForSpeed      bool     `json:"optimizeForSpeed,omitempty" doc:"Prefer encoding speed over size."`
	HideSelectors         []string `json:"hideSelectors,omitempty" doc:"Elements to hide (visibility:hidden) before capturing." example:"[\".cookie-banner\"]"`
	RemoveSelectors       []string `json:"removeSelectors,omitempty" doc:"Elements to remove from the DOM before capturing."`
	HighlightSelector     string   `json:"highlightSelector,omitempty" doc:"Draw an outline around matching elements before capturing."`
	ScrollToBottom        bool     `json:"scrollToBottom,omitempty" doc:"Scroll through the page first to trigger lazy loaded content."`
	ScrollDelayMs         int      `json:"scrollDelayMs,omitempty" doc:"Pause between scroll steps when scrollToBottom is set." example:"100"`
	DelayMs               int      `json:"delayMs,omitempty" doc:"Pause right before capturing." example:"250"`
	Scale                 float64  `json:"scale,omitempty" doc:"Scale factor for element and clip screenshots." example:"2"`
	DisableAnimations     bool     `json:"disableAnimations,omitempty" doc:"Freeze CSS animations and transitions before capturing."`
	WaitForFonts          *bool    `json:"waitForFonts,omitempty" doc:"Wait for document.fonts.ready (default true)."`
	Encoding              string   `json:"encoding,omitempty" doc:"How the image is returned: raw binary, base64 text, or a JSON envelope." enum:"binary,base64,json" example:"binary"`
	Padding               float64  `json:"padding,omitempty" doc:"Extra CSS pixels captured around an element or clip region." example:"16"`
	MaskSelectors         []string `json:"maskSelectors,omitempty" doc:"Elements to cover with a solid box before capturing (hides dynamic content without changing layout)." example:"[\".ad\",\"time\"]"`
	MaskColor             string   `json:"maskColor,omitempty" doc:"CSS colour of the mask boxes (default #FF00FF)." example:"#000"`
	HideCaret             bool     `json:"hideCaret,omitempty" doc:"Hide the text cursor in focused inputs."`
	Media                 string   `json:"media,omitempty" doc:"CSS media type emulated for this capture only." enum:"screen,print"`
	ColorScheme           string   `json:"colorScheme,omitempty" doc:"prefers-color-scheme emulated for this capture only." enum:"light,dark"`
	MaxWidth              int      `json:"-"`
}

// PDFOptions configure PDF generation.
type PDFOptions struct {
	Landscape           bool           `json:"landscape,omitempty" doc:"Landscape orientation."`
	DisplayHeaderFooter bool           `json:"displayHeaderFooter,omitempty" doc:"Print header and footer templates."`
	HeaderTemplate      string         `json:"headerTemplate,omitempty" doc:"HTML template for the header. Supports date, title, url, pageNumber and totalPages classes."`
	FooterTemplate      string         `json:"footerTemplate,omitempty" doc:"HTML template for the footer."`
	PrintBackground     *bool          `json:"printBackground,omitempty" doc:"Print background graphics (default true)."`
	Scale               float64        `json:"scale,omitempty" doc:"Scale of the webpage rendering (0.1 - 2)." example:"1"`
	Format              string         `json:"format,omitempty" doc:"Paper format." enum:"Letter,Legal,Tabloid,Ledger,A0,A1,A2,A3,A4,A5,A6" example:"A4"`
	Width               string         `json:"width,omitempty" doc:"Paper width with unit (in, cm, mm, px). Overrides format." example:"8.5in"`
	Height              string         `json:"height,omitempty" doc:"Paper height with unit." example:"11in"`
	MarginTop           string         `json:"marginTop,omitempty" doc:"Top margin with unit." example:"1cm"`
	MarginBottom        string         `json:"marginBottom,omitempty" doc:"Bottom margin with unit."`
	MarginLeft          string         `json:"marginLeft,omitempty" doc:"Left margin with unit."`
	MarginRight         string         `json:"marginRight,omitempty" doc:"Right margin with unit."`
	Margin              string         `json:"margin,omitempty" doc:"Shorthand applied to all four margins." example:"10mm"`
	PageRanges          string         `json:"pageRanges,omitempty" doc:"Pages to print, e.g. 1-5, 8, 11-13."`
	PreferCSSPageSize   bool           `json:"preferCssPageSize,omitempty" doc:"Use the CSS @page size instead of the paper format."`
	Tagged              bool           `json:"tagged,omitempty" doc:"Generate a tagged (accessible) PDF."`
	Outline             bool           `json:"outline,omitempty" doc:"Generate a document outline from headings."`
	EmulateMedia        string         `json:"emulateMedia,omitempty" doc:"CSS media type used when rendering." enum:"screen,print" example:"print"`
	DelayMs             int            `json:"delayMs,omitempty" doc:"Pause right before printing."`
	Encoding            string         `json:"encoding,omitempty" doc:"How the PDF is returned." enum:"binary,base64,json"`
	HeaderTemplateURL   string         `json:"headerTemplateUrl,omitempty" doc:"Fetch the header template HTML from this URL (subject to the URL policy) instead of headerTemplate." example:"https://assets.example.com/pdf/header.html"`
	FooterTemplateURL   string         `json:"footerTemplateUrl,omitempty" doc:"Fetch the footer template HTML from this URL."`
	PageBreakBefore     []string       `json:"pageBreakBefore,omitempty" doc:"Selectors of elements that must start on a new page (CSS break-before: page is injected before printing)." example:"[\"h1\",\".chapter\"]"`
	PageBreakAfter      []string       `json:"pageBreakAfter,omitempty" doc:"Selectors of elements after which a page break is forced."`
	AvoidBreakInside    []string       `json:"avoidBreakInside,omitempty" doc:"Selectors of elements that should not be split across pages." example:"[\"table\",\"figure\"]"`
	Metadata            *pdfx.Metadata `json:"metadata,omitempty" doc:"Document information written into the PDF (title, author, subject, keywords, creator, producer, dates, custom entries). Title defaults to the page title."`
	Info                bool           `json:"info,omitempty" doc:"Return the page count and document information with JSON responses (and X-Surfmonkey-Pages for binary ones)."`
}

// WaitOptions describe a wait condition.
type WaitOptions struct {
	Selector string `json:"selector,omitempty" doc:"Wait for an element matching this selector (CSS, text=, role=, … chained with >>)."`
	State    string `json:"state,omitempty" doc:"Required element state." enum:"attached,visible,hidden,detached,enabled,disabled,selected,checked,unchecked" example:"visible"`
	FrameRef
	Function           string `json:"function,omitempty" doc:"JavaScript expression or function polled until truthy." example:"document.readyState === 'complete'"`
	ScriptID           string `json:"scriptId,omitempty" doc:"Poll a script pre-registered on the server (security.scripts.dir) instead of function; allowed even when client JavaScript is disabled." example:"app-ready"`
	PollingMs          int    `json:"pollingMs,omitempty" doc:"Polling interval for function waits (default raf)."`
	URL                string `json:"url,omitempty" doc:"Glob the current URL must match."`
	LoadState          string `json:"loadState,omitempty" doc:"Wait for a lifecycle state of the current document." enum:"load,domcontentloaded,networkidle,networkalmostidle"`
	Text               string `json:"text,omitempty" doc:"Wait until the page body contains this text."`
	Timeout            Millis `json:"timeout,omitempty" doc:"Maximum wait in milliseconds." example:"10000"`
	DelayMs            int    `json:"delayMs,omitempty" doc:"Unconditional delay in milliseconds."`
	NetworkIdleMs      int    `json:"networkIdleMs,omitempty" doc:"Wait until no requests were in flight for this many milliseconds."`
	RequestPattern     string `json:"requestPattern,omitempty" doc:"Wait until a request matching this glob was sent."`
	ResponsePattern    string `json:"responsePattern,omitempty" doc:"Wait until a response matching this glob was received."`
	WebSocketURL       string `json:"webSocketUrl,omitempty" doc:"Wait until a WebSocket whose URL matches this glob has connected (or, together with webSocketMessage, scope the message wait to it)." example:"wss://*/socket"`
	WebSocketMessage   string `json:"webSocketMessage,omitempty" doc:"Wait until a WebSocket frame whose payload contains or glob-matches this text was sent or received." example:"*\"type\":\"ready\"*"`
	WebSocketDirection string `json:"webSocketDirection,omitempty" doc:"Restrict webSocketMessage to one direction." enum:"sent,received"`
	AfterSeq           int64  `json:"afterSeq,omitempty" doc:"For webSocketMessage: only frames with a sequence number above this value count (use the seq of the last frame you have seen)."`
}

// ConsoleEntry is a buffered console message.
type ConsoleEntry struct {
	Seq       int64           `json:"seq" doc:"Monotonic sequence number."`
	Type      string          `json:"type" doc:"Message type (log, info, warning, error, debug, exception, ...)." example:"error"`
	Text      string          `json:"text" doc:"Message text."`
	Args      json.RawMessage `json:"args,omitempty" doc:"Serialized console arguments."`
	URL       string          `json:"url,omitempty" doc:"Script URL."`
	Line      int64           `json:"line,omitempty" doc:"Line number (1-based)."`
	Column    int64           `json:"column,omitempty" doc:"Column number (1-based)."`
	Source    string          `json:"source,omitempty" doc:"Browser log source (network, security, ...)."`
	Stack     json.RawMessage `json:"stack,omitempty" doc:"Stack trace when available."`
	Timestamp time.Time       `json:"timestamp" doc:"Time of the message."`
}

// NetworkEntry is a buffered request/response pair.
type NetworkEntry struct {
	Seq               int64             `json:"seq" doc:"Monotonic sequence number."`
	RequestID         string            `json:"requestId" doc:"Browser request id."`
	URL               string            `json:"url" doc:"Request URL."`
	Method            string            `json:"method" doc:"HTTP method."`
	ResourceType      string            `json:"resourceType,omitempty" doc:"Resource type (Document, Script, Image, XHR, ...)."`
	RequestHeaders    map[string]string `json:"requestHeaders,omitempty" doc:"Request headers."`
	PostData          string            `json:"postData,omitempty" doc:"Request body when available."`
	Initiator         string            `json:"initiator,omitempty" doc:"Initiator type (parser, script, preload, other)."`
	InitiatorURL      string            `json:"initiatorUrl,omitempty" doc:"Script that initiated the request."`
	FrameID           string            `json:"frameId,omitempty" doc:"Frame that issued the request."`
	DocumentURL       string            `json:"documentUrl,omitempty" doc:"Document the request belongs to."`
	Status            int               `json:"status,omitempty" doc:"Response status."`
	StatusText        string            `json:"statusText,omitempty" doc:"Response status text."`
	ResponseHeaders   map[string]string `json:"responseHeaders,omitempty" doc:"Response headers."`
	MimeType          string            `json:"mimeType,omitempty" doc:"Response MIME type."`
	RemoteIP          string            `json:"remoteIp,omitempty" doc:"Remote address."`
	Protocol          string            `json:"protocol,omitempty" doc:"Network protocol."`
	FromCache         bool              `json:"fromCache,omitempty" doc:"Served from cache."`
	FromServiceWorker bool              `json:"fromServiceWorker,omitempty" doc:"Served by a service worker."`
	EncodedDataLength int64             `json:"encodedDataLength,omitempty" doc:"Bytes received on the wire."`
	Failed            bool              `json:"failed,omitempty" doc:"Request failed."`
	Canceled          bool              `json:"canceled,omitempty" doc:"Request was canceled."`
	ErrorText         string            `json:"errorText,omitempty" doc:"Failure reason."`
	BlockedReason     string            `json:"blockedReason,omitempty" doc:"Why the request was blocked."`
	Finished          bool              `json:"finished" doc:"Request completed (successfully or not)."`
	RedirectedFrom    string            `json:"redirectedFrom,omitempty" doc:"Previous URL when this request is the result of a redirect."`
	Intercepted       bool              `json:"intercepted,omitempty" doc:"Handled by an interception rule."`
	InterceptRuleID   string            `json:"interceptRuleId,omitempty" doc:"Interception rule that handled the request."`
	StartedAt         time.Time         `json:"startedAt" doc:"When the request started."`
	FinishedAt        *time.Time        `json:"finishedAt,omitempty" doc:"When the request finished."`
	DurationMs        float64           `json:"durationMs,omitempty" doc:"Total duration."`
	Timing            json.RawMessage   `json:"timing,omitempty" doc:"Detailed resource timing."`
}

// DialogEntry records a JavaScript dialog.
type DialogEntry struct {
	Seq           int64     `json:"seq" doc:"Monotonic sequence number."`
	Type          string    `json:"type" doc:"Dialog type." enum:"alert,confirm,prompt,beforeunload"`
	Message       string    `json:"message" doc:"Dialog message."`
	DefaultPrompt string    `json:"defaultPrompt,omitempty" doc:"Default prompt text."`
	URL           string    `json:"url,omitempty" doc:"Frame URL that opened the dialog."`
	Accepted      bool      `json:"accepted" doc:"Whether the dialog was accepted."`
	PromptText    string    `json:"promptText,omitempty" doc:"Text entered into the prompt."`
	Timestamp     time.Time `json:"timestamp" doc:"When the dialog opened."`
}

// DialogPolicy controls automatic dialog handling.
type DialogPolicy struct {
	Action     string `json:"action" doc:"accept or dismiss dialogs automatically." enum:"accept,dismiss" example:"accept"`
	PromptText string `json:"promptText,omitempty" doc:"Text entered into prompt() dialogs when accepting."`
}

// DownloadEntry records a file download.
type DownloadEntry struct {
	GUID              string     `json:"guid" doc:"Download id."`
	URL               string     `json:"url" doc:"Source URL."`
	SuggestedFilename string     `json:"suggestedFilename" doc:"Filename suggested by the server or page."`
	Path              string     `json:"path,omitempty" doc:"Path on the server when completed."`
	State             string     `json:"state" doc:"Download state." enum:"inProgress,completed,canceled"`
	TotalBytes        int64      `json:"totalBytes" doc:"Expected size."`
	ReceivedBytes     int64      `json:"receivedBytes" doc:"Bytes received so far."`
	StartedAt         time.Time  `json:"startedAt" doc:"When the download started."`
	FinishedAt        *time.Time `json:"finishedAt,omitempty" doc:"When the download finished."`
}

// FrameInfo describes a frame of the page.
type FrameInfo struct {
	ID       string      `json:"id" doc:"Frame id."`
	ParentID string      `json:"parentId,omitempty" doc:"Parent frame id."`
	URL      string      `json:"url" doc:"Frame URL."`
	Name     string      `json:"name,omitempty" doc:"Frame name attribute."`
	MimeType string      `json:"mimeType,omitempty" doc:"Document MIME type."`
	Secure   string      `json:"securityOrigin,omitempty" doc:"Security origin."`
	Children []FrameInfo `json:"children,omitempty" doc:"Child frames."`
}

// Event is a page event delivered to SSE subscribers.
type Event struct {
	Seq       int64           `json:"seq" doc:"Monotonic sequence number."`
	Type      string          `json:"type" doc:"Event type (console, exception, request, response, requestFinished, requestFailed, websocket, websocketFrame, dialog, navigation, lifecycle, download, frame, popup)."`
	Timestamp time.Time       `json:"timestamp" doc:"Event time."`
	Data      json.RawMessage `json:"data" doc:"Event payload."`
}

// ElementInfo is a serialized DOM element.
type ElementInfo struct {
	Index      int               `json:"index" doc:"Position in the result set."`
	Tag        string            `json:"tag" doc:"Lower-case tag name."`
	ID         string            `json:"id,omitempty" doc:"id attribute."`
	Classes    []string          `json:"classes,omitempty" doc:"Class list."`
	Attributes map[string]string `json:"attributes,omitempty" doc:"All attributes."`
	Text       string            `json:"text,omitempty" doc:"Trimmed innerText."`
	HTML       string            `json:"html,omitempty" doc:"outerHTML when requested."`
	Value      string            `json:"value,omitempty" doc:"Form control value."`
	Href       string            `json:"href,omitempty" doc:"Resolved href for anchors."`
	Src        string            `json:"src,omitempty" doc:"Resolved src for media."`
	Rect       *Rect             `json:"rect,omitempty" doc:"Bounding box relative to the document."`
	Visible    bool              `json:"visible" doc:"Element is rendered and within the layout."`
	XPath      string            `json:"xpath,omitempty" doc:"XPath locating the element."`
	Selector   string            `json:"selector,omitempty" doc:"Unique CSS selector for the element."`
}

// ElementQuery describes a DOM query.
type ElementQuery struct {
	Selector string `json:"selector" doc:"Selector: CSS by default, or an engine prefix (text=, role=, testid=, xpath=, …) chained with >>." example:"a.nav-link"`
	XPath    string `json:"xpath,omitempty" doc:"XPath expression used instead of selector."`
	FrameRef
	Text        string   `json:"text,omitempty" doc:"Only return elements whose text contains this value."`
	Limit       int      `json:"limit,omitempty" doc:"Maximum elements returned (default 100)." example:"50"`
	IncludeHTML bool     `json:"includeHtml,omitempty" doc:"Include outerHTML of each element."`
	VisibleOnly bool     `json:"visibleOnly,omitempty" doc:"Only return visible elements."`
	Attributes  []string `json:"attributes,omitempty" doc:"Only include these attributes (all when empty)."`
}

// ExtractField describes one field of a structured scrape.
type ExtractField struct {
	Name      string `json:"name" doc:"Key in the result object." example:"title"`
	Selector  string `json:"selector,omitempty" doc:"CSS selector relative to the item root." example:"h2"`
	XPath     string `json:"xpath,omitempty" doc:"XPath relative to the item root."`
	Attribute string `json:"attribute,omitempty" doc:"Attribute to read instead of text. Use html for innerHTML, outerHTML for the element markup." example:"href"`
	Multiple  bool   `json:"multiple,omitempty" doc:"Return all matches as an array."`
	Regex     string `json:"regex,omitempty" doc:"Regular expression applied to the value; the first capture group is returned."`
	Trim      *bool  `json:"trim,omitempty" doc:"Trim whitespace (default true)."`
	Default   string `json:"default,omitempty" doc:"Value used when nothing matched."`
}

// ExtractSpec describes a structured scrape.
type ExtractSpec struct {
	Root   string         `json:"root,omitempty" doc:"Selector of repeated item containers (CSS, text=, role=, … chained with >>). When empty the document is a single item." example:"article.post"`
	Fields []ExtractField `json:"fields" doc:"Fields to extract per item."`
	Limit  int            `json:"limit,omitempty" doc:"Maximum items." example:"100"`
	FrameRef
}

// PageInfo is a summary of the current document.
type PageInfo struct {
	URL              string  `json:"url" doc:"Current URL."`
	Title            string  `json:"title" doc:"Document title."`
	ReadyState       string  `json:"readyState" doc:"document.readyState."`
	Lang             string  `json:"lang,omitempty" doc:"html lang attribute."`
	Charset          string  `json:"charset,omitempty" doc:"Document charset."`
	Doctype          string  `json:"doctype,omitempty" doc:"Doctype name."`
	Referrer         string  `json:"referrer,omitempty" doc:"document.referrer."`
	Viewport         Rect    `json:"viewport" doc:"Inner window size."`
	ScrollSize       Rect    `json:"scrollSize" doc:"Full document size."`
	ScrollOffset     Rect    `json:"scrollOffset" doc:"Current scroll position."`
	DevicePixelRatio float64 `json:"devicePixelRatio" doc:"window.devicePixelRatio."`
	UserAgent        string  `json:"userAgent" doc:"navigator.userAgent."`
	Language         string  `json:"language,omitempty" doc:"navigator.language."`
	Online           bool    `json:"online" doc:"navigator.onLine."`
	CookieEnabled    bool    `json:"cookieEnabled" doc:"navigator.cookieEnabled."`
	ElementCount     int     `json:"elementCount" doc:"Number of elements in the document."`
	FrameCount       int     `json:"frameCount" doc:"Number of child frames."`
	LinkCount        int     `json:"linkCount" doc:"Number of anchor elements."`
	ImageCount       int     `json:"imageCount" doc:"Number of images."`
	ScriptCount      int     `json:"scriptCount" doc:"Number of script elements."`
	Timezone         string  `json:"timezone,omitempty" doc:"Resolved timezone of the page."`
	ColorScheme      string  `json:"colorScheme,omitempty" doc:"Matched prefers-color-scheme."`
}
