package api

import "github.com/newfoundcodes/surfmonkey/internal/browser"

// The options of an operation that can be asked for in more than one way: as a one-shot request, as a route of a
// page, as a step of a sequence. Each is declared here once. A request embeds it, with what only the request
// carries (the page to load, a timeout), and a step uses it as its parameters, so a field, its documentation and
// its values are the same wherever it is spelled, and a field added here is there for all of them.
//
// Their names end in Params, which is what names the schema of a step after the step (StepLinksParams), so the
// published document does not change with the Go type that a step shares. params_test.go holds the requests and
// the steps to it.

// SelectorParams is the element that a route or a step acts on.
type SelectorParams struct {
	Selector string `json:"selector" doc:"Selector: CSS by default, or an engine prefix such as text=, role=, testid=, xpath= chained with >>." example:"#email"`
	browser.FrameRef
}

// Ref is the element as the engine takes it.
func (p SelectorParams) Ref() browser.ElementRef {
	return browser.ElementRef{Selector: p.Selector, FrameRef: p.FrameRef}
}

// SelectorsParams are several elements that a route or a step acts on.
type SelectorsParams struct {
	Selectors []string `json:"selectors" doc:"Selectors (CSS, text=, role=, … chained with >>)." example:"[\".cookie-banner\",\"#chat-widget\"]"`
	browser.FrameRef
}

// HoverParams is where the mouse goes: an element, or a point of the viewport.
type HoverParams struct {
	Selector string  `json:"selector,omitempty" doc:"Element to hover (CSS, text=, role=, … chained with >>)."`
	X        float64 `json:"x,omitempty" doc:"Viewport X when no selector."`
	Y        float64 `json:"y,omitempty" doc:"Viewport Y when no selector."`
	browser.FrameRef
}

// WaitUntilParams is the lifecycle event that an operation waits for.
type WaitUntilParams struct {
	WaitUntil string `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for." enum:"load,domcontentloaded,networkidle,networkalmostidle,commit,none"`
}

// SubmitParams submits the form of an element.
type SubmitParams struct {
	Selector          string `json:"selector" doc:"Element inside the form."`
	WaitForNavigation bool   `json:"waitForNavigation,omitempty" doc:"Wait for the resulting navigation."`
	WaitUntilParams
	browser.FrameRef
}

// ReloadParams reloads a page.
type ReloadParams struct {
	IgnoreCache bool `json:"ignoreCache,omitempty" doc:"Bypass the HTTP cache."`
	WaitUntilParams
}

// WaitPopupParams waits for a popup of a page.
type WaitPopupParams struct {
	After   int            `json:"after,omitempty" doc:"Return once more than this many popups have been opened (0 = any popup). Use the popupCount of the page summary from before the action to wait for exactly the popup that the action opens."`
	Timeout browser.Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds (default 30000)."`
}

// SetContentParams replaces the document of a page.
type SetContentParams struct {
	HTML string `json:"html" doc:"Document HTML."`
}

// UserAgentParams overrides the user agent.
type UserAgentParams struct {
	UserAgent      string `json:"userAgent" doc:"User-Agent string."`
	AcceptLanguage string `json:"acceptLanguage,omitempty" doc:"Accept-Language value."`
	Platform       string `json:"platform,omitempty" doc:"navigator.platform value."`
}

// HeadersParams sets extra headers.
type HeadersParams struct {
	Headers map[string]string `json:"headers" doc:"Headers sent with every request. Send an empty object to clear."`
}

// PermissionsParams grants permissions.
type PermissionsParams struct {
	Permissions []string `json:"permissions" doc:"Permissions to grant." example:"[\"geolocation\",\"notifications\"]"`
}

// PatternsParams sets URL patterns.
type PatternsParams struct {
	Patterns []string `json:"patterns" doc:"URL patterns (Chromium wildcard syntax). Empty clears." example:"[\"*.ads.example.com*\"]"`
}

// InitScriptParams registers a script for every new document.
type InitScriptParams struct {
	Source   string `json:"source,omitempty" doc:"JavaScript evaluated before any page script in every new document. Required unless scriptId is set." example:"Object.defineProperty(navigator, 'webdriver', {get: () => false})"`
	ScriptID string `json:"scriptId,omitempty" doc:"Register a script pre-registered on the server (security.scripts.dir) instead of source; allowed even when client JavaScript is disabled."`
}

// StyleParams injects CSS.
type StyleParams struct {
	CSS string `json:"css" doc:"CSS source." example:"body { background: white !important }"`
	ID  string `json:"id,omitempty" doc:"Id attribute of the style element."`
}

// InterceptRulesParams adds interception rules.
type InterceptRulesParams struct {
	Rules []browser.InterceptRule `json:"rules" doc:"Rules to add."`
}

// ContentParams picks what content and text return.
type ContentParams struct {
	Selector    string `json:"selector,omitempty" doc:"Return only this element (CSS, text=, role=, … chained with >>)."`
	TextContent bool   `json:"textContent,omitempty" doc:"For text: use textContent instead of innerText."`
	browser.FrameRef
}

// LinksParams picks the links that are listed.
type LinksParams struct {
	Unique bool `json:"unique,omitempty" doc:"Deduplicate by href."`
	Limit  int  `json:"limit,omitempty" doc:"Maximum links."`
}

// LimitParams limits a list.
type LimitParams struct {
	Limit int `json:"limit,omitempty" doc:"Maximum items."`
}

// TablesParams picks the tables that are extracted.
type TablesParams struct {
	Selector string `json:"selector,omitempty" doc:"Table selector (default table)."`
	Limit    int    `json:"limit,omitempty" doc:"Maximum tables."`
	MaxRows  int    `json:"maxRows,omitempty" doc:"Maximum rows per table."`
	browser.FrameRef
}

// FindParams searches the text of a page.
type FindParams struct {
	Text          string `json:"text" doc:"Text to find." example:"Sign in"`
	Selector      string `json:"selector,omitempty" doc:"Search inside this element."`
	CaseSensitive bool   `json:"caseSensitive,omitempty" doc:"Case sensitive search."`
	Limit         int    `json:"limit,omitempty" doc:"Maximum matches."`
	browser.FrameRef
}

// AccessibilityParams picks the part of the accessibility tree that is returned.
type AccessibilityParams struct {
	Depth           int  `json:"depth,omitempty" doc:"Maximum depth."`
	InterestingOnly bool `json:"interestingOnly,omitempty" doc:"Skip ignored and anonymous nodes."`
	Nested          bool `json:"nested,omitempty" doc:"Nested tree instead of a flat list."`
}

// HARParams picks what a HAR holds.
type HARParams struct {
	IncludeBodies bool `json:"includeBodies,omitempty" doc:"Include response bodies (can be large)."`
}
