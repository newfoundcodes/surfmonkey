package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"
)

// Cookies returns the cookies of the session, optionally filtered by URLs.
func (p *Page) Cookies(ctx context.Context, urls []string) ([]Cookie, error) {
	var out []Cookie
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		var cookies []*network.Cookie
		if len(urls) > 0 {
			res, err := call(ctx, p, network.GetCookies, network.GetCookiesParams{URLs: urls})
			if err != nil {
				return WrapError(CodeProtocol, err, "get cookies")
			}
			cookies = res.Cookies
		} else {
			res, err := chromedp.CallBrowser(ctxWithParent(ctx, p.inst.ctx), storage.GetCookies, storage.GetCookiesParams{BrowserContextID: p.session.bctxID})
			if err != nil {
				return WrapError(CodeProtocol, err, "get cookies")
			}
			cookies = res.Cookies
		}
		out = make([]Cookie, 0, len(cookies))
		for _, c := range cookies {
			if c == nil {
				continue
			}
			out = append(out, Cookie{
				Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Expires: c.Expires, HTTPOnly: c.HTTPOnly,
				Secure: c.Secure, SameSite: string(c.SameSite), Session: c.Session, Size: c.Size, Priority: string(c.Priority),
			})
		}
		return nil
	})
	return out, err
}

// setCookies stores cookies. Callers hold the page lock.
func (p *Page) setCookies(ctx context.Context, cookies []Cookie) error {
	if l := p.engine.lim().MaxCookies; l > 0 && len(cookies) > l {
		return NewError(CodeInvalidArgument, "at most %d cookies per request", l)
	}
	params := make([]*network.CookieParam, 0, len(cookies))
	for i, c := range cookies {
		if c.Name == "" {
			return NewError(CodeInvalidArgument, "cookies[%d].name is required", i)
		}
		if c.URL == "" && c.Domain == "" {
			return NewError(CodeInvalidArgument, "cookies[%d] needs a url or domain", i)
		}
		cp := &network.CookieParam{Name: c.Name, Value: c.Value, URL: c.URL, Domain: c.Domain, Path: c.Path, Secure: c.Secure, HTTPOnly: c.HTTPOnly}
		if c.Path == "" && c.URL == "" {
			cp.Path = "/"
		}
		if c.SameSite != "" {
			switch strings.ToLower(c.SameSite) {
			case "strict":
				cp.SameSite = network.CookieSameSiteStrict
			case "lax":
				cp.SameSite = network.CookieSameSiteLax
			case "none":
				cp.SameSite = network.CookieSameSiteNone
				cp.Secure = true
			default:
				return NewError(CodeInvalidArgument, "cookies[%d].sameSite must be Strict, Lax or None", i)
			}
		}
		if c.Expires > 0 {
			cp.Expires = cdp.TimeSinceEpoch(c.Expires)
		}
		params = append(params, cp)
	}
	if _, err := chromedp.CallBrowser(ctxWithParent(ctx, p.inst.ctx), storage.SetCookies, storage.SetCookiesParams{Cookies: params, BrowserContextID: p.session.bctxID}); err != nil {
		return WrapError(CodeInvalidArgument, err, "set cookies")
	}
	return nil
}

// SetCookies stores cookies with exclusive access.
func (p *Page) SetCookies(ctx context.Context, cookies []Cookie) error {
	return p.Do(ctx, 0, func(ctx context.Context) error { return p.setCookies(ctx, cookies) })
}

// DeleteCookies removes cookies by name and optional domain/path/url.
func (p *Page) DeleteCookies(ctx context.Context, name, domain, path, url string) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if name == "" {
			return NewError(CodeInvalidArgument, "cookie name is required")
		}
		if _, err := call(ctx, p, network.DeleteCookies, network.DeleteCookiesParams{Name: name, Domain: domain, Path: path, URL: url}); err != nil {
			return WrapError(CodeProtocol, err, "delete cookies")
		}
		return nil
	})
}

