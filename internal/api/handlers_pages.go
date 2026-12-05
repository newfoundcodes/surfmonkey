package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/htmltemplate"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// ReloadRequest reloads a page.
type ReloadRequest struct {
	IgnoreCache bool           `json:"ignoreCache,omitempty" doc:"Bypass the HTTP cache."`
	WaitUntil   string         `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for." enum:"load,domcontentloaded,networkidle,networkalmostidle,commit,none"`
	Timeout     browser.Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
}

// HistoryNavRequest moves through history.
type HistoryNavRequest struct {
	WaitUntil string         `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for." enum:"load,domcontentloaded,networkidle,networkalmostidle,commit,none"`
	Timeout   browser.Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
	EntryID   int64          `json:"entryId,omitempty" doc:"History entry id to navigate to (goto only)."`
}

// HistoryResponse lists history entries.
type HistoryResponse struct {
	Entries []browser.HistoryEntry `json:"entries" doc:"History entries."`
	Visited []string               `json:"visited" doc:"URLs the main frame navigated to since the page opened."`
}

// URLResponse carries the current URL.
type URLResponse struct {
	URL string `json:"url" doc:"Current URL."`
}

// TitleResponse carries the title.
type TitleResponse struct {
	Title string `json:"title" doc:"Document title."`
}

// PageContentResponse carries HTML or text of a page.
type PageContentResponse struct {
	Content string `json:"content" doc:"HTML or text."`
	Length  int    `json:"length" doc:"Length in bytes."`
	URL     string `json:"url" doc:"Current URL."`
}

// SetContentRequest replaces the document.
type SetContentRequest struct {
	HTML           string          `json:"html" doc:"Document HTML."`
	TemplateData   json.RawMessage `json:"templateData,omitempty" doc:"When set, html is a Go html/template rendered with this JSON as the data (dot), with the same helpers as the one-shot endpoints."`
	TemplateStrict bool            `json:"templateStrict,omitempty" doc:"Fail the request when the template references a missing key."`
}

// FindTextRequest searches text on a page.
type FindTextRequest struct {
	Text          string `json:"text" doc:"Text to find." example:"Sign in"`
	Selector      string `json:"selector,omitempty" doc:"Search inside this element."`
	CaseSensitive bool   `json:"caseSensitive,omitempty" doc:"Case sensitive search."`
	Limit         int    `json:"limit,omitempty" doc:"Maximum matches."`
	browser.FrameRef
}

// SelectorsRequest targets several elements.
type SelectorsRequest struct {
	Selectors []string `json:"selectors" doc:"Selectors (CSS, text=, role=, … chained with >>)." example:"[\".cookie-banner\",\"#chat-widget\"]"`
	Mode      string   `json:"mode,omitempty" doc:"hide, remove, highlight or show." enum:"hide,remove,highlight,show"`
	browser.FrameRef
}

// RectRequest asks for an element box.
type RectRequest struct {
	Selector       string `json:"selector" doc:"Selector (CSS, text=, role=, … chained with >>)."`
	ScrollIntoView bool   `json:"scrollIntoView,omitempty" doc:"Scroll the element into view first."`
	browser.FrameRef
}

// RectResponse is an element box.
type RectResponse struct {
	Rect    browser.Rect `json:"rect" doc:"Bounding box in document coordinates."`
	Visible bool         `json:"visible" doc:"Element is visible."`
}

// StyleRequest injects CSS.
type StyleRequest struct {
	CSS string `json:"css" doc:"CSS source." example:"body { background: white !important }"`
	ID  string `json:"id,omitempty" doc:"Id attribute of the style element."`
}

// HoverRequest moves the mouse.
type HoverRequest struct {
	Selector string  `json:"selector,omitempty" doc:"Element to hover (CSS, text=, role=, … chained with >>)."`
	X        float64 `json:"x,omitempty" doc:"Viewport X when no selector."`
	Y        float64 `json:"y,omitempty" doc:"Viewport Y when no selector."`
	browser.FrameRef
}

// SelectorRequest targets one element.
type SelectorRequest struct {
	Selector string `json:"selector" doc:"Selector: CSS by default, or an engine prefix such as text=, role=, testid=, xpath= chained with >>." example:"#email"`
	browser.FrameRef
}

// Ref converts the request into an element reference.
func (r SelectorRequest) Ref() browser.ElementRef {
	return browser.ElementRef{Selector: r.Selector, FrameRef: r.FrameRef}
}

// SubmitRequest submits a form.
type SubmitRequest struct {
	Selector          string `json:"selector" doc:"Element inside the form."`
	WaitForNavigation bool   `json:"waitForNavigation,omitempty" doc:"Wait for the resulting navigation."`
	WaitUntil         string `json:"waitUntil,omitempty" doc:"Lifecycle event for waitForNavigation."`
	browser.FrameRef
}

// UserAgentRequest overrides the user agent.
type UserAgentRequest struct {
	UserAgent      string `json:"userAgent" doc:"User-Agent string."`
	AcceptLanguage string `json:"acceptLanguage,omitempty" doc:"Accept-Language value."`
	Platform       string `json:"platform,omitempty" doc:"navigator.platform value."`
}

// HeadersRequest sets extra headers.
type HeadersRequest struct {
	Headers map[string]string `json:"headers" doc:"Headers sent with every request. Send an empty object to clear."`
}

// TimezoneRequest sets the timezone.
type TimezoneRequest struct {
	Timezone string `json:"timezone" doc:"IANA timezone." example:"America/New_York"`
}

// LocaleRequest sets the locale.
type LocaleRequest struct {
	Locale string `json:"locale" doc:"BCP 47 locale." example:"de-DE"`
}

// MediaRequest sets media features.
type MediaRequest struct {
	ColorScheme   string `json:"colorScheme,omitempty" doc:"prefers-color-scheme." enum:"light,dark,no-preference"`
	ReducedMotion string `json:"reducedMotion,omitempty" doc:"prefers-reduced-motion." enum:"reduce,no-preference"`
	ForcedColors  string `json:"forcedColors,omitempty" doc:"forced-colors." enum:"active,none"`
	Contrast      string `json:"contrast,omitempty" doc:"prefers-contrast." enum:"more,less,no-preference"`
	Media         string `json:"media,omitempty" doc:"Media type." enum:"screen,print"`
}

// CPURequest throttles the CPU.
type CPURequest struct {
	Rate float64 `json:"rate" doc:"Slowdown factor (1 = none)." example:"4"`
}

// JavaScriptRequest toggles script execution.
type JavaScriptRequest struct {
	Enabled bool `json:"enabled" doc:"Enable JavaScript."`
}

// DeviceRequest applies a device preset.
type DeviceRequest struct {
	Device string `json:"device" doc:"Device preset name." example:"Pixel 7"`
}

// PermissionsRequest grants permissions.
type PermissionsRequest struct {
	Permissions []string `json:"permissions" doc:"Permissions to grant." example:"[\"geolocation\",\"notifications\"]"`
}

// PatternsRequest sets URL patterns.
type PatternsRequest struct {
	Patterns []string `json:"patterns" doc:"URL patterns (Chromium wildcard syntax). Empty clears." example:"[\"*.ads.example.com*\"]"`
}

// NetworkConditionsRequest throttles the network.
type NetworkConditionsRequest struct {
	browser.NetworkConditions
	Preset string `json:"preset,omitempty" doc:"Preset name instead of explicit values." example:"fast-3g"`
}

// InterceptRulesRequest adds rules.
type InterceptRulesRequest struct {
	Rules []browser.InterceptRule `json:"rules" doc:"Rules to add."`
}

// InterceptRulesResponse lists rules.
type InterceptRulesResponse struct {
	Rules []browser.InterceptRule `json:"rules" doc:"Active rules in evaluation order."`
	Count int                     `json:"count" doc:"Number of rules."`
}

// NetworkLogResponse lists requests.
type NetworkLogResponse struct {
	Requests []browser.NetworkEntry `json:"requests" doc:"Requests, oldest first."`
	Count    int                    `json:"count" doc:"Number of requests returned."`
	Inflight int                    `json:"inflight" doc:"Requests still in flight."`
	Page
}

// ConsoleLogResponse lists console entries.
type ConsoleLogResponse struct {
	Entries []browser.ConsoleEntry `json:"entries" doc:"Console messages, oldest first."`
	Count   int                    `json:"count" doc:"Number of entries."`
	Page
}

// DialogsResponse lists dialogs.
type DialogsResponse struct {
	Dialogs []browser.DialogEntry `json:"dialogs" doc:"Recorded dialogs."`
	Policy  browser.DialogPolicy  `json:"policy" doc:"Current policy."`
}

// DownloadsResponse lists downloads.
type DownloadsResponse struct {
	Downloads []browser.DownloadEntry `json:"downloads" doc:"Downloads."`
}

// StorageItemsRequest sets storage keys.
type StorageItemsRequest struct {
	Items map[string]string `json:"items" doc:"Key/value pairs." example:"{\"theme\":\"dark\"}"`
}

// StorageValueResponse carries one value.
type StorageValueResponse struct {
	Key    string  `json:"key" doc:"Key."`
	Value  *string `json:"value" doc:"Value, null when missing."`
	Exists bool    `json:"exists" doc:"Key exists."`
}

// ClearOriginRequest clears storage of an origin.
type ClearOriginRequest struct {
	Origin string `json:"origin,omitempty" doc:"Origin to clear (defaults to the page origin)."`
	Types  string `json:"types,omitempty" doc:"Comma separated storage types or all (cookies, local_storage, indexeddb, cache_storage, service_workers, ...)." example:"local_storage,indexeddb"`
}

// InitScriptRequest registers an init script.
type InitScriptRequest struct {
	Source   string `json:"source,omitempty" doc:"JavaScript evaluated before any page script in every new document. Required unless scriptId is set." example:"Object.defineProperty(navigator, 'webdriver', {get: () => false})"`
	ScriptID string `json:"scriptId,omitempty" doc:"Register a script pre-registered on the server (security.scripts.dir) instead of source; allowed even when client JavaScript is disabled."`
	ID       string `json:"id,omitempty" doc:"Client chosen id."`
}

// InitScriptResponse identifies a registered script.
type InitScriptResponse struct {
	ID string `json:"id" doc:"Script id."`
}

// InitScriptsResponse lists scripts.
type InitScriptsResponse struct {
	Scripts []string `json:"scripts" doc:"Registered script ids."`
}

// ActionsRequest runs steps on an existing page.
type ActionsRequest struct {
	Steps   []Step         `json:"steps" doc:"Steps to execute."`
	Timeout browser.Millis `json:"timeout,omitempty" doc:"Default timeout per step."`
}

// ActionsResponse reports step results.
type ActionsResponse struct {
	OK       bool         `json:"ok" doc:"Every required step succeeded."`
	Steps    []StepResult `json:"steps" doc:"Per step results."`
	FinalURL string       `json:"finalUrl" doc:"URL after the last step."`
}

// TraceRequest records a trace.
type TraceRequest = browser.TraceOptions

// EmulationStateResponse reports the effective emulation.
type EmulationStateResponse struct {
	Emulation browser.EmulationOptions `json:"emulation" doc:"Options applied so far."`
	Viewport  browser.Viewport         `json:"viewport" doc:"Current viewport."`
	Dialogs   browser.DialogPolicy     `json:"dialogPolicy" doc:"Dialog policy."`
	Scripts   []string                 `json:"initScripts" doc:"Registered init scripts."`
	Rules     []browser.InterceptRule  `json:"interceptRules" doc:"Interception rules."`
}

