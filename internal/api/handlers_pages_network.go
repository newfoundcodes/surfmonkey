package api

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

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

// WebSocketListResponse lists WebSocket connections.
type WebSocketListResponse struct {
	WebSockets []browser.WebSocketEntry `json:"webSockets" doc:"Connections, oldest first."`
	Count      int                      `json:"count" doc:"Number of connections returned."`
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

// registerPageNetworkRoutes registers the routes of a page for the request log, WebSockets, interception, caches and service workers.
func (s *Server) registerPageNetworkRoutes(r *Router) {
	net := []string{"Network"}
	P := pagePath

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
}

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

func (s *Server) handleClearCache(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ClearCache(ctx)
	})
}
