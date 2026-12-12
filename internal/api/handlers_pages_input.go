package api

import (
	"context"
	"net/http"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// HoverRequest moves the mouse.
type HoverRequest struct {
	Selector string  `json:"selector,omitempty" doc:"Element to hover (CSS, text=, role=, … chained with >>)."`
	X        float64 `json:"x,omitempty" doc:"Viewport X when no selector."`
	Y        float64 `json:"y,omitempty" doc:"Viewport Y when no selector."`
	browser.FrameRef
}

// SelectorRequest targets one element.
type SelectorRequest struct {
	Selector string `json:"selector" doc:"Selector: CSS by default, or an engine prefix such as text=, role=, testid=, xpath= chained with >>." example:"#email"`
	browser.FrameRef
}

// Ref converts the request into an element reference.
func (r SelectorRequest) Ref() browser.ElementRef {
	return browser.ElementRef{Selector: r.Selector, FrameRef: r.FrameRef}
}

// SubmitRequest submits a form.
type SubmitRequest struct {
	Selector          string `json:"selector" doc:"Element inside the form."`
	WaitForNavigation bool   `json:"waitForNavigation,omitempty" doc:"Wait for the resulting navigation."`
	WaitUntil         string `json:"waitUntil,omitempty" doc:"Lifecycle event for waitForNavigation."`
	browser.FrameRef
}

// ActionsRequest runs steps on an existing page.
type ActionsRequest struct {
	Steps   []Step         `json:"steps" doc:"Steps to execute."`
	Timeout browser.Millis `json:"timeout,omitempty" doc:"Default timeout per step."`
}

// ActionsResponse reports step results.
type ActionsResponse struct {
	OK       bool         `json:"ok" doc:"Every required step succeeded."`
	Steps    []StepResult `json:"steps" doc:"Per step results."`
	FinalURL string       `json:"finalUrl" doc:"URL after the last step."`
}

// ClipboardRequest sets clipboard content.
type ClipboardRequest struct {
	Text string `json:"text" doc:"Plain text to place on the clipboard."`
	HTML string `json:"html,omitempty" doc:"Optional HTML flavour."`
}

// registerPageInputRoutes registers the routes of a page for clicks, typing, scrolling, the clipboard and action sequences.
func (s *Server) registerPageInputRoutes(r *Router) {
	in := []string{"Input"}
	P := pagePath

	r.Handle("POST", P+"/click", s.handleClick, openapi.Op{ID: "click", Summary: "Click", Description: "Clicks an element (scrolled into view, center point) or a viewport coordinate. Supports buttons, click counts, modifiers and waiting for a resulting navigation.", Tags: in, Request: browser.ClickOptions{}, Heavy: true, RequestExample: map[string]any{"selector": "a.next", "waitForNavigation": true}, Responses: []openapi.Resp{{Status: 200, Description: "Clicked.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/type", s.handleType, openapi.Op{ID: "type", Summary: "Type text", Description: "Sends key events character by character, optionally into a focused element.", Tags: in, Request: browser.TypeOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Typed.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/fill", s.handleFill, openapi.Op{ID: "fill", Summary: "Fill a field", Description: "Sets the value of an input, textarea, select, checkbox or contenteditable element and dispatches input/change events.", Tags: in, Request: browser.FillOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Filled.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/press", s.handlePress, openapi.Op{ID: "press", Summary: "Press a key", Description: "Presses a key or shortcut such as Enter, Escape, ArrowDown, Control+a.", Tags: in, Request: browser.PressOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Pressed.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/hover", s.handleHover, openapi.Op{ID: "hover", Summary: "Hover", Tags: in, Request: HoverRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Hovered.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/focus", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.Focus(ctx, sel)
	}), openapi.Op{ID: "focus", Summary: "Focus an element", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Focused.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/blur", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.Blur(ctx, sel)
	}), openapi.Op{ID: "blur", Summary: "Blur an element", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Blurred.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/clear", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.Clear(ctx, sel)
	}), openapi.Op{ID: "clear", Summary: "Clear an input", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Cleared.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/scroll-into-view", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.ScrollIntoView(ctx, sel)
	}), openapi.Op{ID: "scrollIntoView", Summary: "Scroll an element into view", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Scrolled.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/check", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.SetChecked(ctx, sel, true)
	}), openapi.Op{ID: "check", Summary: "Check a checkbox or radio", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Checked.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/uncheck", s.selectorAction(func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error) {
		return p.SetChecked(ctx, sel, false)
	}), openapi.Op{ID: "uncheck", Summary: "Uncheck a checkbox", Tags: in, Request: SelectorRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Unchecked.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/submit", s.handleSubmit, openapi.Op{ID: "submit", Summary: "Submit a form", Tags: in, Request: SubmitRequest{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Submitted.", Body: browser.ActionResult{}}}})
	r.Handle("GET", P+"/clipboard", s.handleClipboardRead, openapi.Op{ID: "readClipboard", Summary: "Read the clipboard", Description: "Returns what the page's clipboard holds (text, HTML and image flavours). Headless Chromium keeps an in-memory clipboard per browser, so this reflects copies made by the page or by Control+C.", Tags: in, Responses: []openapi.Resp{{Status: 200, Description: "Clipboard content.", Body: browser.ClipboardContent{}}, {Status: 422, Description: "The page has no clipboard: a blank page, a document that is not a secure context, or an origin that cannot be granted permissions (a data: URL).", Body: Problem{}}}})
	r.Handle("PUT", P+"/clipboard", s.handleClipboardWrite, openapi.Op{ID: "writeClipboard", Summary: "Write the clipboard", Description: "Puts text (and optionally HTML) on the clipboard so that Control+V pastes it or navigator.clipboard.readText() returns it.", Tags: in, Request: ClipboardRequest{}, Heavy: true, RequestExample: map[string]any{"text": "pasted from the API"}, Responses: []openapi.Resp{{Status: 200, Description: "Written.", Body: OKResult{}}, {Status: 422, Description: "The page has no clipboard: a blank page, a document that is not a secure context, or an origin that cannot be granted permissions (a data: URL).", Body: Problem{}}}})
	r.Handle("POST", P+"/select", s.handleSelect, openapi.Op{ID: "selectOption", Summary: "Select options", Tags: in, Request: browser.SelectOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Selected values in result.value.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/scroll", s.handleScroll, openapi.Op{ID: "scroll", Summary: "Scroll", Description: "Scroll to a position, by a delta, to an element, to top/bottom, step through the page for lazy loading, or dispatch real wheel events.", Tags: in, Request: browser.ScrollOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Scroll position in result.value.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/upload", s.handleUpload, openapi.Op{ID: "upload", Summary: "Upload files", Description: "Stores base64 encoded files on the server and attaches them to a file input.", Tags: in, Request: browser.UploadOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Attached.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/drag", s.handleDrag, openapi.Op{ID: "drag", Summary: "Drag and drop", Tags: in, Request: browser.DragOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Dropped.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/tap", s.handleTap, openapi.Op{ID: "tap", Summary: "Touch tap", Description: "Requires touch emulation (device preset or viewport.hasTouch).", Tags: in, Request: browser.TapOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Tapped.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/mouse", s.handleMouse, openapi.Op{ID: "mouse", Summary: "Raw mouse event", Tags: in, Request: browser.MouseOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Dispatched.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/keyboard", s.handleKeyboard, openapi.Op{ID: "keyboard", Summary: "Raw keyboard event", Tags: in, Request: browser.KeyboardOptions{}, Heavy: true, Responses: []openapi.Resp{{Status: 200, Description: "Dispatched.", Body: browser.ActionResult{}}}})
	r.Handle("POST", P+"/actions", s.handleActions, openapi.Op{ID: "runActions", Summary: "Run steps on the page", Description: "Executes an automation script against this page. See GET /api/v1/reference/actions.", Tags: in, Request: ActionsRequest{}, Heavy: true, Responses: append([]openapi.Resp{{Status: 200, Description: "Results.", Body: ActionsResponse{}}}, scriptFailures(ActionsResponse{})...)})
}

func (s *Server) selectorAction(fn func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (*browser.ActionResult, error)) HandlerFunc {
	return func(c *Ctx) error {
		var o SelectorRequest
		if err := c.Bind(&o, false); err != nil {
			return err
		}
		return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return fn(ctx, pg, o.Ref()) })
	}
}

