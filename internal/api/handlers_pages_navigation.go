package api

import (
	"context"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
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

// registerPageNavigationRoutes registers the routes of a page for loading, history and waiting.
func (s *Server) registerPageNavigationRoutes(r *Router) {
	nav := []string{"Navigation"}
	P := pagePath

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
}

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