// ClearCookies deletes every cookie of the session.
func (p *Page) ClearCookies(ctx context.Context) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if _, err := chromedp.CallBrowser(ctxWithParent(ctx, p.inst.ctx), storage.ClearCookies, storage.ClearCookiesParams{BrowserContextID: p.session.bctxID}); err != nil {
			return WrapError(CodeProtocol, err, "clear cookies")
		}
		return nil
	})
}

// ClearCache clears the HTTP cache.
func (p *Page) ClearCache(ctx context.Context) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if _, err := call(ctx, p, network.ClearBrowserCache, cdp.Empty{}); err != nil {
			return WrapError(CodeProtocol, err, "clear cache")
		}
		return nil
	})
}

// ClearStorageForOrigin wipes storage (cookies, local storage, caches, ...)
// for an origin.
func (p *Page) ClearStorageForOrigin(ctx context.Context, origin, types string) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if origin == "" {
			origin = originOf(p.CurrentURL())
		}
		if origin == "" {
			return NewError(CodeInvalidArgument, "origin is required when the page has no URL")
		}
		if types == "" {
			types = "all"
		}
		if _, err := call(ctx, p, storage.ClearDataForOrigin, storage.ClearDataForOriginParams{Origin: origin, StorageTypes: types}); err != nil {
			return WrapError(CodeProtocol, err, "clear storage")
		}
		return nil
	})
}

// ResponseBody returns the body of a captured response.
type ResponseBody struct {
	RequestID string `json:"requestId" doc:"Request id."`
	URL       string `json:"url,omitempty" doc:"Request URL."`
	MimeType  string `json:"mimeType,omitempty" doc:"Response MIME type."`
	Base64    bool   `json:"base64Encoded" doc:"Body is base64 encoded binary."`
	Body      string `json:"body" doc:"Response body."`
	Size      int    `json:"size" doc:"Body size in bytes."`
	Truncated bool   `json:"truncated,omitempty" doc:"Body exceeded the configured limit and was cut."`
}

// GetResponseBody fetches a captured response body.
func (p *Page) GetResponseBody(ctx context.Context, requestID string) (*ResponseBody, error) {
	var out *ResponseBody
	err := p.Do(ctx, 0, func(ctx context.Context) error {
		res, err := call(ctx, p, network.GetResponseBody, network.GetResponseBodyParams{RequestID: network.RequestID(requestID)})
		if err != nil {
			return WrapError(CodeNotFound, err, "response body for %q is not available", requestID)
		}
		out = &ResponseBody{RequestID: requestID, Base64: res.Base64encoded, Size: len(res.Body)}
		if res.Base64encoded {
			out.Body = base64.StdEncoding.EncodeToString(res.Body)
		} else {
			out.Body = string(res.Body)
		}
		if entry, ok := p.NetworkEntry(requestID); ok {
			out.URL, out.MimeType = entry.URL, entry.MimeType
		}
		if max := p.engine.lim().MaxResponseBodyBytes; max > 0 && int64(len(out.Body)) > max {
			out.Body = out.Body[:max]
			out.Truncated = true
		}
		return nil
	})
	return out, err
}

// HAR is a minimal HTTP Archive 1.2 document.
type HAR struct {
	Log HARLog `json:"log" doc:"The archive: the version of the format, who made it, the page and every request that the page made."`
}

// HARLog is the log section of a HAR document.
type HARLog struct {
	Version string     `json:"version" doc:"Version of the HAR format. Always 1.2."`
	Creator HARCreator `json:"creator" doc:"The application that made the archive."`
	Pages   []HARPage  `json:"pages" doc:"The pages of the archive. There is one, the page that made the requests."`
	Entries []HAREntry `json:"entries" doc:"One entry for each request that the page made, in the order that they were recorded."`
}

// HARCreator identifies the producer.
type HARCreator struct {
	Name    string `json:"name" doc:"Name of the application that made the archive: Surfmonkey."`
	Version string `json:"version" doc:"Version of Surfmonkey that made the archive."`
}

