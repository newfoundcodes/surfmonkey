package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// scriptingSteps are the step types for scripts, assertions, dialogs, raw DevTools commands and diagnostics.
func scriptingSteps() []*stepDef {
	return []*stepDef{
		{Name: "evaluate", Description: "Run JavaScript and return the result.", Params: browser.EvaluateOptions{}, Returns: "EvaluateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.EvaluateOptions](raw)
			if err != nil {
				return nil, err
			}
			if err := s.prepareEvaluate(&o); err != nil {
				return nil, err
			}
			return p.Evaluate(ctx, o)
		}},
		{Name: "assert", Description: "Fail unless an expression is truthy.", Params: assertParams{}, Returns: "EvaluateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			if s.cfg.Security.DisableEvaluate {
				return nil, Errorf(501, "evaluate_disabled", "client supplied JavaScript is disabled on this server")
			}
			o, err := decodeStep[assertParams](raw)
			if err != nil {
				return nil, err
			}
			res, err := p.Evaluate(ctx, browser.EvaluateOptions{Expression: "!!(" + o.Expression + ")"})
			if err != nil {
				return nil, err
			}
			if string(res.Result) != "true" {
				msg := o.Message
				if msg == "" {
					msg = "assertion failed: " + o.Expression
				}
				return res, Errorf(422, "assertion_failed", "%s", msg)
			}
			return res, nil
		}},
		{Name: "performance", Description: "Collect performance metrics.", Returns: "PerformanceMetrics", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Performance(ctx)
		}},
		{Name: "accessibility", Description: "Return the accessibility tree.", Params: AccessibilityParams{}, Returns: "array", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[AccessibilityParams](raw)
			if err != nil {
				return nil, err
			}
			return p.AccessibilityTree(ctx, o.Depth, o.InterestingOnly, o.Nested)
		}},
		{Name: "initScript", Description: "Register a script for every new document.", Params: InitScriptParams{}, Returns: "object with id", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[InitScriptParams](raw)
			if err != nil {
				return nil, err
			}
			if o.ScriptID != "" {
				if o.Source != "" {
					return nil, BadRequest("source and scriptId are mutually exclusive")
				}
				if o.Source, err = s.registeredScript(o.ScriptID); err != nil {
					return nil, err
				}
			} else if s.cfg.Security.DisableEvaluate {
				return nil, errEvaluateDisabled
			}
			if o.Source == "" {
				return nil, BadRequest("source or scriptId is required")
			}
			var id string
			err = p.Do(ctx, 0, func(ctx context.Context) error {
				var e error
				id, e = p.AddInitScript(ctx, "", o.Source)
				return e
			})
			return map[string]string{"id": id}, err
		}},
		{Name: "dialogs", Description: "Set the dialog policy.", Params: browser.DialogPolicy{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.DialogPolicy](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetDialogPolicy(o)
		}},
		{Name: "cdp", Description: "Send a raw DevTools protocol command.", Params: browser.RawCommand{}, Returns: "RawResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			if s.cfg.Security.DisableRawCDP {
				return nil, Errorf(501, "cdp_disabled", "raw protocol access is disabled on this server")
			}
			if id := identityFrom(ctx); id != nil && !id.Has(keys.ScopeCDP) {
				return nil, Errorf(403, "insufficient_scope", "this key may not send raw DevTools commands").WithDetails(map[string]any{"required": keys.ScopeCDP, "granted": id.Scopes})
			}
			o, err := decodeStep[rawParams](raw)
			if err != nil {
				return nil, err
			}
			return p.RawCall(ctx, o)
		}},
	}
}