// ElementQueryResult wraps a query result.
type ElementQueryResult = browser.QueryResult

func (s *Server) registerPageRoutes(r *Router) {
	nav := []string{"Navigation"}
	cap := []string{"Page Capture"}
	dom := []string{"DOM"}
	in := []string{"Input"}
	emu := []string{"Emulation"}
	net := []string{"Network"}
	cs := []string{"Cookies & Storage"}
	cd := []string{"Console & Dialogs"}
	dl := []string{"Downloads"}
	scr := []string{"Scripting"}
	diag := []string{"Diagnostics"}
	P := pagePath

	// Navigation
	r.Handle("POST", P+"/navigate", s.handleNavigate, openapi.Op{ID: "navigate", Summary: "Navigate", Description: "Loads a URL or HTML in the page and waits for the requested lifecycle event. Supports custom method, body and headers for the document request, and extra waits (selector, function, URL, delay).", Tags: nav, Request: browser.NavigateOptions{}, Heavy: true, Upstream: true, RequestExample: map[string]any{"url": "https://example.com", "waitUntil": "networkidle", "waitForSelector": "main"}, Responses: []openapi.Resp{{Status: 200, Description: "Navigation result.", Body: browser.NavigateResult{}}}})
	r.Handle("POST", P+"/reload", s.handleReload, openapi.Op{ID: "reload", Summary: "Reload", Tags: nav, Request: ReloadRequest{}, RequestOptional: true, Heavy: true, Upstream: true, Responses: []openapi.Resp{{Status: 200, Description: "Navigation result.", Body: browser.NavigateResult{}}}})
	r.Handle("POST", P+"/back", s.handleBack, openapi.Op{ID: "goBack", Summary: "Go back", Tags: nav, Request: HistoryNavRequest{}, RequestOptional: true, Heavy: true, Upstream: true, Responses: []openapi.Resp{{Status: 200, Description: "Navigation result.", Body: browser.NavigateResult{}}}})
	r.Handle("POST", P+"/forward", s.handleForward, openapi.Op{ID: "goForward", Summary: "Go forward", Tags: nav, Request: HistoryNavRequest{}, RequestOptional: true, Heavy: true, Upstream: true, Responses: []openapi.Resp{{Status: 200, Description: "Navigation result.", Body: browser.NavigateResult{}}}})
	r.Handle("POST", P+"/history/goto", s.handleHistoryGoto, openapi.Op{ID: "goToHistoryEntry", Summary: "Go to a history entry", Tags: nav, Request: HistoryNavRequest{}, Heavy: true, Upstream: true, Responses: []openapi.Resp{{Status: 200, Description: "Navigation result.", Body: browser.NavigateResult{}}}})
	r.Handle("GET", P+"/history", s.handleHistory, openapi.Op{ID: "getHistory", Summary: "Get navigation history", Tags: nav, Responses: []openapi.Resp{{Status: 200, Description: "History.", Body: HistoryResponse{}}}})
	r.Handle("POST", P+"/stop", s.handleStop, openapi.Op{ID: "stopLoading", Summary: "Stop loading", Tags: nav, Responses: []openapi.Resp{{Status: 200, Description: "Stopped.", Body: OKResult{}}}})
	r.Handle("POST", P+"/wait", s.handleWait, openapi.Op{ID: "wait", Summary: "Wait for a condition", Description: "Waits for an element state, a truthy expression, a URL pattern, a lifecycle state, text, network idleness, a request/response, or a fixed delay. Several conditions can be combined; they are evaluated in order.", Tags: nav, Request: browser.WaitOptions{}, Heavy: true, RequestExample: map[string]any{"selector": ".results", "state": "visible", "timeout": 10000}, Responses: []openapi.Resp{{Status: 200, Description: "Condition met.", Body: browser.WaitResult{}}}})
	r.Handle("POST", P+"/wait-for-navigation", s.handleWaitNavigation, openapi.Op{ID: "waitForNavigation", Summary: "Wait for the next navigation", Tags: nav, Request: HistoryNavRequest{}, RequestOptional: true, Heavy: true, Upstream: true, Responses: []openapi.Resp{{Status: 200, Description: "Navigation result.", Body: browser.NavigateResult{}}}})
	r.Handle("GET", P+"/url", s.handleURL, openapi.Op{ID: "getUrl", Summary: "Get the current URL", Tags: nav, Responses: []openapi.Resp{{Status: 200, Description: "URL.", Body: URLResponse{}}}})
	r.Handle("GET", P+"/title", s.handleTitle, openapi.Op{ID: "getTitle", Summary: "Get the title", Tags: nav, Responses: []openapi.Resp{{Status: 200, Description: "Title.", Body: TitleResponse{}}}})
	r.Handle("GET", P+"/info", s.handlePageInfo, openapi.Op{ID: "getPageInfo", Summary: "Get a page summary", Description: "URL, title, ready state, viewport, scroll size, user agent, language, counts of elements, links, images and scripts.", Tags: nav, Responses: []openapi.Resp{{Status: 200, Description: "Summary.", Body: browser.PageInfo{}}}})
	r.Handle("GET", P+"/frames", s.handleFrames, openapi.Op{ID: "getFrames", Summary: "Get the frame tree", Tags: nav, Responses: []openapi.Resp{{Status: 200, Description: "Frames.", Body: browser.FrameInfo{}}}})

	// Capture
	shot := openapi.Op{ID: "pageScreenshot", Summary: "Screenshot the page", Description: "Captures the current state of the page without navigating.", Tags: cap, Request: browser.ScreenshotOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "The image.", Binary: true, BinaryTypes: []string{"image/png", "image/jpeg", "image/webp"}, Body: CaptureEnvelope{}}}}
	r.Handle("POST", P+"/screenshot", s.handlePageScreenshot, shot)
	shotGet := shot
	shotGet.ID = "pageScreenshotGet"
	shotGet.Summary = "Screenshot the page (query parameters)"
	shotGet.Request = nil
	shotGet.Params = []openapi.Param{{Name: "fullPage", Type: "boolean", Description: "Capture the whole page."}, {Name: "format", Enum: []string{"png", "jpeg", "webp"}, Description: "Image format."}, {Name: "quality", Type: "integer", Description: "Quality."}, {Name: "selector", Description: "Element to capture."}, {Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}
	r.Handle("GET", P+"/screenshot", s.handlePageScreenshot, shotGet)
	pdf := openapi.Op{ID: "pagePdf", Summary: "Print the page to PDF", Tags: cap, Request: browser.PDFOptions{}, RequestOptional: true, Heavy: true, Upstream: true, Responses: []openapi.Resp{{Status: 200, Description: "The PDF.", Binary: true, BinaryTypes: []string{"application/pdf"}, Body: CaptureEnvelope{}}}}
	r.Handle("POST", P+"/pdf", s.handlePagePDF, pdf)
	pdfGet := pdf
	pdfGet.ID = "pagePdfGet"
	pdfGet.Summary = "Print the page to PDF (query parameters)"
	pdfGet.Request = nil
	pdfGet.Upstream = false // its parameters name no header or footer template to fetch
	pdfGet.Params = []openapi.Param{{Name: "format", Description: "Paper format."}, {Name: "landscape", Type: "boolean", Description: "Landscape."}, {Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}
	r.Handle("GET", P+"/pdf", s.handlePagePDF, pdfGet)
	r.Handle("GET", P+"/mhtml", s.handlePageMHTML, openapi.Op{ID: "pageMhtml", Summary: "Archive the page as MHTML", Tags: cap, Heavy: true, Params: []openapi.Param{{Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}, Responses: []openapi.Resp{{Status: 200, Description: "The archive.", Binary: true, BinaryTypes: []string{"multipart/related"}, Body: CaptureEnvelope{}}}})
	r.Handle("GET", P+"/content", s.handlePageContent, openapi.Op{ID: "getContent", Summary: "Get the HTML", Tags: cap, Params: []openapi.Param{{Name: "selector", Description: "Limit to this element."}}, Responses: []openapi.Resp{{Status: 200, Description: "HTML.", Body: PageContentResponse{}}}})
	r.Handle("GET", P+"/text", s.handlePageText, openapi.Op{ID: "getText", Summary: "Get the visible text", Tags: cap, Params: []openapi.Param{{Name: "selector", Description: "Limit to this element."}, {Name: "textContent", Type: "boolean", Description: "Use textContent."}}, Responses: []openapi.Resp{{Status: 200, Description: "Text.", Body: PageContentResponse{}}}})
	r.Handle("PUT", P+"/content", s.handleSetContent, openapi.Op{ID: "setContent", Summary: "Replace the document HTML", Tags: cap, Request: SetContentRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Replaced.", Body: OKResult{}}}})

	// DOM
	r.Handle("POST", P+"/dom/query", s.handleDomQuery, openapi.Op{ID: "domQuery", Summary: "Query elements", Tags: dom, Request: browser.ElementQuery{}, Responses: []openapi.Resp{{Status: 200, Description: "Elements.", Body: browser.QueryResult{}}}})
	r.Handle("POST", P+"/dom/extract", s.handleDomExtract, openapi.Op{ID: "domExtract", Summary: "Scrape structured records", Tags: dom, Request: browser.ExtractSpec{}, Responses: []openapi.Resp{{Status: 200, Description: "Records.", Body: browser.ExtractResult{}}}})
	r.Handle("POST", P+"/dom/find", s.handleDomFind, openapi.Op{ID: "domFind", Summary: "Find text", Tags: dom, Request: FindTextRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Matches.", Body: json.RawMessage{}}}})
	r.Handle("POST", P+"/dom/rect", s.handleDomRect, openapi.Op{ID: "domRect", Summary: "Get an element box", Tags: dom, Request: RectRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Box.", Body: RectResponse{}}}})
	r.Handle("POST", P+"/dom/hide", s.handleDomHide, openapi.Op{ID: "domHide", Summary: "Hide, remove, highlight or show elements", Tags: dom, Request: SelectorsRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Affected elements.", Body: CountResult{}}}})
	r.Handle("POST", P+"/dom/style", s.handleDomStyle, openapi.Op{ID: "domStyle", Summary: "Inject CSS", Tags: dom, Request: StyleRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Injected.", Body: OKResult{}}}})
	r.Handle("GET", P+"/dom/metadata", s.pageJSON("metadata", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.Metadata(ctx) }), openapi.Op{ID: "pageMetadata", Summary: "Get document metadata", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Metadata.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/links", s.pageJSON("links", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) {
		unique, _ := c.QueryBool("unique", false)
		limit, _ := c.QueryInt("limit", 0)
		return p.Links(ctx, unique, limit)
	}), openapi.Op{ID: "pageLinks", Summary: "List links", Tags: dom, Params: []openapi.Param{{Name: "unique", Type: "boolean", Description: "Deduplicate."}, {Name: "limit", Type: "integer", Description: "Maximum links."}}, Responses: []openapi.Resp{{Status: 200, Description: "Links.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/images", s.pageJSON("images", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) {
		limit, _ := c.QueryInt("limit", 0)
		return p.Images(ctx, limit)
	}), openapi.Op{ID: "pageImages", Summary: "List images", Tags: dom, Params: []openapi.Param{{Name: "limit", Type: "integer", Description: "Maximum images."}}, Responses: []openapi.Resp{{Status: 200, Description: "Images.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/tables", s.pageJSON("tables", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) {
		limit, _ := c.QueryInt("limit", 0)
		rows, _ := c.QueryInt("maxRows", 0)
		return p.Tables(ctx, browser.ElementRef{Selector: c.Query("selector"), FrameRef: queryFrame(c)}, limit, rows)
	}), openapi.Op{ID: "pageTables", Summary: "Extract tables", Tags: dom, Params: []openapi.Param{{Name: "selector", Description: "Table selector."}, {Name: "limit", Type: "integer", Description: "Maximum tables."}, {Name: "maxRows", Type: "integer", Description: "Maximum rows."}}, Responses: []openapi.Resp{{Status: 200, Description: "Tables.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/forms", s.pageJSON("forms", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.Forms(ctx) }), openapi.Op{ID: "pageForms", Summary: "Describe forms", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Forms.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/structured-data", s.pageJSON("structuredData", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) {
		return p.StructuredData(ctx)
	}), openapi.Op{ID: "pageStructuredData", Summary: "Extract structured data", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Structured data.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/seo", s.pageJSON("seo", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.SEOAudit(ctx) }), openapi.Op{ID: "pageSeo", Summary: "Run an SEO audit", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Audit.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/headings", s.pageJSON("headings", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.Headings(ctx) }), openapi.Op{ID: "pageHeadings", Summary: "List headings", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Headings.", Body: json.RawMessage{}}}})
	r.Handle("GET", P+"/dom/fonts", s.pageJSON("fonts", func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error) { return p.Fonts(ctx) }), openapi.Op{ID: "pageFonts", Summary: "List fonts", Tags: dom, Responses: []openapi.Resp{{Status: 200, Description: "Fonts.", Body: json.RawMessage{}}}})

	// Input
	r.Handle("POST", P+"/click", s.handleClick, openapi.Op{ID: "click", Summary: "Click", Description: "Clicks an element (scrolled into view, center point) or a viewport coordinate. Supports buttons, click counts, modifiers and waiting for a resulting navigation.", Tags: in, Request: browser.ClickOptions{}, Heavy: true, RequestExample: map[string]any{"selector": "a.next", "waitForNavigation": true}, Responses: []openapi.Resp{{Status: 200, Description: "Clicked.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/type", s.handleType, openapi.Op{ID: "type", Summary: "Type text", Description: "Sends key events character by character, optionally into a focused element.", Tags: in, Request: browser.TypeOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Typed.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/fill", s.handleFill, openapi.Op{ID: "fill", Summary: "Fill a field", Description: "Sets the value of an input, textarea, select, checkbox or contenteditable element and dispatches input/change events.", Tags: in, Request: browser.FillOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Filled.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/press", s.handlePress, openapi.Op{ID: "press", Summary: "Press a key", Description: "Presses a key or shortcut such as Enter, Escape, ArrowDown, Control+a.", Tags: in, Request: browser.PressOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Pressed.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/hover", s.handleHover, openapi.Op{ID: "hover", Summary: "Hover", Tags: in, Request: HoverRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Hovered.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/focus", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.Focus(ctx, sel)
	}), openapi.Op{ID: "focus", Summary: "Focus an element", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Focused.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/blur", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.Blur(ctx, sel)
	}), openapi.Op{ID: "blur", Summary: "Blur an element", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Blurred.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/clear", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.Clear(ctx, sel)
	}), openapi.Op{ID: "clear", Summary: "Clear an input", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/scroll-into-view", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.ScrollIntoView(ctx, sel)
	}), openapi.Op{ID: "scrollIntoView", Summary: "Scroll an element into view", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Scrolled.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/check", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.SetChecked(ctx, sel, true)
	}), openapi.Op{ID: "check", Summary: "Check a checkbox or radio", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Checked.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/uncheck", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.SetChecked(ctx, sel, false)
	}), openapi.Op{ID: "uncheck", Summary: "Uncheck a checkbox", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Unchecked.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/submit", s.handleSubmit, openapi.Op{ID: "submit", Summary: "Submit a form", Tags: in, Request: SubmitRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Submitted.", Body: browser.ActionResult{}}}})
	r.Handle("GET", P+"/clipboard", s.handleClipboardRead, openapi.Op{ID: "readClipboard", Summary: "Read the clipboard", Description: "Returns what the page's clipboard holds (text, HTML and image flavours). Headless Chromium keeps an in-memory clipboard per browser, so this reflects copies made by the page or by Control+C.", Tags: in, Responses: []openapi.Resp{{Status: 200, Description: "Clipboard content.", Body: browser.ClipboardContent{}}, {Status: 422, Description: "The page has no clipboard: a blank page, a document that is not a secure context, or an origin that cannot be granted permissions (a data: URL).", Body: Problem{}}}})
	r.Handle("PUT", P+"/clipboard", s.handleClipboardWrite, openapi.Op{ID: "writeClipboard", Summary: "Write the clipboard", Description: "Puts text (and optionally HTML) on the clipboard so that Control+V pastes it or navigator.clipboard.readText() returns it.", Tags: in, Request: ClipboardRequest{}, Heavy: true, RequestExample: map[string]any{"text": "pasted from the API"}, Responses: []openapi.Resp{{Status: 200, Description: "Written.", Body: OKResult{}}, {Status: 422, Description: "The page has no clipboard: a blank page, a document that is not a secure context, or an origin that cannot be granted permissions (a data: URL).", Body: Problem{}}}})
	r.Handle("POST", P+"/select", s.handleSelect, openapi.Op{ID: "selectOption", Summary: "Select options", Tags: in, Request: browser.SelectOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Selected values in result.value.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/scroll", s.handleScroll, openapi.Op{ID: "scroll", Summary: "Scroll", Description: "Scroll to a position, by a delta, to an element, to top/bottom, step through the page for lazy loading, or dispatch real wheel events.", Tags: in, Request: browser.ScrollOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Scroll position in result.value.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/upload", s.handleUpload, openapi.Op{ID: "upload", Summary: "Upload files", Description: "Stores base64 encoded files on the server and attaches them to a file input.", Tags: in, Request: browser.UploadOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Attached.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/drag", s.handleDrag, openapi.Op{ID: "drag", Summary: "Drag and drop", Tags: in, Request: browser.DragOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Dropped.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/tap", s.handleTap, openapi.Op{ID: "tap", Summary: "Touch tap", Description: "Requires touch emulation (device preset or viewport.hasTouch).", Tags: in, Request: browser.TapOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Tapped.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/mouse", s.handleMouse, openapi.Op{ID: "mouse", Summary: "Raw mouse event", Tags: in, Request: browser.MouseOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Dispatched.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/keyboard", s.handleKeyboard, openapi.Op{ID: "keyboard", Summary: "Raw keyboard event", Tags: in, Request: browser.KeyboardOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Dispatched.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/actions", s.handleActions, openapi.Op{ID: "runActions", Summary: "Run steps on the page", Description: "Executes an automation script against this page. See GET /api/v1/reference/actions.", Tags: in, Request: ActionsRequest{}, Heavy: true, Responses: append([]openapi.Resp{{Status: 200, Description: "Results.", Body: ActionsResponse{}}}, scriptFailures(ActionsResponse{})...)})

	// Emulation
	r.Handle("GET", P+"/emulation", s.handleGetEmulation, openapi.Op{ID: "getEmulation", Summary: "Get the emulation state", Tags: emu, Responses: []openapi.Resp{{Status: 200, Description: "State.", Body: EmulationStateResponse{}}}})
	r.Handle("POST", P+"/emulation", s.handleApplyEmulation, openapi.Op{ID: "applyEmulation", Summary: "Apply emulation options", Description: "Applies any combination of device, viewport, user agent, locale, timezone, geolocation, media features, network, CPU, permissions, headers, cookies, init scripts and interception rules.", Tags: emu, Request: browser.EmulationOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "State after the change.", Body: EmulationStateResponse{}}}})
	r.Handle("DELETE", P+"/emulation", s.handleResetEmulation, openapi.Op{ID: "resetEmulation", Summary: "Reset emulation", Description: "Restores the default viewport, user agent, media, timezone, locale, headers, network conditions and removes interception rules.", Tags: emu, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "State after the reset.", Body: EmulationStateResponse{}}}})
	r.Handle("GET", P+"/viewport", s.handleGetViewport, openapi.Op{ID: "getViewport", Summary: "Get the viewport", Tags: emu, Responses: []openapi.Resp{{Status: 200, Description: "Viewport.", Body: browser.Viewport{}}}})
	r.Handle("PUT", P+"/viewport", s.handleSetViewport, openapi.Op{ID: "setViewport", Summary: "Set the viewport", Tags: emu, Request: browser.Viewport{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Viewport.", Body: browser.Viewport{}}}})
	r.Handle("PUT", P+"/device", s.handleSetDevice, openapi.Op{ID: "setDevice", Summary: "Emulate a device preset", Tags: emu, Request: DeviceRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "State.", Body: EmulationStateResponse{}}}})
	r.Handle("PUT", P+"/user-agent", s.handleSetUserAgent, openapi.Op{ID: "setUserAgent", Summary: "Set the user agent", Tags: emu, Request: UserAgentRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/headers", s.handleSetHeaders, openapi.Op{ID: "setHeaders", Summary: "Set extra request headers", Tags: emu, Request: HeadersRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/geolocation", s.handleSetGeolocation, openapi.Op{ID: "setGeolocation", Summary: "Set geolocation", Tags: emu, Request: browser.Geolocation{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/timezone", s.handleSetTimezone, openapi.Op{ID: "setTimezone", Summary: "Set the timezone", Tags: emu, Request: TimezoneRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/locale", s.handleSetLocale, openapi.Op{ID: "setLocale", Summary: "Set the locale", Tags: emu, Request: LocaleRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/media", s.handleSetMedia, openapi.Op{ID: "setMedia", Summary: "Set media features", Description: "Color scheme, reduced motion, forced colors, contrast and media type.", Tags: emu, Request: MediaRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/network-conditions", s.handleSetNetwork, openapi.Op{ID: "setNetworkConditions", Summary: "Throttle the network", Tags: emu, Request: NetworkConditionsRequest{}, Heavy: true, RequestExample: map[string]any{"preset": "slow-3g"}, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/cpu-throttling", s.handleSetCPU, openapi.Op{ID: "setCpuThrottling", Summary: "Throttle the CPU", Tags: emu, Request: CPURequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/javascript", s.handleSetJavaScript, openapi.Op{ID: "setJavaScript", Summary: "Enable or disable JavaScript", Tags: emu, Request: JavaScriptRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/credentials", s.handleSetCredentials, openapi.Op{ID: "setCredentials", Summary: "Set HTTP authentication credentials", Tags: emu, Request: browser.Credentials{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/permissions", s.handleSetPermissions, openapi.Op{ID: "grantPermissions", Summary: "Grant permissions", Tags: emu, Request: PermissionsRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Granted.", Body: OKResult{}}}})
	r.Handle("DELETE", P+"/permissions", s.handleResetPermissions, openapi.Op{ID: "resetPermissions", Summary: "Reset permissions", Tags: emu, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Reset.", Body: OKResult{}}}})
	r.Handle("PUT", P+"/blocked-urls", s.handleSetBlockedURLs, openapi.Op{ID: "setBlockedUrls", Summary: "Block URL patterns", Tags: emu, Request: PatternsRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})

	// Network
	r.Handle("GET", P+"/network/requests", s.handleNetworkRequests, openapi.Op{ID: "listRequests", Summary: "List recorded requests", Description: "Buffered request/response pairs with optional filters. Without a cursor the newest `limit` entries are returned; with `after` or `cursor` the next `limit` entries follow in order and `nextCursor` continues the walk.", Tags: net, Params: []openapi.Param{{Name: "after", Type: "integer", Description: "Only entries with a sequence number greater than this."}, {Name: "cursor", Description: "Cursor from the previous page."}, {Name: "url", Description: "Glob matched against the URL."}, {Name: "q", Description: "Substring the URL must contain."}, {Name: "type", Description: "Comma separated resource types."}, {Name: "method", Description: "Comma separated HTTP methods."}, {Name: "minStatus", Type: "integer", Description: "Minimum status."}, {Name: "maxStatus", Type: "integer", Description: "Maximum status."}, {Name: "failed", Type: "boolean", Description: "Only failed requests."}, {Name: "since", Description: "Only requests started at or after this RFC 3339 time."}, {Name: "until", Description: "Only requests started before this RFC 3339 time."}, {Name: "limit", Type: "integer", Description: "Maximum entries (newest kept without a cursor)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Requests.", Body: NetworkLogResponse{}}}})
	r.Handle("DELETE", P+"/network/requests", s.handleClearNetwork, openapi.Op{ID: "clearRequests", Summary: "Clear the request log", Tags: net, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: CountResult{}}}})
	r.Handle("GET", P+"/network/requests/{requestId}", s.handleNetworkRequest, openapi.Op{ID: "getRequest", Summary: "Get one request", Tags: net, Responses: []openapi.Resp{{Status: 200, Description: "Request.", Body: browser.NetworkEntry{}}}})
	r.Handle("GET", P+"/network/requests/{requestId}/body", s.handleResponseBody, openapi.Op{ID: "getResponseBody", Summary: "Get a response body", Description: "Returns the body of a recorded response while the page still holds it (bodies are released on navigation).", Tags: net, Responses: []openapi.Resp{{Status: 200, Description: "Body.", Body: browser.ResponseBody{}}}})
	r.Handle("GET", P+"/network/websockets", s.handleWebSockets, openapi.Op{ID: "listWebSockets", Summary: "List WebSocket connections", Description: "WebSocket connections the page opened, with handshake details and counters. Pass includeFrames=true to embed buffered frames (text as is, binary base64).", Tags: net, Params: []openapi.Param{{Name: "url", Description: "Glob matched against the socket URL."}, {Name: "state", Description: "connecting, open, closed or error."}, {Name: "includeFrames", Type: "boolean", Description: "Embed buffered frames."}, {Name: "direction", Description: "sent or received (frames)."}, {Name: "contains", Description: "Only frames containing this text."}, {Name: "after", Type: "integer", Description: "Only frames with a sequence number greater than this."}, {Name: "limit", Type: "integer", Description: "Maximum connections (newest kept)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Connections.", Body: WebSocketListResponse{}}}})
	r.Handle("GET", P+"/network/websockets/{requestId}", s.handleWebSocket, openapi.Op{ID: "getWebSocket", Summary: "Get a WebSocket connection with its frames", Tags: net, Params: []openapi.Param{{Name: "direction", Description: "sent or received."}, {Name: "contains", Description: "Only frames containing this text."}, {Name: "after", Type: "integer", Description: "Only frames with a sequence number greater than this."}, {Name: "limit", Type: "integer", Description: "Maximum frames (newest kept)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Connection.", Body: browser.WebSocketEntry{}}, {Status: 404, Description: "Unknown request id.", Body: Problem{}}}})
	r.Handle("GET", P+"/network/har", s.handlePageHAR, openapi.Op{ID: "pageHar", Summary: "Export a HAR", Tags: net, Params: []openapi.Param{{Name: "includeBodies", Type: "boolean", Description: "Include response bodies."}}, Responses: []openapi.Resp{{Status: 200, Description: "HAR document.", Body: browser.HAR{}}}})
	r.Handle("GET", P+"/network/intercept", s.handleListIntercept, openapi.Op{ID: "listInterceptRules", Summary: "List interception rules", Tags: net, Responses: []openapi.Resp{{Status: 200, Description: "Rules.", Body: InterceptRulesResponse{}}}})
	r.Handle("POST", P+"/network/intercept", s.handleAddIntercept, openapi.Op{ID: "addInterceptRules", Summary: "Add interception rules", Description: "Rules block, mock (fulfill), modify or delay matching requests. Rules are evaluated in order; the first match wins.", Tags: net, Request: InterceptRulesRequest{}, Heavy: true, RequestExample: map[string]any{"rules": []map[string]any{{"urlPattern": "*://*.googletagmanager.com/*", "action": "block"}, {"urlPattern": "*/api/feature-flags", "action": "fulfill", "status": 200, "contentType": "application/json", "body": "{\"beta\":true}"}}}, Responses: []openapi.Resp{{Status: 201, Description: "Rules after the addition.", Body: InterceptRulesResponse{}}}})
	r.Handle("DELETE", P+"/network/intercept", s.handleClearIntercept, openapi.Op{ID: "clearInterceptRules", Summary: "Remove every interception rule", Tags: net, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Removed.", Body: CountResult{}}}})
	r.Handle("DELETE", P+"/network/intercept/{ruleId}", s.handleDeleteIntercept, openapi.Op{ID: "deleteInterceptRule", Summary: "Remove an interception rule", Tags: net, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Removed.", Body: DeleteResult{}}}})
	r.Handle("PUT", P+"/network/cache", s.handleSetCache, openapi.Op{ID: "setCacheEnabled", Summary: "Enable or disable the HTTP cache", Tags: net, Request: CacheToggleRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Updated.", Body: OKResult{}}}})
	r.Handle("GET", P+"/network/cache-storage", s.handleCacheStorageList, openapi.Op{ID: "listCacheStorage", Summary: "List CacheStorage caches", Description: "Caches created with the Cache API (caches.open) for the page's origin, as used by service workers.", Tags: net, Params: []openapi.Param{{Name: "origin", Description: "Origin to inspect (defaults to the page's)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Caches.", Body: CacheStorageListResponse{}}}})
	r.Handle("DELETE", P+"/network/cache-storage", s.handleCacheStorageDeleteAll, openapi.Op{ID: "deleteCacheStorage", Summary: "Delete every CacheStorage cache of the origin", Tags: net, Heavy: true, Params: []openapi.Param{{Name: "origin", Description: "Origin (defaults to the page's)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Caches deleted.", Body: CountResult{}}}})
	r.Handle("GET", P+"/network/cache-storage/{cacheName}", s.handleCacheStorageEntries, openapi.Op{ID: "listCacheStorageEntries", Summary: "List the entries of a CacheStorage cache", Tags: net, Params: []openapi.Param{{Name: "cacheName", In: "path", Description: "Cache name."}, {Name: "origin", Description: "Origin (defaults to the page's)."}, {Name: "path", Description: "Only entries whose URL path contains this text."}, {Name: "limit", Type: "integer", Description: "Maximum entries (default 1000)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Entries.", Body: CacheEntriesResponse{}}}})
	r.Handle("DELETE", P+"/network/cache-storage/{cacheName}", s.handleCacheStorageDelete, openapi.Op{ID: "deleteCacheStorageCache", Summary: "Delete one CacheStorage cache", Tags: net, Heavy: true, Params: []openapi.Param{{Name: "cacheName", In: "path", Description: "Cache name."}, {Name: "origin", Description: "Origin (defaults to the page's)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Deleted.", Body: CountResult{}}}})
	r.Handle("GET", P+"/service-workers", s.handleServiceWorkers, openapi.Op{ID: "listServiceWorkers", Summary: "List service worker registrations", Description: "Registrations visible to the page's origin, the controlling worker and their states.", Tags: net, Responses: []openapi.Resp{{Status: 200, Description: "Registrations.", Body: json.RawMessage{}}}})
	r.Handle("POST", P+"/service-workers/update", s.handleServiceWorkersUpdate, openapi.Op{ID: "updateServiceWorkers", Summary: "Check service workers for updates", Tags: net, Heavy: true, Params: []openapi.Param{{Name: "scope", Description: "Only this registration scope."}}, Responses: []openapi.Resp{{Status: 200, Description: "Update summary.", Body: json.RawMessage{}}}})
	r.Handle("DELETE", P+"/service-workers", s.handleServiceWorkersUnregister, openapi.Op{ID: "unregisterServiceWorkers", Summary: "Unregister service workers", Description: "Unregisters the origin's service workers (all, or one scope) and clears their storage so a reload starts without a worker. Use emulation.serviceWorkers=block to keep them from registering again.", Tags: net, Heavy: true, Params: []openapi.Param{{Name: "scope", Description: "Only this registration scope."}}, Responses: []openapi.Resp{{Status: 200, Description: "Unregister summary.", Body: json.RawMessage{}}}})
	r.Handle("POST", P+"/network/cache/clear", s.handleClearCache, openapi.Op{ID: "clearCache", Summary: "Clear the browser cache", Tags: net, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: OKResult{}}}})

	// Cookies & storage
	r.Handle("GET", P+"/cookies", s.handlePageCookies, openapi.Op{ID: "getCookies", Summary: "Get cookies", Tags: cs, Params: []openapi.Param{{Name: "url", Description: "Only cookies applicable to this URL (repeatable)."}}, Responses: []openapi.Resp{{Status: 200, Description: "Cookies.", Body: CookieList{}}}})
	r.Handle("PUT", P+"/cookies", s.handleSetPageCookies, openapi.Op{ID: "setCookies", Summary: "Set cookies", Description: "Stores cookies in the native shape, as a Netscape cookies.txt export, as a browser extension / Playwright JSON array, or as a Cookie header value for a URL.", Tags: cs, Request: SessionCookiesRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Cookies after the update.", Body: CookieList{}}}})
	r.Handle("DELETE", P+"/cookies", s.handleDeletePageCookies, openapi.Op{ID: "deleteCookies", Summary: "Delete cookies", Description: "Deletes the cookie named by the name query parameter (with optional domain/path/url), or every cookie when no name is given.", Tags: cs, Heavy: true, Params: []openapi.Param{{Name: "name", Description: "Cookie name."}, {Name: "domain", Description: "Cookie domain."}, {Name: "path", Description: "Cookie path."}, {Name: "url", Description: "URL to match."}}, Responses: []openapi.Resp{{Status: 200, Description: "Deleted.", Body: OKResult{}}}})
	r.Handle("GET", P+"/storage/{area}", s.handleStorageList, openapi.Op{ID: "listStorage", Summary: "List storage items", Description: "area is local or session.", Tags: cs, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}}, Responses: []openapi.Resp{{Status: 400, Description: "The storage area is neither local nor session.", Body: Problem{}}, {Status: 200, Description: "Items.", Body: map[string]string{}}}})
	r.Handle("PUT", P+"/storage/{area}", s.handleStorageSet, openapi.Op{ID: "setStorage", Summary: "Set storage items", Tags: cs, Request: StorageItemsRequest{}, Heavy: true, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}}, Responses: []openapi.Resp{{Status: 200, Description: "Items written.", Body: CountResult{}}}})
	r.Handle("DELETE", P+"/storage/{area}", s.handleStorageClear, openapi.Op{ID: "clearStorage", Summary: "Clear a storage area", Tags: cs, Heavy: true, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}}, Responses: []openapi.Resp{{Status: 400, Description: "The storage area is neither local nor session.", Body: Problem{}}, {Status: 200, Description: "Items removed.", Body: CountResult{}}}})
	r.Handle("GET", P+"/storage/{area}/{key}", s.handleStorageGet, openapi.Op{ID: "getStorageItem", Summary: "Get a storage item", Tags: cs, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}, {Name: "key", In: "path", Description: "Item key."}}, Responses: []openapi.Resp{{Status: 400, Description: "The storage area is neither local nor session.", Body: Problem{}}, {Status: 200, Description: "Item.", Body: StorageValueResponse{}}}})
	r.Handle("DELETE", P+"/storage/{area}/{key}", s.handleStorageRemove, openapi.Op{ID: "deleteStorageItem", Summary: "Delete a storage item", Tags: cs, Heavy: true, Params: []openapi.Param{{Name: "area", In: "path", Description: "local or session."}, {Name: "key", In: "path", Description: "Item key."}}, Responses: []openapi.Resp{{Status: 400, Description: "The storage area is neither local nor session.", Body: Problem{}}, {Status: 200, Description: "Deleted.", Body: OKResult{}}}})
	r.Handle("POST", P+"/storage/clear-origin", s.handleClearOrigin, openapi.Op{ID: "clearOriginStorage", Summary: "Clear all storage of an origin", Description: "Cookies, local storage, IndexedDB, cache storage, service workers and more for one origin.", Tags: cs, Request: ClearOriginRequest{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: OKResult{}}}})

	// Console & dialogs
	r.Handle("GET", P+"/console", s.handlePageConsole, openapi.Op{ID: "getConsole", Summary: "Get console messages", Description: "Buffered console messages. Without a cursor the newest `limit` entries are returned; with `after` or `cursor` the next `limit` entries follow in order and `nextCursor` continues the walk.", Tags: cd, Params: []openapi.Param{{Name: "after", Type: "integer", Description: "Only entries with a sequence number greater than this."}, {Name: "cursor", Description: "Cursor from the previous page."}, {Name: "limit", Type: "integer", Description: "Maximum entries."}, {Name: "type", Description: "Comma separated message types (log, error, warning, exception, ...)."}, {Name: "q", Description: "Substring the message text must contain."}, {Name: "since", Description: "Only messages at or after this RFC 3339 time."}, {Name: "until", Description: "Only messages before this RFC 3339 time."}}, Responses: []openapi.Resp{{Status: 200, Description: "Messages.", Body: ConsoleLogResponse{}}}})
	r.Handle("DELETE", P+"/console", s.handleClearConsole, openapi.Op{ID: "clearConsole", Summary: "Clear console messages", Tags: cd, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: CountResult{}}}})
	r.Handle("GET", P+"/dialogs", s.handleDialogs, openapi.Op{ID: "getDialogs", Summary: "Get recorded dialogs", Tags: cd, Responses: []openapi.Resp{{Status: 200, Description: "Dialogs and policy.", Body: DialogsResponse{}}}})
	r.Handle("DELETE", P+"/dialogs", s.handleClearDialogs, openapi.Op{ID: "clearDialogs", Summary: "Clear recorded dialogs", Tags: cd, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: CountResult{}}}})
	r.Handle("PUT", P+"/dialogs/policy", s.handleDialogPolicy, openapi.Op{ID: "setDialogPolicy", Summary: "Set the dialog policy", Description: "Dialogs are handled automatically so pages never block: accept (with optional prompt text) or dismiss.", Tags: cd, Request: browser.DialogPolicy{}, Responses: []openapi.Resp{{Status: 200, Description: "Policy.", Body: browser.DialogPolicy{}}}})

	// Downloads
	r.Handle("GET", P+"/downloads", s.handleDownloads, openapi.Op{ID: "listDownloads", Summary: "List downloads", Tags: dl, Responses: []openapi.Resp{{Status: 200, Description: "Downloads.", Body: DownloadsResponse{}}}})
	r.Handle("GET", P+"/downloads/{guid}", s.handleDownload, openapi.Op{ID: "getDownload", Summary: "Get a download", Tags: dl, Responses: []openapi.Resp{{Status: 200, Description: "Download.", Body: browser.DownloadEntry{}}}})
	r.Handle("GET", P+"/downloads/{guid}/file", s.handleDownloadFile, openapi.Op{ID: "getDownloadFile", Summary: "Fetch a downloaded file", Tags: dl, Responses: []openapi.Resp{{Status: 200, Description: "File content.", Binary: true, BinaryTypes: []string{"application/octet-stream"}}}})
	r.Handle("DELETE", P+"/downloads/{guid}", s.handleDeleteDownload, openapi.Op{ID: "deleteDownload", Summary: "Delete a downloaded file", Tags: dl, Responses: []openapi.Resp{{Status: 200, Description: "Deleted.", Body: DeleteResult{}}}})

	// Scripting
	r.Handle("POST", P+"/evaluate", s.handlePageEvaluate, openapi.Op{ID: "pageEvaluate", Summary: "Evaluate JavaScript", Description: "Evaluates an expression, function (with args) or statements in the page, optionally in a frame or isolated world. Promises are awaited.", Tags: scr, Request: browser.EvaluateOptions{}, Heavy: true, RequestExample: map[string]any{"expression": "document.title"}, Responses: []openapi.Resp{{Status: 200, Description: "Result.", Body: browser.EvaluateResult{}}}})
	r.Handle("GET", P+"/scripts", s.handleListScripts, openapi.Op{ID: "listInitScripts", Summary: "List init scripts", Tags: scr, Responses: []openapi.Resp{{Status: 200, Description: "Scripts.", Body: InitScriptsResponse{}}}})
	r.Handle("POST", P+"/scripts", s.handleAddScript, openapi.Op{ID: "addInitScript", Summary: "Add an init script", Description: "The script runs in every new document before any page script, e.g. to patch browser APIs.", Tags: scr, Request: InitScriptRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 201, Description: "Registered.", Body: InitScriptResponse{}}}})
	r.Handle("DELETE", P+"/scripts/{scriptId}", s.handleRemoveScript, openapi.Op{ID: "removeInitScript", Summary: "Remove an init script", Tags: scr, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Removed.", Body: DeleteResult{}}}})
	if !s.cfg.Security.DisableRawCDP {
		r.Handle("POST", P+"/cdp", s.handlePageCDP, openapi.Op{ID: "pageCdp", Summary: "Send a raw DevTools command", Description: "Executes any Chrome DevTools Protocol command on the page target and returns the raw result. Methods that would break the server's bookkeeping are refused; see GET /api/v1/reference/cdp-denied.", Tags: scr, Request: browser.RawCommand{}, Heavy: true, RequestExample: map[string]any{"method": "Page.getLayoutMetrics"}, Responses: []openapi.Resp{{Status: 200, Description: "Protocol result.", Body: browser.RawResult{}}}})
	}

	// Events
	r.Handle("GET", P+"/events", s.handleEvents, openapi.Op{ID: "pageEvents", Summary: "Stream page events", Description: "Server-Sent Events stream of console messages, exceptions, requests, responses, failures, dialogs, navigations, lifecycle events, frames and downloads. Use the types query parameter to filter and Last-Event-ID or after to resume. The stream ends when the page closes.", Tags: []string{"Events"}, SSE: true, Params: []openapi.Param{{Name: "types", Description: "Comma separated event types to include."}, {Name: "after", Type: "integer", Description: "Replay buffered console and network entries with a larger sequence number first."}}, Responses: []openapi.Resp{{Status: 200, Description: "Event stream."}}})

	r.Handle("GET", P+"/screencast", s.handleScreencast, openapi.Op{ID: "pageScreencast", Summary: "Stream live frames of the page", Description: "Streams viewport frames as they render. By default a Server-Sent Events stream of `frame` events (JSON with base64 image data, size, scroll offset and timestamp); with mode=mjpeg (or Accept: multipart/x-mixed-replace) a motion JPEG stream that an <img src> can show live. Frames are acknowledged automatically; slow consumers skip frames instead of stalling the browser. The stream ends when the client disconnects, after maxFrames or durationMs, or when the page closes.", Tags: []string{"Events"}, SSE: true, Params: []openapi.Param{{Name: "mode", Enum: []string{"sse", "mjpeg"}, Description: "sse (default) or mjpeg."}, {Name: "format", Enum: []string{"jpeg", "png"}, Description: "Frame format for SSE streams."}, {Name: "quality", Type: "integer", Description: "JPEG quality 0-100 (default 70)."}, {Name: "maxWidth", Type: "integer", Description: "Scale frames down to this width."}, {Name: "maxHeight", Type: "integer", Description: "Scale frames down to this height."}, {Name: "everyNthFrame", Type: "integer", Description: "Send every n-th frame only."}, {Name: "maxFrames", Type: "integer", Description: "Stop after this many frames."}, {Name: "durationMs", Type: "integer", Description: "Stop after this many milliseconds."}}, Responses: []openapi.Resp{{Status: 200, Description: "Frame stream."}, {Status: 409, Description: "A screencast is already running for the page.", Body: Problem{}}}})

	// Diagnostics
	r.Handle("GET", P+"/performance", s.handlePagePerformance, openapi.Op{ID: "pagePerformance", Summary: "Get performance metrics", Tags: diag, Responses: []openapi.Resp{{Status: 200, Description: "Metrics.", Body: browser.PerformanceMetrics{}}}})
	r.Handle("GET", P+"/accessibility", s.handlePageAccessibility, openapi.Op{ID: "pageAccessibility", Summary: "Get the accessibility tree", Tags: diag, Params: []openapi.Param{{Name: "depth", Type: "integer", Description: "Maximum depth."}, {Name: "interestingOnly", Type: "boolean", Description: "Skip ignored nodes."}, {Name: "nested", Type: "boolean", Description: "Nested tree."}}, Responses: []openapi.Resp{{Status: 200, Description: "Nodes.", Body: []*browser.AXNode{}}}})
	r.Handle("POST", P+"/tracing/start", s.handleTraceStart, openapi.Op{ID: "startTracing", Summary: "Start a performance trace", Tags: diag, Request: browser.TraceOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Started.", Body: OKResult{}}}})
	r.Handle("POST", P+"/tracing/stop", s.handleTraceStop, openapi.Op{ID: "stopTracing", Summary: "Stop the trace and download it", Description: "Returns a Chrome trace JSON document loadable in chrome://tracing or Perfetto.", Tags: diag, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Trace.", ContentType: "application/json"}}})
	r.Handle("POST", P+"/tracing", s.handleTrace, openapi.Op{ID: "trace", Summary: "Record a trace for a fixed duration", Tags: diag, Request: browser.TraceOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Trace.", ContentType: "application/json"}}})
	r.Handle("POST", P+"/coverage/start", s.handleCoverageStart, openapi.Op{ID: "startCoverage", Summary: "Start JavaScript and CSS coverage", Description: "Begins tracking which script functions execute and which CSS rules are used. Interact with the page, then stop to get a per-resource report with covered and unused ranges.", Tags: diag, Request: browser.CoverageOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Started.", Body: OKResult{}}, {Status: 409, Description: "Already collecting.", Body: Problem{}}}})
	r.Handle("POST", P+"/coverage/stop", s.handleCoverageStop, openapi.Op{ID: "stopCoverage", Summary: "Stop coverage and get the report", Tags: diag, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Coverage report.", Body: browser.CoverageReport{}}, {Status: 409, Description: "Not collecting.", Body: Problem{}}}})
	r.Handle("POST", P+"/heap-snapshot", s.handleHeapSnapshot, openapi.Op{ID: "heapSnapshot", Summary: "Take a V8 heap snapshot", Description: "Returns a .heapsnapshot JSON document that Chrome DevTools' Memory panel can load. Snapshots of large pages can be tens of megabytes.", Tags: diag, Request: browser.HeapSnapshotOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Heap snapshot.", ContentType: "application/json"}}})
	r.Handle("GET", P+"/heap", s.handleHeapUsage, openapi.Op{ID: "heapUsage", Summary: "Get JavaScript heap usage", Tags: diag, Responses: []openapi.Resp{{Status: 200, Description: "Heap sizes.", Body: browser.HeapUsage{}}}})
	r.Handle("POST", P+"/recording/start", s.handleRecordingStart, openapi.Op{ID: "startRecording", Summary: "Start a screen recording", Tags: diag, Request: browser.RecordingOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Started.", Body: OKResult{}}, {Status: 501, Description: "Unsupported by the browser.", Body: Problem{}}}})
	r.Handle("POST", P+"/recording/stop", s.handleRecordingStop, openapi.Op{ID: "stopRecording", Summary: "Stop the recording and download it", Tags: diag, Heavy: true, Params: []openapi.Param{{Name: "encoding", Enum: []string{"binary", "base64", "json"}, Description: "Response encoding."}}, Responses: []openapi.Resp{{Status: 200, Description: "The video, MP4 or WebM as the browser wrote it (see the Content-Type).", Binary: true, BinaryTypes: []string{"video/mp4", "video/webm"}, Body: CaptureEnvelope{}}}})
	r.Handle("POST", P+"/recording", s.handleRecording, openapi.Op{ID: "pageRecord", Summary: "Record for a fixed duration", Tags: diag, Request: browser.RecordingOptions{}, RequestOptional: true, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "The video, MP4 or WebM as the browser wrote it (see the Content-Type).", Binary: true, BinaryTypes: []string{"video/mp4", "video/webm"}, Body: CaptureEnvelope{}}, {Status: 501, Description: "Recording unsupported by the browser.", Body: Problem{}}}})
}

// --- navigation ---

func (s *Server) handleNavigate(c *Ctx) error {
	var o browser.NavigateOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if err := s.checkClientJS(o.WaitForFunction != ""); err != nil {
		return err
	}
	c.target(o.URL)
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) {
		d, _ := c.Timeout(o.Timeout)
		o.Timeout = browser.Millis(d.Milliseconds())
		s.mOps.Inc("navigate")
		return pg.Navigate(ctx, o)
	})
}

func (s *Server) handleReload(c *Ctx) error {
	var o ReloadRequest
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) {
		d, _ := c.Timeout(o.Timeout)
		return pg.Reload(ctx, o.IgnoreCache, o.WaitUntil, d)
	})
}

func (s *Server) handleBack(c *Ctx) error {
	var o HistoryNavRequest
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) {
		d, _ := c.Timeout(o.Timeout)
		return pg.Back(ctx, o.WaitUntil, d)
	})
}

func (s *Server) handleForward(c *Ctx) error {
	var o HistoryNavRequest
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) {
		d, _ := c.Timeout(o.Timeout)
		return pg.Forward(ctx, o.WaitUntil, d)
	})
}

func (s *Server) handleHistoryGoto(c *Ctx) error {
	var o HistoryNavRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.EntryID == 0 {
		return BadRequest("entryId is required")
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) {
		d, _ := c.Timeout(o.Timeout)
		return pg.GoToHistoryEntry(ctx, o.EntryID, o.WaitUntil, d)
	})
}

func (s *Server) handleHistory(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		entries, err := pg.NavigationHistory(ctx)
		if err != nil {
			return nil, err
		}
		return HistoryResponse{Entries: entries, Visited: pg.History()}, nil
	})
}

func (s *Server) handleStop(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.Stop(ctx)
	})
}

func (s *Server) handleWait(c *Ctx) error {
	var o browser.WaitOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if err := s.prepareWait(&o); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.WaitFor(ctx, o) })
}

func (s *Server) handleWaitNavigation(c *Ctx) error {
	var o HistoryNavRequest
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) {
		d, _ := c.Timeout(o.Timeout)
		return pg.WaitForNavigation(ctx, o.WaitUntil, d)
	})
}

func (s *Server) handleURL(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(URLResponse{URL: pg.CurrentURL()})
}

func (s *Server) handleTitle(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		t, err := pg.Title(ctx)
		return TitleResponse{Title: t}, err
	})
}

func (s *Server) handlePageInfo(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Info(ctx) })
}

func (s *Server) handleFrames(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.FrameTree(ctx) })
}

// --- capture ---

func (s *Server) handlePageScreenshot(c *Ctx) error {
	var o browser.ScreenshotOptions
	if err := c.BindAny(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	cap, err := pg.Screenshot(c.R.Context(), o)
	if err != nil {
		return err
	}
	s.mOps.Inc("screenshot")
	return c.Capture(cap, o.Encoding, nil, "screenshot")
}

func (s *Server) handlePagePDF(c *Ctx) error {
	var o browser.PDFOptions
	if err := c.BindAny(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	if o.Streamable() && c.wantsBytes(o.Encoding, "application/pdf") {
		st, err := pg.PDFStream(c.R.Context(), o)
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		s.mOps.Inc("pdf")
		return c.CaptureStream(st.Meta, st, nil, "document")
	}
	cap, err := pg.PDF(c.R.Context(), o)
	if err != nil {
		return err
	}
	s.mOps.Inc("pdf")
	return c.Capture(cap, o.Encoding, nil, "document")
}

func (s *Server) handlePageMHTML(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	cap, err := pg.MHTML(c.R.Context())
	if err != nil {
		return err
	}
	return c.Capture(cap, "", nil, "archive")
}

func (s *Server) handlePageContent(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		html, err := pg.Content(ctx, browser.ElementRef{Selector: c.Query("selector"), FrameRef: queryFrame(c)})
		if err != nil {
			return nil, err
		}
		return PageContentResponse{Content: html, Length: len(html), URL: pg.CurrentURL()}, nil
	})
}

func (s *Server) handlePageText(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		tc, _ := c.QueryBool("textContent", false)
		text, err := pg.Text(ctx, browser.ElementRef{Selector: c.Query("selector"), FrameRef: queryFrame(c)}, tc)
		if err != nil {
			return nil, err
		}
		return PageContentResponse{Content: text, Length: len(text), URL: pg.CurrentURL()}, nil
	})
}

func (s *Server) handleSetContent(c *Ctx) error {
	var o SetContentRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if l := s.limits().MaxHTMLLength; l > 0 && len(o.HTML) > l {
		return BadRequest("html exceeds %d bytes", l)
	}
	if len(o.TemplateData) > 0 && !bytes.Equal(bytes.TrimSpace(o.TemplateData), []byte("null")) {
		rendered, err := htmltemplate.Render(o.HTML, o.TemplateData, htmltemplate.Options{Strict: o.TemplateStrict, MaxOutput: int(s.cfg.Server.MaxBodyBytes)})
		if err != nil {
			return BadRequest("%v", err)
		}
		o.HTML = rendered
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetDocumentContent(ctx, o.HTML)
	})
}

// --- DOM ---

func (s *Server) pageJSON(kind string, fn func(ctx context.Context, p *browser.Page, c *Ctx) (json.RawMessage, error)) HandlerFunc {
	return func(c *Ctx) error {
		return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
			raw, err := fn(ctx, pg, c)
			if err != nil {
				return nil, err
			}
			s.mOps.Inc(kind)
			return raw, nil
		})
	}
}