// HARPage is a page record.
type HARPage struct {
	StartedDateTime string             `json:"startedDateTime" doc:"When the page started loading, in UTC (RFC 3339): the start of its first request, or the time that the page was created when it made none."`
	ID              string             `json:"id" doc:"Identifier of the page within the archive, which the entries name in pageref. Always page_1."`
	Title           string             `json:"title" doc:"Title of the page, or its URL when it has none."`
	PageTimings     map[string]float64 `json:"pageTimings" doc:"Milliseconds from the start of the page to the DOMContentLoaded event (onContentLoad) and to the load event (onLoad). Surfmonkey does not measure them and writes -1, the value of the format for not available."`
}

// HAREntry is one request/response pair.
type HAREntry struct {
	PageRef         string             `json:"pageref" doc:"Identifier of the page that made the request: the id of the page of log.pages."`
	StartedDateTime string             `json:"startedDateTime" doc:"When the request started, in UTC (RFC 3339)."`
	Time            float64            `json:"time" doc:"How long the request took, in milliseconds."`
	Request         HARRequest         `json:"request" doc:"The request that the page made."`
	Response        HARResponse        `json:"response" doc:"The response that came back. A request that failed before one came has status 0 and its reason in _error."`
	Cache           map[string]any     `json:"cache" doc:"What is known about the cache of the browser for this request: afterRequest with a hitCount of 1 when the response came from the cache, nothing otherwise."`
	Timings         map[string]float64 `json:"timings" doc:"Where the time went, in milliseconds. Surfmonkey reports the whole duration as wait, send and receive as 0 and -1 (not available) for blocked, dns, connect and ssl; _timing has what the browser measured."`
	ServerIPAddress string             `json:"serverIPAddress,omitempty" doc:"IP address of the server that answered, as the browser reports it."`
	Comment         string             `json:"comment,omitempty" doc:"A comment on the entry. Surfmonkey does not write one."`
	ResourceType    string             `json:"_resourceType,omitempty" doc:"Type of the resource as DevTools names it (Document, Script, XHR and so on), and websocket for a WebSocket connection. An extension of Chrome DevTools to the format."`
	Raw             json.RawMessage    `json:"_timing,omitempty" doc:"The resource timing that the browser measured for the request (the Network.ResourceTiming object of the DevTools protocol), when it reported one. An extension of Chrome DevTools to the format."`
	// WebSocketMessages holds the frames of a WebSocket connection in the
	// format Chrome DevTools exports (_webSocketMessages).
	WebSocketMessages []HARWebSocketMessage `json:"_webSocketMessages,omitempty" doc:"The frames of a WebSocket connection, in the format that Chrome DevTools exports."`
}

// HARRequest is the request half of an entry.
type HARRequest struct {
	Method      string      `json:"method" doc:"HTTP method of the request."`
	URL         string      `json:"url" doc:"Absolute URL of the request."`
	HTTPVersion string      `json:"httpVersion" doc:"Protocol of the request as the browser reports it, such as h2; HTTP/1.1 when it does not."`
	Cookies     []any       `json:"cookies" doc:"Cookies sent with the request. Surfmonkey leaves the list empty; the Cookie header is in headers."`
	Headers     []HARHeader `json:"headers" doc:"Headers of the request."`
	QueryString []HARHeader `json:"queryString" doc:"The parameters of the query string of the URL, in order and as written in it, not decoded."`
	PostData    *HARPost    `json:"postData,omitempty" doc:"The body of the request, when it has one."`
	HeadersSize int         `json:"headersSize" doc:"Size of the headers in bytes. Always -1: the browser does not report it."`
	BodySize    int         `json:"bodySize" doc:"Size of the body of the request in bytes; 0 when it has none."`
}

