package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// SessionCreatedResponse is returned when a session is created.
type SessionCreatedResponse struct {
	Session    browser.SessionInfo      `json:"session" doc:"The new session."`
	Page       *browser.PageInfoSummary `json:"page,omitempty" doc:"First page when openPage or url was set."`
	Navigation *browser.NavigateResult  `json:"navigation,omitempty" doc:"Navigation result when url was set."`
}

// SessionListResponse lists sessions.
type SessionListResponse struct {
	Sessions []browser.SessionInfo `json:"sessions" doc:"Sessions, oldest first."`
	Count    int                   `json:"count" doc:"Number of sessions in this page."`
	Total    int                   `json:"total" doc:"Sessions matching the filters."`
	Max      int                   `json:"max" doc:"Configured maximum."`
	Page
}

// SessionUpdateRequest changes session settings.
type SessionUpdateRequest struct {
	Name     *string           `json:"name,omitempty" doc:"New label."`
	TTL      *browser.Millis   `json:"ttl,omitempty" doc:"New idle TTL in milliseconds."`
	Metadata map[string]string `json:"metadata,omitempty" doc:"Replace client metadata."`
}

// SessionCookiesRequest sets cookies.
// CookieList lists cookies.
type CookieList struct {
	Cookies []browser.Cookie `json:"cookies" doc:"Cookies."`
	Count   int              `json:"count" doc:"Number of cookies."`
}

// PageCreatedResponse is returned when a page is created.
type PageCreatedResponse struct {
	Page       browser.PageInfoSummary `json:"page" doc:"The new page."`
	Navigation *browser.NavigateResult `json:"navigation,omitempty" doc:"Navigation result when url was set."`
}

// PageListResponse lists pages.
type PageListResponse struct {
	Pages []browser.PageInfoSummary `json:"pages" doc:"Pages."`
	Count int                       `json:"count" doc:"Number of pages."`
	Max   int                       `json:"max" doc:"Configured maximum per session."`
}

const sessPath = "/api/v1/sessions/{sessionId}"
const pagePath = sessPath + "/pages/{pageId}"

