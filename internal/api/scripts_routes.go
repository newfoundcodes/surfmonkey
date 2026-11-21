package api

import (
	"errors"
	"net/http"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/scripts"
)

// Pre-registered scripts (security.scripts.dir): vetted JavaScript clients
// run by id, which security.disableEvaluate does not touch. The helpers below
// resolve ids into sources at every place client JavaScript enters.

// ScriptListResponse lists the registered scripts without their sources.
type ScriptListResponse struct {
	Scripts []scripts.Script `json:"scripts" doc:"Registered scripts, sorted by id."`
	Dir     string           `json:"dir,omitempty" doc:"Directory they are read from (admins only)."`
}

// registeredScript returns the source of a registered script.
func (s *Server) registeredScript(id string) (string, error) {
	if !scripts.ValidID(id) {
		return "", BadRequest("scriptId %q is invalid", id)
	}
	if s.scripts == nil || s.scripts.Count() == 0 {
		return "", Errorf(http.StatusNotFound, "script_not_found", "no scripts are registered on this server (security.scripts.dir)")
	}
	sc, err := s.scripts.Get(id)
	if err != nil {
		if errors.Is(err, scripts.ErrNotFound) {
			return "", Errorf(http.StatusNotFound, "script_not_found", "no registered script %q; GET /api/v1/scripts lists them", id)
		}
		return "", err
	}
	return sc.Source(), nil
}

// prepareEvaluate resolves scriptId into the expression, or checks that
// client JavaScript is allowed.
func (s *Server) prepareEvaluate(o *browser.EvaluateOptions) error {
	if o.ScriptID != "" {
		if o.Expression != "" {
			return BadRequest("expression and scriptId are mutually exclusive")
		}
		src, err := s.registeredScript(o.ScriptID)
		if err != nil {
			return err
		}
		o.Expression = src
		return nil
	}
	return s.checkClientJS(true)
}

// prepareWait resolves scriptId of a wait into its function.
func (s *Server) prepareWait(o *browser.WaitOptions) error {
	if o.ScriptID != "" {
		if o.Function != "" {
			return BadRequest("function and scriptId are mutually exclusive")
		}
		src, err := s.registeredScript(o.ScriptID)
		if err != nil {
			return err
		}
		o.Function = src
		return nil
	}
	return s.checkClientJS(o.Function != "")
}

// prepareEmulation resolves injectScriptIds into injectScripts and checks
// client supplied ones.
func (s *Server) prepareEmulation(e *browser.EmulationOptions) error {
	if e == nil {
		return nil
	}
	if err := s.checkClientJS(len(e.InjectScripts) > 0); err != nil {
		return err
	}
	for _, id := range e.InjectScriptIDs {
		src, err := s.registeredScript(id)
		if err != nil {
			return err
		}
		e.InjectScripts = append(e.InjectScripts, src)
	}
	e.InjectScriptIDs = nil
	return nil
}

func (s *Server) registerScriptRoutes(r *Router) {
	r.Handle("GET", "/api/v1/scripts", s.handleListRegisteredScripts, openapi.Op{ID: "listScripts", Summary: "List registered scripts", Description: "Scripts pre-registered on the server under security.scripts.dir, runnable by id through scriptId (evaluate, waits, init scripts) and injectScriptIds (emulation) even when client JavaScript is disabled. Sources are not returned.", Tags: []string{"Automate"}, Responses: []openapi.Resp{{Status: 200, Description: "Registered scripts.", Body: ScriptListResponse{}}}})
}

func (s *Server) handleListRegisteredScripts(c *Ctx) error {
	resp := ScriptListResponse{Scripts: []scripts.Script{}}
	if s.scripts != nil {
		resp.Scripts = s.scripts.List()
		if c.Admin {
			resp.Dir = s.scripts.Dir()
		}
	}
	return c.OK(resp)
}