// HARResponse is the response half of an entry.
type HARResponse struct {
	Status      int         `json:"status" doc:"HTTP status of the response; 0 when the request failed before one came."`
	StatusText  string      `json:"statusText" doc:"Reason phrase that came with the status."`
	HTTPVersion string      `json:"httpVersion" doc:"Protocol of the response as the browser reports it, such as h2; HTTP/1.1 when it does not."`
	Cookies     []any       `json:"cookies" doc:"Cookies that the response sets. Surfmonkey leaves the list empty; the Set-Cookie headers are in headers."`
	Headers     []HARHeader `json:"headers" doc:"Headers of the response."`
	Content     HARContent  `json:"content" doc:"The body of the response."`
	RedirectURL string      `json:"redirectURL" doc:"Where the response sends the browser: the Location header of a redirect, empty otherwise."`
	HeadersSize int         `json:"headersSize" doc:"Size of the headers in bytes. Always -1: the browser does not report it."`
	BodySize    int64       `json:"bodySize" doc:"Bytes of the body that came over the network, compressed when it was."`
	Error       string      `json:"_error,omitempty" doc:"Why the request failed, as the browser says it; empty when it did not. An extension of Chrome DevTools to the format."`
}

// HARHeader is a name/value pair.
type HARHeader struct {
	Name  string `json:"name" doc:"Name of the header or of the parameter."`
	Value string `json:"value" doc:"Value of the header or of the parameter."`
}

// HARPost is request body data.
type HARPost struct {
	MimeType string `json:"mimeType" doc:"Media type of the body: the Content-Type header of the request."`
	Text     string `json:"text" doc:"The body of the request, as text."`
}

// HARContent describes the response body.
type HARContent struct {
	Size     int64  `json:"size" doc:"Size of the body in bytes: the body itself when it was fetched (includeBodies), the bytes that came over the network when it was not."`
	MimeType string `json:"mimeType" doc:"Media type of the body, as the browser reports it."`
	Text     string `json:"text,omitempty" doc:"The body, when bodies were asked for and this one could be fetched. See encoding."`
	Encoding string `json:"encoding,omitempty" doc:"base64 when text is the body encoded as base64, which is how a binary body is written; absent when it is text as is."`
}

// ExportHAR builds a HAR document from the buffered network entries.
func (p *Page) ExportHAR(ctx context.Context, includeBodies bool, version string) (*HAR, error) {
	entries := p.Network(NetworkFilter{})
	p.evMu.Lock()
	title, url := p.title, p.url
	p.evMu.Unlock()
	har := &HAR{Log: HARLog{Version: "1.2", Creator: HARCreator{Name: "Surfmonkey", Version: version}, Entries: []HAREntry{}}}
	start := p.CreatedAt
	if len(entries) > 0 {
		start = entries[0].StartedAt
	}
	har.Log.Pages = []HARPage{{StartedDateTime: start.UTC().Format(time.RFC3339Nano), ID: "page_1", Title: firstNonEmpty(title, url), PageTimings: map[string]float64{"onContentLoad": -1, "onLoad": -1}}}
	bodies := map[string]*ResponseBody{}
	if includeBodies {
		for _, e := range entries {
			if e.Status == 0 || e.Failed {
				continue
			}
			if b, err := p.GetResponseBody(ctx, e.RequestID); err == nil {
				bodies[e.RequestID] = b
			}
		}
	}
	for _, e := range entries {
		var frames []WebSocketFrame
		if e.ResourceType == "WebSocket" {
			if ws, ok := p.WebSocket(e.RequestID, WebSocketFilter{}); ok {
				frames = ws.Frames
			}
		}
		har.Log.Entries = append(har.Log.Entries, harEntryFor(e, bodies[e.RequestID], frames))
	}
	return har, nil
}