func (s *Server) handleDomQuery(c *Ctx) error {
	var q browser.ElementQuery
	if err := c.Bind(&q, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Query(ctx, q) })
}

func (s *Server) handleDomExtract(c *Ctx) error {
	var spec browser.ExtractSpec
	if err := c.Bind(&spec, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Extract(ctx, spec) })
}

func (s *Server) handleDomFind(c *Ctx) error {
	var o FindTextRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.FindText(ctx, o.Text, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.CaseSensitive, o.Limit)
	})
}

func (s *Server) handleDomRect(c *Ctx) error {
	var o RectRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		rect, visible, err := pg.ElementRect(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.ScrollIntoView)
		if err != nil {
			return nil, err
		}
		return RectResponse{Rect: *rect, Visible: visible}, nil
	})
}

func (s *Server) handleDomHide(c *Ctx) error {
	var o SelectorsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if len(o.Selectors) == 0 {
		return BadRequest("selectors are required")
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		n, err := pg.HideElements(ctx, o.Selectors, o.Mode, o.FrameRef)
		return CountResult{Count: n}, err
	})
}

func (s *Server) handleDomStyle(c *Ctx) error {
	var o StyleRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.CSS == "" {
		return BadRequest("css is required")
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.InjectStyle(ctx, o.CSS, o.ID)
	})
}