// queryFrame reads the optional frameId / frameSelector query parameters of
// GET endpoints.
func queryFrame(c *Ctx) browser.FrameRef {
	return browser.FrameRef{FrameID: c.Query("frameId"), FrameSelector: c.Query("frameSelector")}
}

func (s *Server) handleClick(c *Ctx) error {
	var o browser.ClickOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Click(ctx, o) })
}

func (s *Server) handleType(c *Ctx) error {
	var o browser.TypeOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Type(ctx, o) })
}

func (s *Server) handleFill(c *Ctx) error {
	var o browser.FillOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Fill(ctx, o) })
}

func (s *Server) handlePress(c *Ctx) error {
	var o browser.PressOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, o.Timeout, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Press(ctx, o) })
}

func (s *Server) handleClipboardRead(c *Ctx) error {
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.ClipboardRead(ctx) })
}

func (s *Server) handleClipboardWrite(c *Ctx) error {
	var req ClipboardRequest
	if err := c.Bind(&req, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return OKResult{OK: true}, pg.ClipboardWrite(ctx, req.Text, req.HTML)
	})
}

func (s *Server) handleHover(c *Ctx) error {
	var o HoverRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.Hover(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.X, o.Y)
	})
}

func (s *Server) handleSubmit(c *Ctx) error {
	var o SubmitRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) {
		return pg.Submit(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.WaitForNavigation, o.WaitUntil)
	})
}