func (s *Server) registerSessionRoutes(r *Router) {
	r.Handle("POST", "/api/v1/sessions", s.handleCreateSession, openapi.Op{ID: "createSession", Idempotent: true, Upstream: true, Summary: "Create a session", Description: "Creates an isolated browser context with its own cookies, storage and cache. Sessions expire after being idle for their TTL. Optionally opens a first page and navigates it.", Tags: []string{"Sessions"}, Request: browser.SessionOptions{}, RequestOptional: true, Heavy: true, RequestExample: map[string]any{"name": "checkout", "ttl": 600000, "openPage": true, "url": "https://example.com", "emulation": map[string]any{"device": "iPhone 14 Pro"}}, Responses: []openapi.Resp{{Status: 201, Description: "Session created.", Body: SessionCreatedResponse{}}}})
	r.Handle("GET", "/api/v1/sessions", s.handleListSessions, openapi.Op{ID: "listSessions", Summary: "List sessions", Description: "Sessions oldest first, with cursor pagination and filters. Follow nextCursor until hasMore is false.", Tags: []string{"Sessions"}, Params: []openapi.Param{{Name: "limit", Type: "integer", Description: "Page size (default 100, at most 1000)."}, {Name: "cursor", Description: "Cursor from the previous page."}, {Name: "q", Description: "Free text matched against id, name and metadata."}, {Name: "name", Description: "Substring of the session name."}, {Name: "metadata.<key>", Description: "Exact match on a metadata entry, e.g. metadata.tenant=acme."}, {Name: "createdAfter", Description: "Only sessions created after this RFC 3339 time."}, {Name: "createdBefore", Description: "Only sessions created before this RFC 3339 time."}}, Responses: []openapi.Resp{{Status: 200, Description: "Sessions.", Body: SessionListResponse{}}}})
	r.Handle("GET", sessPath, s.handleGetSession, openapi.Op{ID: "getSession", Summary: "Get a session", Description: "Also refreshes the idle timer.", Tags: []string{"Sessions"}, Responses: []openapi.Resp{{Status: 200, Description: "Session.", Body: browser.SessionInfo{}}}})
	r.Handle("PATCH", sessPath, s.handleUpdateSession, openapi.Op{ID: "updateSession", Summary: "Update a session", Description: "Change the label, idle TTL or metadata.", Tags: []string{"Sessions"}, Request: SessionUpdateRequest{}, Responses: []openapi.Resp{{Status: 200, Description: "Updated session.", Body: browser.SessionInfo{}}}})
	r.Handle("DELETE", sessPath, s.handleDeleteSession, openapi.Op{ID: "deleteSession", Summary: "Close a session", Description: "Closes every page and disposes the browser context, cookies and storage.", Tags: []string{"Sessions"}, Responses: []openapi.Resp{{Status: 200, Description: "Closed.", Body: DeleteResult{}}}})
	r.Handle("POST", sessPath+"/touch", s.handleTouchSession, openapi.Op{ID: "touchSession", Summary: "Keep a session alive", Description: "Resets the idle timer without doing anything else.", Tags: []string{"Sessions"}, Responses: []openapi.Resp{{Status: 200, Description: "Session.", Body: browser.SessionInfo{}}}})
	r.Handle("GET", sessPath+"/cookies", s.handleSessionCookies, openapi.Op{ID: "getSessionCookies", Browser: true, Summary: "Get session cookies", Description: "Every cookie stored in the session's browser context.", Tags: []string{"Sessions"}, Responses: []openapi.Resp{{Status: 200, Description: "Cookies.", Body: CookieList{}}}})
	r.Handle("PUT", sessPath+"/cookies", s.handleSetSessionCookies, openapi.Op{ID: "setSessionCookies", Browser: true, Summary: "Set session cookies", Description: "Stores cookies given in the native shape, as a Netscape cookies.txt export, as the JSON array written by browser cookie extensions or Playwright, or as a Cookie header value for a URL. Formats can be combined in one request.", Tags: []string{"Sessions"}, Request: SessionCookiesRequest{}, RequestExample: map[string]any{"netscape": "# Netscape HTTP Cookie File\n.example.com\tTRUE\t/\tTRUE\t1893456000\tsession\tabc123"}, Responses: []openapi.Resp{{Status: 200, Description: "Cookies after the update.", Body: CookieList{}}}})
	r.Handle("GET", sessPath+"/storage-state", s.handleGetStorageState, openapi.Op{ID: "getStorageState", Browser: true, Summary: "Export cookies and web storage", Description: "Returns the session's cookies and the localStorage of every origin its pages visited (plus any listed in `origins`) in the format Playwright uses for storageState files, so a logged-in state can be saved and restored with PUT or at session creation.", Tags: []string{"Sessions"}, Params: []openapi.Param{{Name: "origins", Description: "Additional origin to export (repeatable)."}, {Name: "includeSessionStorage", Type: "boolean", Description: "Also export sessionStorage of the open pages."}}, Responses: []openapi.Resp{{Status: 200, Description: "Storage state.", Body: browser.StorageState{}}}})
	r.Handle("PUT", sessPath+"/storage-state", s.handleSetStorageState, openapi.Op{ID: "setStorageState", Browser: true, Summary: "Import cookies and web storage", Description: "Writes cookies and per-origin localStorage into the session. Items are merged unless `replace=true`, which clears the cookies and each listed origin's localStorage first.", Tags: []string{"Sessions"}, Request: browser.StorageState{}, Heavy: true, Params: []openapi.Param{{Name: "replace", Type: "boolean", Description: "Clear existing cookies and the listed origins' localStorage first."}}, Responses: []openapi.Resp{{Status: 200, Description: "Import summary.", Body: StorageStateImportResult{}}}})
	r.Handle("DELETE", sessPath+"/cookies", s.handleClearSessionCookies, openapi.Op{ID: "clearSessionCookies", Browser: true, Summary: "Clear session cookies", Tags: []string{"Sessions"}, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: OKResult{}}}})
	if !s.cfg.Security.DisableRawCDP {
		r.Handle("POST", sessPath+"/cdp", s.handleSessionCDP, openapi.Op{ID: "sessionCdp", Summary: "Send a browser-level DevTools command", Description: "Executes a Chrome DevTools Protocol command on the browser target hosting the session (Browser.*, Target.*, Storage.* domains). Destructive methods are refused.", Tags: []string{"Scripting"}, Request: browser.RawCommand{}, Responses: []openapi.Resp{{Status: 200, Description: "Protocol result.", Body: browser.RawResult{}}, {Status: 409, Description: "The browser process hosting the session has exited.", Body: Problem{}}}})
	}

	r.Handle("POST", sessPath+"/pages", s.handleCreatePage, openapi.Op{ID: "createPage", Idempotent: true, Summary: "Open a page", Description: "Opens a tab in the session, applies emulation and optionally navigates.", Tags: []string{"Pages"}, Request: browser.PageOptions{}, RequestOptional: true, Heavy: true, Upstream: true, RequestExample: map[string]any{"url": "https://example.com", "emulation": map[string]any{"viewport": map[string]any{"width": 1440, "height": 900}}}, Responses: []openapi.Resp{{Status: 201, Description: "Page created.", Body: PageCreatedResponse{}}}})
	r.Handle("GET", sessPath+"/pages", s.handleListPages, openapi.Op{ID: "listPages", Summary: "List pages", Tags: []string{"Pages"}, Responses: []openapi.Resp{{Status: 200, Description: "Pages.", Body: PageListResponse{}}}})
	r.Handle("GET", pagePath, s.handleGetPage, openapi.Op{ID: "getPage", Summary: "Get a page", Tags: []string{"Pages"}, Responses: []openapi.Resp{{Status: 200, Description: "Page.", Body: browser.PageInfoSummary{}}}})
	r.Handle("DELETE", pagePath, s.handleDeletePage, openapi.Op{ID: "deletePage", Summary: "Close a page", Tags: []string{"Pages"}, Responses: []openapi.Resp{{Status: 200, Description: "Closed.", Body: DeleteResult{}}}})
	r.Handle("GET", pagePath+"/popups", s.handleListPopups, openapi.Op{ID: "listPopups", Summary: "List popups opened by a page", Description: "Pages opened by this page through window.open, target=_blank links or form targets. Popups are adopted into the session automatically and show openerId in their summary.", Tags: []string{"Pages"}, Responses: []openapi.Resp{{Status: 200, Description: "Popups.", Body: PopupListResponse{}}}})
	r.Handle("POST", pagePath+"/popups/wait", s.handleWaitPopup, openapi.Op{ID: "waitForPopup", Summary: "Wait for a popup", Description: "Blocks until the page has opened more than `after` popups (default: any popup) and returns the newest one. Read `popupCount` from the page summary before clicking to wait for exactly the popup that click opens.", Tags: []string{"Pages"}, Request: WaitPopupRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "The popup page.", Body: browser.PageInfoSummary{}}, {Status: 504, Description: "No popup appeared in time.", Body: Problem{}}}})
	r.Handle("POST", pagePath+"/bring-to-front", s.handleBringToFront, openapi.Op{ID: "bringToFront", Summary: "Activate a page", Description: "Makes the tab the active one in its window (matters for visible browsers and some timers).", Tags: []string{"Pages"}, Responses: []openapi.Resp{{Status: 200, Description: "Activated.", Body: OKResult{}}}})
}