// --- input ---

func (s *Server) selectorAction(fn func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error)) HandlerFunc {
	return func(c *Ctx) error {
		var o SelectorRequest
		if err := c.Bind(&o, false); err != nil {
			return err
		}
		return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return fn(ctx, pg, o.Ref()) })
	}
}

// queryFrame reads the optional frameId / frameSelector query parameters of
// GET endpoints.
func queryFrame(c *Ctx) browser.FrameRef {
	return browser.FrameRef{FrameID: c.Query("frameId"), FrameSelector: c.Query("frameSelector")}
}

func (s *Server) handleClick(c *Ctx) error {
	var o browser.ClickOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Click(ctx, o) })
}

func (s *Server) handleType(c *Ctx) error {
	var o browser.TypeOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Type(ctx, o) })
}

func (s *Server) handleFill(c *Ctx) error {
	var o browser.FillOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Fill(ctx, o) })
}

func (s *Server) handlePress(c *Ctx) error {
	var o browser.PressOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Press(ctx, o) })
}

// ClipboardRequest sets clipboard content.
type ClipboardRequest struct {
	Text string `json:"text" doc:"Plain text to place on the clipboard."`
	HTML string `json:"html,omitempty" doc:"Optional HTML flavour."`
}

func (s *Server) handleClipboardRead(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.ClipboardRead(ctx) })
}