func (s *Server) handleSelect(c *Ctx) error {
	var o browser.SelectOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Select(ctx, o) })
}

func (s *Server) handleScroll(c *Ctx) error {
	var o browser.ScrollOptions
	if err := c.Bind(&o, true); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Scroll(ctx, o) })
}

func (s *Server) handleUpload(c *Ctx) error {
	var o browser.UploadOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Upload(ctx, o) })
}

func (s *Server) handleDrag(c *Ctx) error {
	var o browser.DragOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Drag(ctx, o) })
}

func (s *Server) handleTap(c *Ctx) error {
	var o browser.TapOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Tap(ctx, o) })
}

func (s *Server) handleMouse(c *Ctx) error {
	var o browser.MouseOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Mouse(ctx, o) })
}

func (s *Server) handleKeyboard(c *Ctx) error {
	var o browser.KeyboardOptions
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	return s.pageOp(c, 0, func(ctx context.Context, pg *browser.Page) (any, error) { return pg.Keyboard(ctx, o) })
}

func (s *Server) handleActions(c *Ctx) error {
	var o ActionsRequest
	if err := c.Bind(&o, false); err != nil {
		return err
	}
	if len(o.Steps) == 0 {
		return BadRequest("steps are required")
	}
	pg, err := c.page()
	if err != nil {
		return err
	}
	timeout, err := c.Timeout(o.Timeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.R.Context(), timeout*time.Duration(len(o.Steps)))
	defer cancel()
	results, runErr := s.runSteps(ctx, pg, o.Steps, timeout)
	resp := ActionsResponse{OK: runErr == nil, Steps: results, FinalURL: pg.CurrentURL()}
	if runErr != nil {
		status := http.StatusUnprocessableEntity
		if ae, ok := runErr.(*APIError); ok && ae.Status >= 400 {
			status = ae.Status
		}
		return c.JSON(status, resp)
	}
	return c.OK(resp)
}
