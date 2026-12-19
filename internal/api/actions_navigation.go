package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// navigationSteps are the step types for loading a page, going through its history and waiting.
func navigationSteps() []*stepDef {
	return []*stepDef{
		{Name: "navigate", Description: "Load a URL or HTML.", Params: browser.NavigateOptions{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.NavigateOptions](raw)
			if err != nil {
				return nil, err
			}
			if err := s.prepareNavigation(ctx, &o); err != nil {
				return nil, err
			}
			targetFrom(ctx, o.URL)
			if o.Timeout == 0 {
				o.Timeout = browser.Millis(timeout.Milliseconds())
			}
			return p.Navigate(ctx, o)
		}},
		{Name: "reload", Description: "Reload the current document.", Params: ReloadParams{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[ReloadParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Reload(ctx, o.IgnoreCache, o.WaitUntil, timeout)
		}},
		{Name: "back", Description: "Go back in history.", Params: WaitUntilParams{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[WaitUntilParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Back(ctx, o.WaitUntil, timeout)
		}},
		{Name: "forward", Description: "Go forward in history.", Params: WaitUntilParams{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[WaitUntilParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Forward(ctx, o.WaitUntil, timeout)
		}},
		{Name: "waitForNavigation", Description: "Wait for the next navigation to finish.", Params: WaitUntilParams{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[WaitUntilParams](raw)
			if err != nil {
				return nil, err
			}
			return p.WaitForNavigation(ctx, o.WaitUntil, timeout)
		}},
		{Name: "wait", Description: "Wait for a condition.", Params: browser.WaitOptions{}, Returns: "WaitResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.WaitOptions](raw)
			if err != nil {
				return nil, err
			}
			if err := s.prepareWait(&o); err != nil {
				return nil, err
			}
			return p.WaitFor(ctx, o)
		}},
		{Name: "waitForPopup", Description: "Wait for a popup opened by this page and return its summary.", Params: WaitPopupParams{}, Returns: "PageInfoSummary", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[WaitPopupParams](raw)
			if err != nil {
				return nil, err
			}
			popup, err := p.WaitForPopup(ctx, o.After, o.Timeout.Duration())
			if err != nil {
				return nil, err
			}
			return popup.Summary(), nil
		}},
		{Name: "sleep", Description: "Pause for a fixed time.", Params: sleepParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[sleepParams](raw)
			if err != nil {
				return nil, err
			}
			if max := s.limits().MaxWaitTimeout.Std(); time.Duration(o.Ms)*time.Millisecond > max {
				return nil, BadRequest("sleep exceeds %d ms", max.Milliseconds())
			}
			select {
			case <-time.After(time.Duration(o.Ms) * time.Millisecond):
				return OKResult{OK: true}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}},
		{Name: "setContent", Description: "Replace the document HTML.", Params: SetContentParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[SetContentParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetDocumentContent(ctx, o.HTML)
		}},
	}
}