func (s *Server) handleClipboardWrite(c *Ctx) error {
	var req ClipboardRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ClipboardWrite(ctx, req.Text, req.HTML)
	})
}

func (s *Server) handleHover(c *Ctx) error {
	var o HoverRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.Hover(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.X, o.Y)
	})
}

func (s *Server) handleSubmit(c *Ctx) error {
	var o SubmitRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.Submit(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.WaitForNavigation, o.WaitUntil)
	})
}

func (s *Server) handleSelect(c *Ctx) error {
	var o browser.SelectOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Select(ctx, o) })
}

func (s *Server) handleScroll(c *Ctx) error {
	var o browser.ScrollOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Scroll(ctx, o) })
}

func (s *Server) handleUpload(c *Ctx) error {
	var o browser.UploadOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Upload(ctx, o) })
}

func (s *Server) handleDrag(c *Ctx) error {
	var o browser.DragOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Drag(ctx, o) })
}

func (s *Server) handleTap(c *Ctx) error {
	var o browser.TapOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Tap(ctx, o) })
}

func (s *Server) handleMouse(c *Ctx) error {
	var o browser.MouseOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Mouse(ctx, o) })
}

func (s *Server) handleKeyboard(c *Ctx) error {
	var o browser.KeyboardOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Keyboard(ctx, o) })
}

