package api

import (
	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

type selectorParams struct {
	Selector string `json:"selector" doc:"Selector of the element (CSS, text=, role=, testid=, xpath= … chained with >>)."`
	browser.FrameRef
}

func (p selectorParams) ref() browser.ElementRef {
	return browser.ElementRef{Selector: p.Selector, FrameRef: p.FrameRef}
}

type hoverParams struct {
	Selector string  `json:"selector,omitempty" doc:"Element to hover."`
	X        float64 `json:"x,omitempty" doc:"Viewport X when no selector."`
	Y        float64 `json:"y,omitempty" doc:"Viewport Y when no selector."`
	browser.FrameRef
}

type submitParams struct {
	Selector          string `json:"selector" doc:"Element inside the form to submit."`
	WaitForNavigation bool   `json:"waitForNavigation,omitempty" doc:"Wait for the resulting navigation."`
	WaitUntil         string `json:"waitUntil,omitempty" doc:"Lifecycle event for waitForNavigation."`
	browser.FrameRef
}

type waitPopupParams struct {
	After   int            `json:"after,omitempty" doc:"Return once more than this many popups exist (0 = any popup)."`
	Timeout browser.Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
}

type sleepParams struct {
	Ms int `json:"ms" doc:"Milliseconds to wait." example:"500"`
}

type reloadParams struct {
	IgnoreCache bool   `json:"ignoreCache,omitempty" doc:"Bypass the cache."`
	WaitUntil   string `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for."`
}

type historyParams struct {
	WaitUntil string `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for."`
}

type contentParams struct {
	Selector    string `json:"selector,omitempty" doc:"Limit to this element."`
	TextContent bool   `json:"textContent,omitempty" doc:"Use textContent instead of innerText (text step)."`
	browser.FrameRef
}

type cookiesParams struct {
	Cookies []browser.Cookie `json:"cookies" doc:"Cookies to set."`
}

type deleteCookieParams struct {
	Name   string `json:"name" doc:"Cookie name."`
	Domain string `json:"domain,omitempty" doc:"Cookie domain."`
	Path   string `json:"path,omitempty" doc:"Cookie path."`
	URL    string `json:"url,omitempty" doc:"URL to match."`
}

type headersParams struct {
	Headers map[string]string `json:"headers" doc:"Extra headers sent with every request."`
}

type userAgentParams struct {
	UserAgent      string `json:"userAgent" doc:"User-Agent string."`
	AcceptLanguage string `json:"acceptLanguage,omitempty" doc:"Accept-Language value."`
	Platform       string `json:"platform,omitempty" doc:"navigator.platform value."`
}

type permissionsParams struct {
	Permissions []string `json:"permissions" doc:"Permissions to grant."`
}

type patternsParams struct {
	Patterns []string `json:"patterns" doc:"URL patterns."`
}

type storageParams struct {
	Area  string            `json:"area,omitempty" doc:"local or session." enum:"local,session"`
	Op    string            `json:"op" doc:"Operation." enum:"list,get,set,remove,clear"`
	Key   string            `json:"key,omitempty" doc:"Key for get/remove."`
	Value string            `json:"value,omitempty" doc:"Value for set with a single key."`
	Items map[string]string `json:"items,omitempty" doc:"Key/value pairs for set."`
}

type cssParams struct {
	CSS string `json:"css" doc:"CSS source."`
	ID  string `json:"id,omitempty" doc:"Id of the style element."`
}

type sourceParams struct {
	Source   string `json:"source,omitempty" doc:"JavaScript source evaluated in every new document."`
	ScriptID string `json:"scriptId,omitempty" doc:"A script pre-registered on the server (security.scripts.dir) instead of source."`
}

type selectorsParams struct {
	Selectors []string `json:"selectors" doc:"Selectors (CSS, text=, role=, … chained with >>)."`
	browser.FrameRef
}

type rulesParams struct {
	Rules []browser.InterceptRule `json:"rules" doc:"Interception rules."`
}

type htmlParams struct {
	HTML string `json:"html" doc:"Document HTML."`
}

type assertParams struct {
	Expression string `json:"expression" doc:"JavaScript expression that must be truthy." example:"document.querySelector('#ok') !== null"`
	Message    string `json:"message,omitempty" doc:"Failure message."`
}

type findParams struct {
	Text          string `json:"text" doc:"Text to search."`
	Selector      string `json:"selector,omitempty" doc:"Search inside this element."`
	CaseSensitive bool   `json:"caseSensitive,omitempty" doc:"Case sensitive search."`
	Limit         int    `json:"limit,omitempty" doc:"Maximum matches returned."`
	browser.FrameRef
}

type linksParams struct {
	Unique bool `json:"unique,omitempty" doc:"Deduplicate by href."`
	Limit  int  `json:"limit,omitempty" doc:"Maximum links."`
}

type limitParams struct {
	Limit int `json:"limit,omitempty" doc:"Maximum items."`
}

type tablesParams struct {
	Selector string `json:"selector,omitempty" doc:"Table selector (default table)."`
	Limit    int    `json:"limit,omitempty" doc:"Maximum tables."`
	MaxRows  int    `json:"maxRows,omitempty" doc:"Maximum rows per table."`
	browser.FrameRef
}

type a11yParams struct {
	Depth           int  `json:"depth,omitempty" doc:"Maximum depth."`
	InterestingOnly bool `json:"interestingOnly,omitempty" doc:"Skip ignored and anonymous nodes."`
	Nested          bool `json:"nested,omitempty" doc:"Return a nested tree instead of a flat list."`
}

type scrollBottomParams struct {
	DelayMs int `json:"delayMs,omitempty" doc:"Delay between scroll steps."`
}

type waitNavParams struct {
	WaitUntil string `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for."`
}

type checkParams struct {
	Selector string `json:"selector" doc:"Checkbox or radio selector."`
	browser.FrameRef
}

type harParams struct {
	IncludeBodies bool `json:"includeBodies,omitempty" doc:"Include response bodies."`
}

type rawParams = browser.RawCommand