// session resolves the session of the request; tenants only see their own.
func (c *Ctx) session() (*browser.Session, error) {
	return c.scopedSession()
}

// page resolves the page of the request.
func (c *Ctx) page() (*browser.Page, error) {
	sess, err := c.session()
	if err != nil {
		return nil, err
	}
	return sess.Page(c.Param("pageId"))
}

func (s *Server) handleCreateSession(c *Ctx) error {
	if err := s.refuseIfDraining(c, "sessions"); err != nil {
		return err
	}
	var opts browser.SessionOptions
	if err := c.Bind(&opts, true); err != nil {
		return err
	}
	if err := s.prepareEmulation(opts.Emulation); err != nil {
		return err
	}
	if opts.URL != "" {
		if err := s.prepareNavigation(c.R.Context(), &browser.NavigateOptions{URL: opts.URL}); err != nil {
			return err
		}
	}
	if err := s.tenantSessionOptions(c, &opts); err != nil {
		return err
	}
	if opts.Proxy != "" {
		if err := s.policy.Check(c.R.Context(), opts.Proxy); err != nil && !s.policy.Config().AllowLocalhost {
			// Proxies commonly live on private networks; only reject malformed values.
			if _, ok := err.(interface{ Unwrap() error }); !ok {
				return err
			}
		}
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), s.cfg.Server.RequestTimeout.Std())
	defer cancel()
	sess, err := s.engine.Sessions.Create(ctx, opts, false)
	if err != nil {
		return err
	}
	if opts.StorageState != nil {
		if _, _, err := sess.SetStorageState(ctx, *opts.StorageState, false); err != nil {
			_ = s.engine.Sessions.Close(sess.ID, "storage state import failed")
			return err
		}
	}
	resp := SessionCreatedResponse{Session: sess.Info()}
	c.target(opts.URL)
	if opts.OpenPage || opts.URL != "" {
		pg, err := sess.NewPage(ctx, browser.PageOptions{})
		if err != nil {
			_ = s.engine.Sessions.Close(sess.ID, "page creation failed")
			return err
		}
		if opts.URL != "" {
			nav, err := pg.Navigate(ctx, browser.NavigateOptions{URL: opts.URL, Timeout: browser.Millis(s.cfg.Server.RequestTimeout.Std().Milliseconds())})
			if err != nil {
				_ = s.engine.Sessions.Close(sess.ID, "initial navigation failed")
				return err
			}
			resp.Navigation = nav
		}
		summary := pg.Summary()
		resp.Page = &summary
		resp.Session = sess.Info()
	}
	s.mOps.Inc("session.create")
	pageID := ""
	if resp.Page != nil {
		pageID = resp.Page.ID
	}
	c.auditIDs(sess.ID, pageID, "")
	c.W.Header().Set("Location", s.PublicURL()+"/api/v1/sessions/"+sess.ID)
	return c.Created(resp)
}

