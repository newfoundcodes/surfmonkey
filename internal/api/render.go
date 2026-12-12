package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/htmltemplate"
)

// RenderRequest is shared by every one-shot operation. It describes what to
// load and how the browser should present itself.
type RenderRequest struct {
	browser.NavigateOptions
	browser.EmulationOptions
	SessionID      string                `json:"sessionId,omitempty" doc:"Run inside an existing session (shares cookies and storage) instead of a throwaway context."`
	PageID         string                `json:"pageId,omitempty" doc:"Operate on an existing page of the session instead of opening a new one. The URL becomes optional."`
	Actions        []Step                `json:"actions,omitempty" doc:"Steps executed after the page loaded and before the operation (dismiss banners, log in, scroll, ...)."`
	DialogPolicy   *browser.DialogPolicy `json:"dialogPolicy,omitempty" doc:"How JavaScript dialogs are handled (default accept)."`
	KeepPage       bool                  `json:"keepPage,omitempty" doc:"When sessionId is set, keep the page open and return its id instead of closing it."`
	Proxy          string                `json:"proxy,omitempty" doc:"Proxy server for the throwaway context." example:"http://proxy.internal:3128"`
	TemplateData   json.RawMessage       `json:"templateData,omitempty" doc:"When set, html is a Go html/template rendered with this JSON as the data (dot). Output is contextually escaped; helpers include upper, lower, default, json, date, number, money, seq, dict, safeHTML and more." example:"{\"name\":\"Jane\",\"items\":[{\"sku\":\"A\",\"price\":12.5}]}"`
	TemplateStrict bool                  `json:"templateStrict,omitempty" doc:"Fail the request when the template references a missing key."`
}

// renderContext bundles what a one-shot operation needs.
type renderContext struct {
	ctx        context.Context
	page       *browser.Page
	session    *browser.Session
	navigation *browser.NavigateResult
	actions    []StepResult
	ephemeral  bool
	kept       bool
}

// withPage prepares a page according to req and runs fn on it. For ephemeral
// requests the session is disposed afterwards.
func (s *Server) withPage(c *Ctx, req *RenderRequest, fn func(rc *renderContext) error) error {
	if len(req.Actions) > s.limits().MaxActionsPerRequest {
		return BadRequest("at most %d actions are allowed", s.limits().MaxActionsPerRequest)
	}
	timeout, err := c.Timeout(req.Timeout)
	if err != nil {
		return err
	}
	if err := s.prepareEmulation(&req.EmulationOptions); err != nil {
		return err
	}
	if err := s.checkClientJS(req.WaitForFunction != ""); err != nil {
		return err
	}
	if len(req.TemplateData) > 0 && !bytes.Equal(bytes.TrimSpace(req.TemplateData), []byte("null")) {
		if req.HTML == "" {
			return BadRequest("templateData requires html")
		}
		rendered, err := htmltemplate.Render(req.HTML, req.TemplateData, htmltemplate.Options{Strict: req.TemplateStrict, MaxOutput: int(s.cfg.Server.MaxBodyBytes)})
		if err != nil {
			return BadRequest("%v", err)
		}
		req.HTML = rendered
	}
	s.applyTenantDefaults(c, req)
	needsNavigation := req.URL != "" || req.HTML != ""
	c.target(req.URL)
	if needsNavigation {
		if err := browser.ValidateNavigateOptions(s.limits(), &req.NavigateOptions); err != nil {
			return err
		}
		if req.URL != "" {
			if err := s.policy.Check(c.R.Context(), req.URL); err != nil {
				return err
			}
		}
		if req.HTML != "" && req.BaseURL != "" {
			if err := s.policy.Check(c.R.Context(), req.BaseURL); err != nil {
				return err
			}
		}
	} else if req.PageID == "" {
		return BadRequest("url or html is required")
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), timeout+5*time.Second)
	defer cancel()
	setupStart := time.Now()

	rc := &renderContext{ctx: ctx}
	if req.PageID != "" || req.SessionID != "" {
		if req.SessionID == "" {
			return BadRequest("sessionId is required when pageId is set")
		}
		sess, err := s.engine.Sessions.Get(req.SessionID)
		if err != nil {
			return err
		}
		if !c.visibleSession(sess) {
			return browser.NewError(browser.CodeNotFound, "session %q not found", req.SessionID)
		}
		rc.session = sess
		if req.PageID != "" {
			pg, err := sess.Page(req.PageID)
			if err != nil {
				return err
			}
			rc.page = pg
			rc.kept = true
		}
	} else {
		sopts := browser.SessionOptions{Proxy: req.Proxy, DialogPolicy: req.DialogPolicy, Owner: c.owner(), AllowedHosts: c.hostLists()}
		sess, err := s.engine.Sessions.Create(ctx, sopts, true)
		if err != nil {
			return err
		}
		rc.session = sess
		rc.ephemeral = true
		defer func() { _ = s.engine.Sessions.Close(sess.ID, "one-shot request finished") }()
	}
	if rc.page == nil {
		emu := req.EmulationOptions
		pg, err := rc.session.NewPage(ctx, browser.PageOptions{Emulation: &emu, DialogPolicy: req.DialogPolicy})
		if err != nil {
			return err
		}
		rc.page = pg
		if req.KeepPage && !rc.ephemeral {
			rc.kept = true
		} else {
			defer func() { _ = rc.session.ClosePage(pg.ID) }()
		}
	} else if !isZeroEmulation(req.EmulationOptions) {
		if err := rc.page.ApplyEmulation(ctx, req.EmulationOptions); err != nil {
			return err
		}
	}
	phase(ctx, "setup", setupStart)
	if req.URL != "" || req.HTML != "" {
		nav := req.NavigateOptions
		nav.Timeout = browser.Millis(timeout.Milliseconds())
		navStart := time.Now()
		res, err := rc.page.Navigate(ctx, nav)
		phase(ctx, "nav", navStart)
		if err != nil {
			return err
		}
		rc.navigation = res
		c.nav = res
	}
	if len(req.Actions) > 0 {
		stepsStart := time.Now()
		results, err := s.runSteps(ctx, rc.page, req.Actions, timeout)
		phase(ctx, "steps", stepsStart)
		rc.actions = results
		if err != nil {
			return err
		}
	}
	return fn(rc)
}

