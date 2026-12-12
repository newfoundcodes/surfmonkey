package api

import (
	"context"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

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

// registerPageScriptingRoutes registers the routes of a page for evaluation, init scripts and raw DevTools commands.
func (s *Server) registerPageScriptingRoutes(r *Router) {
	scr := []string{"Scripting"}
	P := pagePath

	r.Handle("POST", P+"/evaluate", s.handlePageEvaluate, openapi.Op{ID: "pageEvaluate", Summary: "Evaluate JavaScript", Description: "Evaluates an expression, function (with args) or statements in the page, optionally in a frame or isolated world. Promises are awaited.", Tags: scr, Request: browser.EvaluateOptions{}, Heavy: true, RequestExample: map[string]any{"expression": "document.title"}, Responses: []openapi.Resp{{Status: 200, Description: "Result.", Body: browser.EvaluateResult{}}}})
	r.Handle("GET", P+"/scripts", s.handleListScripts, openapi.Op{ID: "listInitScripts", Summary: "List init scripts", Tags: scr, Responses: []openapi.Resp{{Status: 200, Description: "Scripts.", Body: InitScriptsResponse{}}}})
	r.Handle("POST", P+"/scripts", s.handleAddScript, openapi.Op{ID: "addInitScript", Summary: "Add an init script", Description: "The script runs in every new document before any page script, e.g. to patch browser APIs.", Tags: scr, Request: InitScriptRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 201, Description: "Registered.", Body: InitScriptResponse{}}}})
	r.Handle("DELETE", P+"/scripts/{scriptId}", s.handleRemoveScript, openapi.Op{ID: "removeInitScript", Summary: "Remove an init script", Tags: scr, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Removed.", Body: DeleteResult{}}}})
	if !s.cfg.Security.DisableRawCDP {
		r.Handle("POST", P+"/cdp", s.handlePageCDP, openapi.Op{ID: "pageCdp", Summary: "Send a raw DevTools command", Description: "Executes any Chrome DevTools Protocol command on the page target and returns the raw result. Methods that would break the server's bookkeeping are refused; see GET /api/v1/reference/cdp-denied.", Tags: scr, Request: browser.RawCommand{}, Heavy: true, RequestExample: map[string]any{"method": "Page.getLayoutMetrics"}, Responses: []openapi.Resp{{Status: 200, Description: "Protocol result.", Body: browser.RawResult{}}}})
	}
}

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