func (s *Server) handleListSessions(c *Ctx) error {
	limit, err := pageLimit(c, defaultPageLimit)
	if err != nil {
		return err
	}
	afterTime, afterID, hasCursor, err := timeCursor(c)
	if err != nil {
		return err
	}
	createdAfter, hasAfter, err := queryTime(c, "createdAfter")
	if err != nil {
		return err
	}
	createdBefore, hasBefore, err := queryTime(c, "createdBefore")
	if err != nil {
		return err
	}
	q := c.Query("q")
	name := c.Query("name")
	metaFilters := map[string]string{}
	for key, vals := range c.R.URL.Query() {
		if strings.HasPrefix(key, "metadata.") && len(vals) > 0 {
			metaFilters[strings.TrimPrefix(key, "metadata.")] = vals[0]
		}
	}
	var matched []browser.SessionInfo
	for _, sess := range s.engine.Sessions.List(false) {
		if !c.visibleSession(sess) {
			continue
		}
		info := sess.Info()
		if name != "" && !containsFold(name, info.Name) {
			continue
		}
		if q != "" {
			hay := []string{info.ID, info.Name}
			for k, v := range info.Metadata {
				hay = append(hay, k, v)
			}
			if !containsFold(q, hay...) {
				continue
			}
		}
		if hasAfter && !info.CreatedAt.After(createdAfter) {
			continue
		}
		if hasBefore && !info.CreatedAt.Before(createdBefore) {
			continue
		}
		skip := false
		for k, v := range metaFilters {
			if info.Metadata[k] != v {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		matched = append(matched, info)
	}
	total := len(matched)
	start := 0
	if hasCursor {
		for i, info := range matched {
			if info.CreatedAt.After(afterTime) || (info.CreatedAt.Equal(afterTime) && info.ID > afterID) {
				start = i
				break
			}
			start = i + 1
		}
	}
	page := matched[start:]
	resp := SessionListResponse{Max: s.cfg.Sessions.Max, Total: total}
	if len(page) > limit {
		page = page[:limit]
		last := page[len(page)-1]
		resp.NextCursor = makeTimeCursor(last.CreatedAt, last.ID)
		resp.HasMore = true
	}
	if page == nil {
		page = []browser.SessionInfo{}
	}
	resp.Sessions = page
	resp.Count = len(page)
	return c.OK(resp)
}

func (s *Server) handleGetSession(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	return c.OK(sess.Info())
}

func (s *Server) handleUpdateSession(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	var req SessionUpdateRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	if req.TTL != nil {
		if *req.TTL <= 0 {
			return BadRequest("ttl must be positive")
		}
		if d := req.TTL.Duration(); d > s.cfg.Sessions.MaxTTL.Std() {
			return BadRequest("ttl exceeds the maximum of %d ms", s.cfg.Sessions.MaxTTL.Std().Milliseconds())
		}
		sess.SetTTL(req.TTL.Duration())
	}
	if req.Name != nil {
		sess.Name = *req.Name
	}
	if req.Metadata != nil {
		sess.Options.Metadata = req.Metadata
	}
	return c.OK(sess.Info())
}

func (s *Server) handleDeleteSession(c *Ctx) error {
	id := c.Param("sessionId")
	if err := s.engine.Sessions.Close(id, "deleted by client"); err != nil {
		return err
	}
	s.mOps.Inc("session.close")
	return c.Deleted("session", id)
}

func (s *Server) handleTouchSession(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	sess.Touch()
	return c.OK(sess.Info())
}

// anyPage returns a page of the session for context-wide operations, opening
// a temporary one when the session has none.
func (s *Server) anyPage(ctx context.Context, sess *browser.Session) (*browser.Page, func(), error) {
	if pg, err := sess.FirstPage(); err == nil {
		return pg, func() {}, nil
	}
	pg, err := sess.NewPage(ctx, browser.PageOptions{RecordNetwork: ptrBool(false), RecordConsole: ptrBool(false)})
	if err != nil {
		return nil, nil, err
	}
	return pg, func() { _ = sess.ClosePage(pg.ID) }, nil
}

func ptrBool(b bool) *bool { return &b }

func (s *Server) handleSessionCookies(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	pg, done, err := s.anyPage(c.R.Context(), sess)
	if err != nil {
		return err
	}
	defer done()
	cookies, err := pg.Cookies(c.R.Context(), nil)
	if err != nil {
		return err
	}
	return c.OK(CookieList{Cookies: cookies, Count: len(cookies)})
}

// StorageStateImportResult summarises an import.
type StorageStateImportResult struct {
	OK      bool `json:"ok" doc:"Import completed."`
	Cookies int  `json:"cookies" doc:"Cookies written."`
	Items   int  `json:"items" doc:"Storage items written."`
}

func (s *Server) handleGetStorageState(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	includeSession, err := c.QueryBool("includeSessionStorage", false)
	if err != nil {
		return err
	}
	state, err := sess.StorageState(c.R.Context(), browser.StorageStateOptions{Origins: c.R.URL.Query()["origins"], IncludeSessionStorage: includeSession})
	if err != nil {
		return err
	}
	return c.OK(state)
}

func (s *Server) handleSetStorageState(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	var state browser.StorageState
	if err := c.Bind(&state, false); err != nil {
		return err
	}
	replace, err := c.QueryBool("replace", false)
	if err != nil {
		return err
	}
	cookies, items, err := sess.SetStorageState(c.R.Context(), state, replace)
	if err != nil {
		return err
	}
	return c.OK(StorageStateImportResult{OK: true, Cookies: cookies, Items: items})
}

func (s *Server) handleSetSessionCookies(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	var req SessionCookiesRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	toSet, err := req.cookies()
	if err != nil {
		return err
	}
	pg, done, err := s.anyPage(c.R.Context(), sess)
	if err != nil {
		return err
	}
	defer done()
	if err := pg.SetCookies(c.R.Context(), toSet); err != nil {
		return err
	}
	cookies, err := pg.Cookies(c.R.Context(), nil)
	if err != nil {
		return err
	}
	return c.OK(CookieList{Cookies: cookies, Count: len(cookies)})
}

func (s *Server) handleClearSessionCookies(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	pg, done, err := s.anyPage(c.R.Context(), sess)
	if err != nil {
		return err
	}
	defer done()
	if err := pg.ClearCookies(c.R.Context()); err != nil {
		return err
	}
	return c.OK(OKResult{OK: true})
}

func (s *Server) handleSessionCDP(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	var cmd browser.RawCommand
	if err := c.Bind(&cmd, false); err != nil {
		return err
	}
	res, err := sess.RawBrowserCall(c.R.Context(), cmd)
	if err != nil {
		return err
	}
	return c.OK(res)
}

func (s *Server) handleCreatePage(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	var opts browser.PageOptions
	if err := c.Bind(&opts, true); err != nil {
		return err
	}
	if err := s.prepareEmulation(opts.Emulation); err != nil {
		return err
	}
	nav, navigates := firstNavigation(&opts)
	if navigates {
		if err := s.prepareNavigation(c.R.Context(), &nav); err != nil {
			return err
		}
	}
	timeout, err := c.Timeout(0)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), timeout)
	defer cancel()
	pg, err := sess.NewPage(ctx, opts)
	if err != nil {
		return err
	}
	resp := PageCreatedResponse{}
	c.target(opts.URL)
	if navigates {
		if nav.Timeout == 0 {
			nav.Timeout = browser.Millis(timeout.Milliseconds())
		}
		res, err := pg.Navigate(ctx, nav)
		if err != nil {
			_ = sess.ClosePage(pg.ID)
			return err
		}
		resp.Navigation = res
	}
	resp.Page = pg.Summary()
	s.mOps.Inc("page.create")
	c.auditIDs(sess.ID, pg.ID, "")
	c.W.Header().Set("Location", s.PublicURL()+"/api/v1/sessions/"+sess.ID+"/pages/"+pg.ID)
	return c.Created(resp)
}

