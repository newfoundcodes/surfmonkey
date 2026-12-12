package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// inputSteps are the step types for clicking, typing, scrolling, dragging and the keyboard and the mouse.
func inputSteps() []*stepDef {
	return []*stepDef{
		{Name: "click", Description: "Click an element or point.", Params: browser.ClickOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ClickOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Click(ctx, o)
		}},
		{Name: "dblclick", Description: "Double click an element or point.", Params: browser.ClickOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ClickOptions](raw)
			if err != nil {
				return nil, err
			}
			o.ClickCount = 2
			return p.Click(ctx, o)
		}},
		{Name: "type", Description: "Type text with key events.", Params: browser.TypeOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.TypeOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Type(ctx, o)
		}},
		{Name: "fill", Description: "Set a form control value directly.", Params: browser.FillOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.FillOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Fill(ctx, o)
		}},
		{Name: "press", Description: "Press a key or shortcut.", Params: browser.PressOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.PressOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Press(ctx, o)
		}},
		{Name: "hover", Description: "Move the mouse over an element or point.", Params: hoverParams{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[hoverParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Hover(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.X, o.Y)
		}},
		{Name: "focus", Description: "Focus an element.", Params: selectorParams{}, Returns: "ActionResult", run: selectorStep(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (any, error) {
			return p.Focus(ctx, sel)
		})},
		{Name: "blur", Description: "Remove focus from an element.", Params: selectorParams{}, Returns: "ActionResult", run: selectorStep(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (any, error) {
			return p.Blur(ctx, sel)
		})},
		{Name: "clear", Description: "Clear an input.", Params: selectorParams{}, Returns: "ActionResult", run: selectorStep(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (any, error) {
			return p.Clear(ctx, sel)
		})},
		{Name: "scrollIntoView", Description: "Scroll an element into view.", Params: selectorParams{}, Returns: "ActionResult", run: selectorStep(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (any, error) {
			return p.ScrollIntoView(ctx, sel)
		})},
		{Name: "submit", Description: "Submit the form containing an element.", Params: submitParams{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[submitParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Submit(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.WaitForNavigation, o.WaitUntil)
		}},
		{Name: "select", Description: "Choose options of a select element.", Params: browser.SelectOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.SelectOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Select(ctx, o)
		}},
		{Name: "check", Description: "Check a checkbox or radio.", Params: checkParams{}, Returns: "ActionResult", run: selectorStep(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (any, error) {
			return p.SetChecked(ctx, sel, true)
		})},
		{Name: "uncheck", Description: "Uncheck a checkbox.", Params: checkParams{}, Returns: "ActionResult", run: selectorStep(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (any, error) {
			return p.SetChecked(ctx, sel, false)
		})},
		{Name: "scroll", Description: "Scroll the page or an element.", Params: browser.ScrollOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ScrollOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Scroll(ctx, o)
		}},
		{Name: "scrollToBottom", Description: "Scroll through the whole page to trigger lazy loading.", Params: scrollBottomParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[scrollBottomParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.ScrollToBottom(ctx, o.DelayMs)
		}},
		{Name: "upload", Description: "Set files on a file input.", Params: browser.UploadOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.UploadOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Upload(ctx, o)
		}},
		{Name: "drag", Description: "Drag and drop.", Params: browser.DragOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.DragOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Drag(ctx, o)
		}},
		{Name: "tap", Description: "Touch tap.", Params: browser.TapOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.TapOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Tap(ctx, o)
		}},
		{Name: "mouse", Description: "Dispatch a raw mouse event.", Params: browser.MouseOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.MouseOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Mouse(ctx, o)
		}},
		{Name: "keyboard", Description: "Dispatch a raw keyboard event.", Params: browser.KeyboardOptions{}, Returns: "ActionResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.KeyboardOptions](raw)
			if err != nil {
				return nil, err
			}
			return p.Keyboard(ctx, o)
		}},
	}
}