// harEntryFor converts one captured request into a HAR entry. body is the response body when it was
// fetched and frames are the messages of a WebSocket connection. Everything in e came from the page and
// from the servers it talked to, so nothing about it is assumed.
func harEntryFor(e NetworkEntry, body *ResponseBody, frames []WebSocketFrame) HAREntry {
	ms := harMillis(e.DurationMs)
	req := HARRequest{Method: e.Method, URL: e.URL, HTTPVersion: firstNonEmpty(e.Protocol, "HTTP/1.1"), Cookies: []any{}, Headers: toHARHeaders(e.RequestHeaders), QueryString: queryPairs(e.URL), HeadersSize: -1, BodySize: len(e.PostData)}
	if e.PostData != "" {
		req.PostData = &HARPost{MimeType: firstNonEmpty(e.RequestHeaders["Content-Type"], e.RequestHeaders["content-type"]), Text: e.PostData}
	}
	resp := HARResponse{Status: e.Status, StatusText: e.StatusText, HTTPVersion: firstNonEmpty(e.Protocol, "HTTP/1.1"), Cookies: []any{}, Headers: toHARHeaders(e.ResponseHeaders), Content: HARContent{Size: e.EncodedDataLength, MimeType: e.MimeType}, RedirectURL: firstNonEmpty(e.ResponseHeaders["Location"], e.ResponseHeaders["location"]), HeadersSize: -1, BodySize: e.EncodedDataLength, Error: e.ErrorText}
	if body != nil {
		resp.Content.Text = body.Body
		resp.Content.Size = int64(body.Size)
		if body.Base64 {
			resp.Content.Encoding = "base64"
		}
	}
	entry := HAREntry{PageRef: "page_1", StartedDateTime: e.StartedAt.UTC().Format(time.RFC3339Nano), Time: ms, Request: req, Response: resp, Cache: map[string]any{}, Timings: map[string]float64{"blocked": -1, "dns": -1, "connect": -1, "ssl": -1, "send": 0, "wait": ms, "receive": 0}, ServerIPAddress: e.RemoteIP, ResourceType: e.ResourceType}
	if json.Valid(e.Timing) { // raw JSON that is not JSON would make the whole document unwritable
		entry.Raw = e.Timing
	}
	if e.FromCache {
		entry.Cache["afterRequest"] = map[string]any{"hitCount": 1}
	}
	if e.ResourceType == "WebSocket" {
		entry.ResourceType = "websocket"
		entry.WebSocketMessages = harWebSocketMessages(frames)
	}
	return entry
}

// harMillis is a duration for a HAR field. A document with a value that is not a number cannot be written
// as JSON, and a negative time is not one the format allows, so both count as no time at all.
func harMillis(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

func toHARHeaders(h map[string]string) []HARHeader {
	out := make([]HARHeader, 0, len(h))
	for k, v := range h {
		out = append(out, HARHeader{Name: k, Value: v})
	}
	return out
}

// queryPairs lists the parameters of a URL: what follows the first ? of the part before the #, since a ? in the
// fragment starts nothing.
func queryPairs(raw string) []HARHeader {
	out := []HARHeader{}
	raw, _, _ = strings.Cut(raw, "#")
	_, q, found := strings.Cut(raw, "?")
	if !found {
		return out
	}
	for _, part := range strings.Split(q, "&") {
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, "=", 2)
		h := HARHeader{Name: kv[0]}
		if len(kv) == 2 {
			h.Value = kv[1]
		}
		out = append(out, h)
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// setBlockedURLs blocks URL patterns (Chromium wildcard syntax). Callers hold
// the page lock.
func (p *Page) setBlockedURLs(ctx context.Context, patterns []string) error {
	var res json.RawMessage
	if err := p.target().Call(ctx, network.SetBlockedURLs.Method, map[string]any{"urls": patterns}, &res); err != nil {
		// Newer browsers may drop the legacy field; fall back to interception.
		rules := make([]InterceptRule, 0, len(patterns))
		for _, pat := range patterns {
			rules = append(rules, InterceptRule{Action: "block", URLPattern: pat})
		}
		if _, err2 := p.AddInterceptRules(ctx, rules); err2 != nil {
			return WrapError(CodeProtocol, err, "set blocked urls")
		}
	}
	return nil
}

// SetBlockedURLs replaces the blocked URL patterns of the page. The patterns of browser.blockedUrls and of the
// presets of the page stay.
func (p *Page) SetBlockedURLs(ctx context.Context, patterns []string) error {
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if patterns == nil {
			patterns = []string{}
		}
		all, err := p.blockedPatterns(patterns, p.Emulation().BlockPresets)
		if err != nil {
			return err
		}
		if err := p.setBlockedURLs(ctx, all); err != nil {
			return err
		}
		p.stateMu.Lock()
		p.emulation.BlockURLs = patterns
		p.stateMu.Unlock()
		return nil
	})
}