func isZeroEmulation(e browser.EmulationOptions) bool {
	b, _ := json.Marshal(e)
	return string(b) == "{}"
}

// OneShotMeta is attached to one-shot JSON responses.
type OneShotMeta struct {
	Navigation *browser.NavigateResult `json:"navigation,omitempty" doc:"Details of the navigation that was performed."`
	Actions    []StepResult            `json:"actions,omitempty" doc:"Results of the actions that ran before the operation."`
	SessionID  string                  `json:"sessionId,omitempty" doc:"Session used (when the request targeted a session)."`
	PageID     string                  `json:"pageId,omitempty" doc:"Page used (when the page was kept)."`
	DurationMs int64                   `json:"durationMs" doc:"Total processing time."`
}

func (rc *renderContext) meta(start time.Time) OneShotMeta {
	m := OneShotMeta{Navigation: rc.navigation, Actions: rc.actions, DurationMs: time.Since(start).Milliseconds()}
	if rc.kept && rc.session != nil && rc.page != nil {
		m.SessionID = rc.session.ID
		m.PageID = rc.page.ID
	}
	return m
}

// filenameFor derives a file name from a page URL.
func filenameFor(prefix string, rc *renderContext) string {
	if rc == nil || rc.page == nil {
		return prefix
	}
	u := rc.page.CurrentURL()
	host := ""
	if i := indexAfterScheme(u); i >= 0 {
		host = u[i:]
		for j, r := range host {
			if r == '/' || r == '?' || r == '#' || r == ':' {
				host = host[:j]
				break
			}
		}
	}
	if host == "" {
		return prefix
	}
	return fmt.Sprintf("%s-%s", prefix, host)
}

func indexAfterScheme(u string) int {
	for i := 0; i+2 < len(u); i++ {
		if u[i] == ':' && u[i+1] == '/' && u[i+2] == '/' {
			return i + 3
		}
	}
	return -1
}

// errEvaluateDisabled is returned for any request that would execute client
// supplied JavaScript while security.disableEvaluate is set.
var errEvaluateDisabled = Errorf(501, "evaluate_disabled", "client supplied JavaScript is disabled on this server")

// checkClientJS rejects requests that carry client supplied JavaScript when
// evaluation is disabled.
func (s *Server) checkClientJS(hasJS bool) error {
	if hasJS && s.cfg.Security.DisableEvaluate {
		return errEvaluateDisabled
	}
	return nil
}