func (s *Server) handleActions(c *Ctx) error {
	var o ActionsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if len(o.Steps) == 0 {
		return BadRequest("steps are required")
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	timeout, err := c.Timeout(o.Timeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), timeout*time.Duration(len(o.Steps)))
	defer cancel()
	results, runErr := s.runSteps(ctx, pg, o.Steps, timeout)
	resp := ActionsResponse{OK: runErr == nil, Steps: results, FinalURL: pg.CurrentURL()}
	if runErr != nil {
		status := http.StatusUnprocessableEntity
		if ae, ok := runErr.(*APIError); ok && ae.Status >= 400 {
			status = ae.Status
		}
		return c.JSON(status, resp)
	}
	return c.OK(resp)
}

// --- emulation ---

func (s *Server) emulationState(pg *browser.Page) EmulationStateResponse {
	return EmulationStateResponse{Emulation: pg.Emulation(), Viewport: pg.Viewport(), Dialogs: pg.DialogPolicy(), Scripts: pg.InitScripts(), Rules: pg.InterceptRules()}
}

func (s *Server) handleGetEmulation(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(s.emulationState(pg))
}

func (s *Server) handleApplyEmulation(c *Ctx) error {
	var o browser.EmulationOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if err := s.prepareEmulation(&o); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.ApplyEmulation(ctx, o); err != nil {
			return nil, err
		}
		return s.emulationState(pg), nil
	})
}