// firstNavigation is how a new page is to be loaded, from its url and its navigate options, and whether it is
// to be loaded at all.
func firstNavigation(opts *browser.PageOptions) (browser.NavigateOptions, bool) {
	if opts.URL == "" && opts.Navigate == nil {
		return browser.NavigateOptions{}, false
	}
	nav := browser.NavigateOptions{URL: opts.URL}
	if opts.Navigate != nil {
		nav = *opts.Navigate
		if nav.URL == "" {
			nav.URL = opts.URL
		}
	}
	return nav, true
}

func (s *Server) handleListPages(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	pages := sess.Pages()
	out := make([]browser.PageInfoSummary, 0, len(pages))
	for _, p := range pages {
		out = append(out, p.Summary())
	}
	return c.OK(PageListResponse{Pages: out, Count: len(out), Max: s.cfg.Sessions.MaxPagesPerSession})
}

func (s *Server) handleGetPage(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(pg.Summary())
}

// PopupListResponse lists pages opened by a page.
type PopupListResponse struct {
	Popups []browser.PageInfoSummary `json:"popups" doc:"Open popups, oldest first."`
	Count  int                       `json:"count" doc:"Number of open popups."`
	Total  int                       `json:"total" doc:"Popups opened so far, including closed ones (the cursor for waitForPopup)."`
}

