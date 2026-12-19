package api

import (
	"context"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// The checks that a request goes through before anything is made for it, and the one place each of them is
// written. A page is loaded and presented in several ways (a one-shot request, a new session with a first URL,
// a new page, the navigate route, the navigate step, the emulation routes and steps), and each of them calls
// these, so that the same input is refused in the same way, with the same code, wherever it arrives, and before
// a session or a tab exists for it.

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

// prepareNavigation checks what a request says about loading a page: the JavaScript that it carries (a
// waitForFunction), the options against the limits, and the URL, and the base URL of html, against the URL
// policy. The engine checks again when it navigates, and adds the allowed hosts of the tenant; what is checked
// here is what can be known without a browser, so that a request that cannot succeed does not cost one.
func (s *Server) prepareNavigation(ctx context.Context, o *browser.NavigateOptions) error {
	if err := s.checkClientJS(o.WaitForFunction != ""); err != nil {
		return err
	}
	if err := browser.ValidateNavigateOptions(s.limits(), o); err != nil {
		return err
	}
	if o.URL != "" {
		if err := s.policy.Check(ctx, o.URL); err != nil {
			return err
		}
	}
	if o.HTML != "" && o.BaseURL != "" {
		if err := s.policy.Check(ctx, o.BaseURL); err != nil {
			return err
		}
	}
	return nil
}