func (s *Server) handleResetEmulation(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.ResetEmulation(ctx); err != nil {
			return nil, err
		}
		return s.emulationState(pg), nil
	})
}

func (s *Server) handleGetViewport(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(pg.Viewport())
}

func (s *Server) handleSetViewport(c *Ctx) error {
	var v browser.Viewport
	if err := c.Bind(&v, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.SetViewport(ctx, v); err != nil {
			return nil, err
		}
		return pg.Viewport(), nil
	})
}

func (s *Server) handleSetDevice(c *Ctx) error {
	var o DeviceRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.ApplyEmulation(ctx, browser.EmulationOptions{Device: o.Device}); err != nil {
			return nil, err
		}
		return s.emulationState(pg), nil
	})
}

func (s *Server) okEmulation(c *Ctx, o browser.EmulationOptions) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ApplyEmulation(ctx, o)
	})
}

func (s *Server) handleSetUserAgent(c *Ctx) error {
	var o UserAgentRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.UserAgent == "" {
		return BadRequest("userAgent is required")
	}
	return s.okEmulation(c, browser.EmulationOptions{UserAgent: o.UserAgent, AcceptLanguage: o.AcceptLanguage, Platform: o.Platform})
}

func (s *Server) handleSetHeaders(c *Ctx) error {
	var o HeadersRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetExtraHeaders(ctx, o.Headers)
	})
}

func (s *Server) handleSetGeolocation(c *Ctx) error {
	var g browser.Geolocation
	if err := c.Bind(&g, false); err != nil {
		return err
	}
	return s.okEmulation(c, browser.EmulationOptions{Geolocation: &g})
}

func (s *Server) handleSetTimezone(c *Ctx) error {
	var o TimezoneRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.Timezone == "" {
		return BadRequest("timezone is required")
	}
	return s.okEmulation(c, browser.EmulationOptions{Timezone: o.Timezone})
}

func (s *Server) handleSetLocale(c *Ctx) error {
	var o LocaleRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.Locale == "" {
		return BadRequest("locale is required")
	}
	return s.okEmulation(c, browser.EmulationOptions{Locale: o.Locale})
}

func (s *Server) handleSetMedia(c *Ctx) error {
	var o MediaRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.okEmulation(c, browser.EmulationOptions{ColorScheme: o.ColorScheme, ReducedMotion: o.ReducedMotion, ForcedColors: o.ForcedColors, Contrast: o.Contrast, Media: o.Media})
}

func (s *Server) handleSetNetwork(c *Ctx) error {
	var o NetworkConditionsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.Preset != "" {
		return s.okEmulation(c, browser.EmulationOptions{NetworkPreset: o.Preset})
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetNetworkConditions(ctx, o.NetworkConditions)
	})
}

func (s *Server) handleSetCPU(c *Ctx) error {
	var o CPURequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.Rate < 1 {
		return BadRequest("rate must be at least 1")
	}
	return s.okEmulation(c, browser.EmulationOptions{CPUThrottlingRate: o.Rate})
}

func (s *Server) handleSetJavaScript(c *Ctx) error {
	var o JavaScriptRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.okEmulation(c, browser.EmulationOptions{JavaScriptEnabled: &o.Enabled})
}

func (s *Server) handleSetCredentials(c *Ctx) error {
	var o browser.Credentials
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.okEmulation(c, browser.EmulationOptions{Credentials: &o})
}

func (s *Server) handleSetPermissions(c *Ctx) error {
	var o PermissionsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if len(o.Permissions) == 0 {
		return BadRequest("permissions are required")
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.GrantPermissions(ctx, o.Permissions)
	})
}

func (s *Server) handleResetPermissions(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ResetPermissions(ctx)
	})
}

func (s *Server) handleSetBlockedURLs(c *Ctx) error {
	var o PatternsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetBlockedURLs(ctx, o.Patterns)
	})
}

// --- network ---

func (s *Server) handleNetworkRequests(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	after, err := c.QueryInt64("after", 0)
	if err != nil {
		return err
	}
	cursorSeq, hasCursor, err := seqCursor(c)
	if err != nil {
		return err
	}
	if hasCursor {
		after = cursorSeq
	}
	minStatus, _ := c.QueryInt("minStatus", 0)
	maxStatus, _ := c.QueryInt("maxStatus", 0)
	failed, _ := c.QueryBool("failed", false)
	limit, _ := c.QueryInt("limit", 0)
	since, _, err := queryTime(c, "since")
	if err != nil {
		return err
	}
	until, _, err := queryTime(c, "until")
	if err != nil {
		return err
	}
	f := browser.NetworkFilter{AfterSeq: after, URLPattern: c.Query("url"), ResourceType: c.Query("type"), Method: c.Query("method"), MinStatus: minStatus, MaxStatus: maxStatus, FailedOnly: failed, Text: c.Query("q"), Since: since, Until: until}
	// With a cursor (or an explicit after) results page forward; otherwise
	// limit keeps the newest entries as before.
	forward := hasCursor || c.Query("after") != ""
	if forward && limit <= 0 {
		limit = defaultPageLimit
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}
	f.Forward = forward
	if forward {
		f.Limit = limit + 1
	} else {
		f.Limit = limit
	}
	entries := pg.Network(f)
	resp := NetworkLogResponse{Inflight: pg.InflightRequests()}
	if forward && len(entries) > limit {
		entries = entries[:limit]
		resp.NextCursor = encodeCursor(strconv.FormatInt(entries[len(entries)-1].Seq, 10))
		resp.HasMore = true
	}
	resp.Requests = entries
	resp.Count = len(entries)
	return c.OK(resp)
}

// WebSocketListResponse lists WebSocket connections.
type WebSocketListResponse struct {
	WebSockets []browser.WebSocketEntry `json:"webSockets" doc:"Connections, oldest first."`
	Count      int                      `json:"count" doc:"Number of connections returned."`
}

func webSocketFilter(c *Ctx) (browser.WebSocketFilter, error) {
	after, err := c.QueryInt64("after", 0)
	if err != nil {
		return browser.WebSocketFilter{}, err
	}
	limit, err := c.QueryInt("limit", 0)
	if err != nil {
		return browser.WebSocketFilter{}, err
	}
	includeFrames, err := c.QueryBool("includeFrames", false)
	if err != nil {
		return browser.WebSocketFilter{}, err
	}
	f := browser.WebSocketFilter{URLPattern: c.Query("url"), State: c.Query("state"), IncludeFrames: includeFrames, Direction: c.Query("direction"), Contains: c.Query("contains"), AfterSeq: after, Limit: limit}
	switch f.Direction {
	case "", "sent", "received":
	default:
		return f, BadRequest("direction must be sent or received")
	}
	return f, nil
}

func (s *Server) handleWebSockets(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	f, err := webSocketFilter(c)
	if err != nil {
		return err
	}
	entries := pg.WebSockets(f)
	return c.OK(WebSocketListResponse{WebSockets: entries, Count: len(entries)})
}

func (s *Server) handleWebSocket(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	f, err := webSocketFilter(c)
	if err != nil {
		return err
	}
	entry, ok := pg.WebSocket(c.Param("requestId"), f)
	if !ok {
		return NotFound("no websocket with request id %q", c.Param("requestId"))
	}
	return c.OK(entry)
}

func (s *Server) handleClearNetwork(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(CountResult{Count: pg.ClearNetwork()})
}

func (s *Server) handleNetworkRequest(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	e, ok := pg.NetworkEntry(c.Param("requestId"))
	if !ok {
		return NotFound("request %q not found", c.Param("requestId"))
	}
	return c.OK(e)
}

func (s *Server) handleResponseBody(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.GetResponseBody(ctx, c.Param("requestId"))
	})
}

func (s *Server) handlePageHAR(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		bodies, _ := c.QueryBool("includeBodies", false)
		return pg.ExportHAR(ctx, bodies, s.versionString())
	})
}

func (s *Server) handleListIntercept(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	rules := pg.InterceptRules()
	return c.OK(InterceptRulesResponse{Rules: rules, Count: len(rules)})
}

func (s *Server) handleAddIntercept(c *Ctx) error {
	var o InterceptRulesRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if len(o.Rules) == 0 {
		return BadRequest("rules are required")
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	err = pg.Do(c.R.Context(), 0, func(ctx context.Context) error {
		_, err := pg.AddInterceptRules(ctx, o.Rules)
		return err
	})
	if err != nil {
		return err
	}
	rules := pg.InterceptRules()
	return c.Created(InterceptRulesResponse{Rules: rules, Count: len(rules)})
}

func (s *Server) handleClearIntercept(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	var n int
	err = pg.Do(c.R.Context(), 0, func(ctx context.Context) error {
		var e error
		n, e = pg.ClearInterceptRules(ctx)
		return e
	})
	if err != nil {
		return err
	}
	return c.OK(CountResult{Count: n})
}

func (s *Server) handleDeleteIntercept(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	id := c.Param("ruleId")
	if err := pg.Do(c.R.Context(), 0, func(ctx context.Context) error { return pg.RemoveInterceptRule(ctx, id) }); err != nil {
		return err
	}
	return c.Deleted("interceptRule", id)
}

// CacheToggleRequest enables or disables the HTTP cache.
type CacheToggleRequest struct {
	Enabled bool `json:"enabled" doc:"Whether the HTTP cache may serve responses."`
}

// CacheStorageListResponse lists Cache API caches.
type CacheStorageListResponse struct {
	Caches []browser.CacheInfo `json:"caches" doc:"Caches of the origin."`
	Count  int                 `json:"count" doc:"Number of caches."`
}

// CacheEntriesResponse lists entries of one cache.
type CacheEntriesResponse struct {
	Entries []browser.CacheEntry `json:"entries" doc:"Cached request/response pairs."`
	Count   int                  `json:"count" doc:"Entries returned."`
	Total   int                  `json:"total" doc:"Entries in the cache (matching the filter)."`
}

func (s *Server) handleSetCache(c *Ctx) error {
	var req CacheToggleRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.SetCacheEnabled(ctx, req.Enabled)
	})
}

func (s *Server) handleCacheStorageList(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		caches, err := pg.CacheStorageList(ctx, c.Query("origin"))
		if err != nil {
			return nil, err
		}
		return CacheStorageListResponse{Caches: caches, Count: len(caches)}, nil
	})
}