// WaitPopupRequest waits for a popup.
type WaitPopupRequest struct {
	After   int            `json:"after,omitempty" doc:"Return once more than this many popups have been opened (use the page summary's popupCount from before the action)."`
	Timeout browser.Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds (default 30000)."`
}

func (s *Server) handleListPopups(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	popups := pg.Popups()
	out := make([]browser.PageInfoSummary, 0, len(popups))
	for _, p := range popups {
		out = append(out, p.Summary())
	}
	return c.OK(PopupListResponse{Popups: out, Count: len(out), Total: pg.PopupCount()})
}

func (s *Server) handleWaitPopup(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	var req WaitPopupRequest
	if err := c.Bind(&req, true); err != nil {
		return err
	}
	popup, err := pg.WaitForPopup(c.R.Context(), req.After, req.Timeout.Duration())
	if err != nil {
		return err
	}
	return c.OK(popup.Summary())
}

func (s *Server) handleDeletePage(c *Ctx) error {
	sess, err := c.session()
	if err != nil {
		return err
	}
	id := c.Param("pageId")
	if err := sess.ClosePage(id); err != nil {
		return err
	}
	s.mOps.Inc("page.close")
	return c.Deleted("page", id)
}

func (s *Server) handleBringToFront(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	if err := pg.BringToFront(c.R.Context()); err != nil {
		return err
	}
	return c.OK(OKResult{OK: true})
}

// pageOp runs fn against the page with a bounded context.
func (s *Server) pageOp(c *Ctx, timeout browser.Millis, fn func(ctx context.Context, pg *browser.Page) (any, error)) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	d, err := c.Timeout(timeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), d+2*time.Second)
	defer cancel()
	res, err := fn(ctx, pg)
	if err != nil {
		return err
	}
	if res == nil {
		return c.NoContent()
	}
	return c.OK(res)
}

// statusFor maps nil to 204 handling in pageOp callers that return OK results.
var _ = http.StatusOK
