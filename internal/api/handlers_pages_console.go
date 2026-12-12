package api

import (
	"strconv"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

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

// registerPageConsoleRoutes registers the routes of a page for the console and dialogs.
func (s *Server) registerPageConsoleRoutes(r *Router) {
	cd := []string{"Console & Dialogs"}
	P := pagePath

	r.Handle("GET", P+"/console", s.handlePageConsole, openapi.Op{ID: "getConsole", Summary: "Get console messages", Description: "Buffered console messages. Without a cursor the newest `limit` entries are returned; with `after` or `cursor` the next `limit` entries follow in order and `nextCursor` continues the walk.", Tags: cd, Params: []openapi.Param{{Name: "after", Type: "integer", Description: "Only entries with a sequence number greater than this."}, {Name: "cursor", Description: "Cursor from the previous page."}, {Name: "limit", Type: "integer", Description: "Maximum entries."}, {Name: "type", Description: "Comma separated message types (log, error, warning, exception, ...)."}, {Name: "q", Description: "Substring the message text must contain."}, {Name: "since", Description: "Only messages at or after this RFC 3339 time."}, {Name: "until", Description: "Only messages before this RFC 3339 time."}}, Responses: []openapi.Resp{{Status: 200, Description: "Messages.", Body: ConsoleLogResponse{}}}})
	r.Handle("DELETE", P+"/console", s.handleClearConsole, openapi.Op{ID: "clearConsole", Summary: "Clear console messages", Tags: cd, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: CountResult{}}}})
	r.Handle("GET", P+"/dialogs", s.handleDialogs, openapi.Op{ID: "getDialogs", Summary: "Get recorded dialogs", Tags: cd, Responses: []openapi.Resp{{Status: 200, Description: "Dialogs and policy.", Body: DialogsResponse{}}}})
	r.Handle("DELETE", P+"/dialogs", s.handleClearDialogs, openapi.Op{ID: "clearDialogs", Summary: "Clear recorded dialogs", Tags: cd, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: CountResult{}}}})
	r.Handle("PUT", P+"/dialogs/policy", s.handleDialogPolicy, openapi.Op{ID: "setDialogPolicy", Summary: "Set the dialog policy", Description: "Dialogs are handled automatically so pages never block: accept (with optional prompt text) or dismiss.", Tags: cd, Request: browser.DialogPolicy{}, Responses: []openapi.Resp{{Status: 200, Description: "Policy.", Body: browser.DialogPolicy{}}}})
}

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