func (s *Server) handleCacheStorageEntries(c *Ctx) error {
	limit, err := c.QueryInt("limit", 0)
	if err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		entries, total, err := pg.CacheStorageEntries(ctx, c.Query("origin"), c.Param("cacheName"), limit, c.Query("path"))
		if err != nil {
			return nil, err
		}
		return CacheEntriesResponse{Entries: entries, Count: len(entries), Total: total}, nil
	})
}

func (s *Server) handleCacheStorageDelete(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		n, err := pg.CacheStorageDelete(ctx, c.Query("origin"), c.Param("cacheName"))
		return CountResult{Count: n}, err
	})
}

func (s *Server) handleCacheStorageDeleteAll(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		n, err := pg.CacheStorageDelete(ctx, c.Query("origin"), "")
		return CountResult{Count: n}, err
	})
}

func (s *Server) handleServiceWorkers(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.ServiceWorkers(ctx) })
}

func (s *Server) handleServiceWorkersUpdate(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.UpdateServiceWorkers(ctx, c.Query("scope"))
	})
}

func (s *Server) handleServiceWorkersUnregister(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.UnregisterServiceWorkers(ctx, c.Query("scope"))
	})
}

func (s *Server) handleCoverageStart(c *Ctx) error {
	var o browser.CoverageOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.StartCoverage(ctx, o)
	})
}

func (s *Server) handleCoverageStop(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.StopCoverage(ctx) })
}

func (s *Server) handleHeapSnapshot(c *Ctx) error {
	var o browser.HeapSnapshotOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), s.cfg.Server.RequestTimeout.Std())
	defer cancel()
	data, err := pg.HeapSnapshot(ctx, o)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Content-Disposition", `attachment; filename="page.heapsnapshot"`)
	c.W.WriteHeader(http.StatusOK)
	_, err = c.W.Write(data)
	return err
}

func (s *Server) handleHeapUsage(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.HeapUsage(ctx) })
}

func (s *Server) handleClearCache(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ClearCache(ctx)
	})
}

// --- cookies & storage ---

func (s *Server) handlePageCookies(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		cookies, err := pg.Cookies(ctx, c.R.URL.Query()["url"])
		if err != nil {
			return nil, err
		}
		return CookieList{Cookies: cookies, Count: len(cookies)}, nil
	})
}

func (s *Server) handleSetPageCookies(c *Ctx) error {
	var o SessionCookiesRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	cookies, err := o.cookies()
	if err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if err := pg.SetCookies(ctx, cookies); err != nil {
			return nil, err
		}
		cookies, err := pg.Cookies(ctx, nil)
		if err != nil {
			return nil, err
		}
		return CookieList{Cookies: cookies, Count: len(cookies)}, nil
	})
}

func (s *Server) handleDeletePageCookies(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		if name := c.Query("name"); name != "" {
			return OKResult{OK: true}, pg.DeleteCookies(ctx, name, c.Query("domain"), c.Query("path"), c.Query("url"))
		}
		return OKResult{OK: true}, pg.ClearCookies(ctx)
	})
}

func (s *Server) handleStorageList(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.StorageList(ctx, c.Param("area")) })
}

func (s *Server) handleStorageSet(c *Ctx) error {
	var o StorageItemsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		n, err := pg.StorageSet(ctx, c.Param("area"), o.Items)
		return CountResult{Count: n}, err
	})
}

func (s *Server) handleStorageClear(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		n, err := pg.StorageClear(ctx, c.Param("area"))
		return CountResult{Count: n}, err
	})
}

func (s *Server) handleStorageGet(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		v, err := pg.StorageGet(ctx, c.Param("area"), c.Param("key"))
		if err != nil {
			return nil, err
		}
		return StorageValueResponse{Key: c.Param("key"), Value: v, Exists: v != nil}, nil
	})
}

func (s *Server) handleStorageRemove(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.StorageRemove(ctx, c.Param("area"), c.Param("key"))
	})
}

func (s *Server) handleClearOrigin(c *Ctx) error {
	var o ClearOriginRequest
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ClearStorageForOrigin(ctx, o.Origin, o.Types)
	})
}

// --- console & dialogs ---

func (s *Server) handlePageConsole(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	after, err := c.QueryInt64("after", 0)
	if err != nil {
		return err
	}
	cursorSeq, hasCursor, err := seqCursor(c)
	if err != nil {
		return err
	}
	if hasCursor {
		after = cursorSeq
	}
	limit, _ := c.QueryInt("limit", 0)
	since, _, err := queryTime(c, "since")
	if err != nil {
		return err
	}
	until, _, err := queryTime(c, "until")
	if err != nil {
		return err
	}
	forward := hasCursor || c.Query("after") != ""
	if forward && limit <= 0 {
		limit = defaultPageLimit
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}
	f := browser.ConsoleFilter{AfterSeq: after, Types: c.Query("type"), Text: c.Query("q"), Since: since, Until: until, Forward: forward, Limit: limit}
	if forward {
		f.Limit = limit + 1
	}
	entries := pg.ConsoleFiltered(f)
	resp := ConsoleLogResponse{}
	if forward && len(entries) > limit {
		entries = entries[:limit]
		resp.NextCursor = encodeCursor(strconv.FormatInt(entries[len(entries)-1].Seq, 10))
		resp.HasMore = true
	}
	resp.Entries = entries
	resp.Count = len(entries)
	return c.OK(resp)
}

func (s *Server) handleClearConsole(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(CountResult{Count: pg.ClearConsole()})
}

func (s *Server) handleDialogs(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(DialogsResponse{Dialogs: pg.Dialogs(), Policy: pg.DialogPolicy()})
}

func (s *Server) handleClearDialogs(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(CountResult{Count: pg.ClearDialogs()})
}

func (s *Server) handleDialogPolicy(c *Ctx) error {
	var o browser.DialogPolicy
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	if err := pg.SetDialogPolicy(o); err != nil {
		return err
	}
	return c.OK(pg.DialogPolicy())
}

// --- downloads ---

func (s *Server) handleDownloads(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(DownloadsResponse{Downloads: pg.Downloads()})
}

func (s *Server) download(c *Ctx) (*browser.Page, browser.DownloadEntry, error) {
	pg, err := c.page()
	if err != nil {
		return nil, browser.DownloadEntry{}, err
	}
	d, ok := pg.Download(c.Param("guid"))
	if !ok {
		return nil, browser.DownloadEntry{}, NotFound("download %q not found", c.Param("guid"))
	}
	return pg, d, nil
}

func (s *Server) handleDownload(c *Ctx) error {
	_, d, err := s.download(c)
	if err != nil {
		return err
	}
	return c.OK(d)
}

func (s *Server) downloadPath(pg *browser.Page, d browser.DownloadEntry) (string, error) {
	dir := pg.Session().DownloadDir()
	candidates := []string{d.Path, filepath.Join(dir, d.GUID)}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(dir, abs)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			return abs, nil
		}
	}
	return "", NotFound("downloaded file is not available")
}

func (s *Server) handleDownloadFile(c *Ctx) error {
	pg, d, err := s.download(c)
	if err != nil {
		return err
	}
	if d.State != "completed" {
		return Errorf(http.StatusConflict, "conflict", "download is %s", d.State)
	}
	path, err := s.downloadPath(pg, d)
	if err != nil {
		return err
	}
	st, err := os.Stat(path)
	if err != nil {
		return NotFound("downloaded file is not available")
	}
	if max := s.limits().MaxDownloadBytes; max > 0 && st.Size() > max {
		return Errorf(http.StatusRequestEntityTooLarge, "limit_exceeded", "download exceeds %d bytes", max)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	name := d.SuggestedFilename
	if name == "" {
		name = d.GUID
	}
	c.W.Header().Set("Content-Type", "application/octet-stream")
	c.W.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, strings.ReplaceAll(name, `"`, "")))
	http.ServeContent(c.W, c.R, name, st.ModTime(), f)
	return nil
}

func (s *Server) handleDeleteDownload(c *Ctx) error {
	pg, d, err := s.download(c)
	if err != nil {
		return err
	}
	if path, err := s.downloadPath(pg, d); err == nil {
		_ = os.Remove(path)
	}
	return c.Deleted("download", d.GUID)
}

// --- scripting ---

func (s *Server) handlePageEvaluate(c *Ctx) error {
	var o browser.EvaluateOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if err := s.prepareEvaluate(&o); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) {
		s.mOps.Inc("evaluate")
		return pg.Evaluate(ctx, o)
	})
}

func (s *Server) handleListScripts(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(InitScriptsResponse{Scripts: pg.InitScripts()})
}

func (s *Server) handleAddScript(c *Ctx) error {
	var o InitScriptRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if o.ScriptID != "" {
		if o.Source != "" {
			return BadRequest("source and scriptId are mutually exclusive")
		}
		src, err := s.registeredScript(o.ScriptID)
		if err != nil {
			return err
		}
		o.Source = src
	} else if s.cfg.Security.DisableEvaluate {
		return errEvaluateDisabled
	}
	if o.Source == "" {
		return BadRequest("source or scriptId is required")
	}
	if l := s.limits().MaxScriptLength; l > 0 && len(o.Source) > l {
		return BadRequest("source exceeds %d bytes", l)
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	var id string
	err = pg.Do(c.R.Context(), 0, func(ctx context.Context) error {
		var e error
		id, e = pg.AddInitScript(ctx, o.ID, o.Source)
		return e
	})
	if err != nil {
		return err
	}
	return c.Created(InitScriptResponse{ID: id})
}

func (s *Server) handleRemoveScript(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	id := c.Param("scriptId")
	if err := pg.RemoveInitScript(c.R.Context(), id); err != nil {
		return err
	}
	return c.Deleted("initScript", id)
}

func (s *Server) handlePageCDP(c *Ctx) error {
	var cmd browser.RawCommand
	if err := c.Bind(&cmd, false); err != nil {
		return err
	}
	return s.pageOp(c, cmd.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.RawCall(ctx, cmd) })
}

// --- diagnostics ---

func (s *Server) handlePagePerformance(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Performance(ctx) })
}

func (s *Server) handlePageAccessibility(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		depth, _ := c.QueryInt("depth", 0)
		interesting, _ := c.QueryBool("interestingOnly", false)
		nested, _ := c.QueryBool("nested", false)
		return pg.AccessibilityTree(ctx, depth, interesting, nested)
	})
}

func (s *Server) handleTraceStart(c *Ctx) error {
	var o browser.TraceOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.StartTracing(ctx, o)
	})
}

func (s *Server) writeTrace(c *Ctx, data []byte) error {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Content-Disposition", `attachment; filename="trace.json"`)
	c.W.WriteHeader(http.StatusOK)
	_, err := c.W.Write(data)
	return err
}

func (s *Server) handleTraceStop(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	data, err := pg.StopTracing(c.R.Context())
	if err != nil {
		return err
	}
	return s.writeTrace(c, data)
}

func (s *Server) handleTrace(c *Ctx) error {
	var o browser.TraceOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	data, err := pg.Trace(c.R.Context(), o)
	if err != nil {
		return err
	}
	return s.writeTrace(c, data)
}

func (s *Server) handleRecordingStart(c *Ctx) error {
	var o browser.RecordingOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.StartRecording(ctx, o)
	})
}

func (s *Server) handleRecordingStop(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	cap, err := pg.StopRecording(c.R.Context())
	if err != nil {
		return err
	}
	return c.Capture(cap, "", nil, "recording")
}

func (s *Server) handleRecording(c *Ctx) error {
	var o browser.RecordingOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	cap, err := pg.Record(c.R.Context(), o)
	if err != nil {
		return err
	}
	return c.Capture(cap, "", nil, "recording")
}
