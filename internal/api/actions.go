package api

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
	"github.com/newfoundcodes/surfmonkey/internal/telemetry"
)

// Step is one instruction of an automation script. Besides the common fields
// each step accepts the parameters of the corresponding page endpoint; see
// GET /api/v1/reference/actions for the catalogue.
type Step struct {
	Type     string          `json:"type" doc:"Step type, e.g. navigate, click, type, wait, evaluate, screenshot." example:"click"`
	Name     string          `json:"name,omitempty" doc:"Label echoed in the result."`
	Optional bool            `json:"optional,omitempty" doc:"Continue with the next step when this one fails."`
	Timeout  browser.Millis  `json:"timeout,omitempty" doc:"Step timeout in milliseconds."`
	Params   json.RawMessage `json:"-"`
}

// UnmarshalJSON keeps the raw object so type specific fields can be decoded later.
func (s *Step) UnmarshalJSON(data []byte) error {
	type header struct {
		Type     string         `json:"type"`
		Name     string         `json:"name"`
		Optional bool           `json:"optional"`
		Timeout  browser.Millis `json:"timeout"`
	}
	var h header
	if err := json.Unmarshal(data, &h); err != nil {
		return err
	}
	s.Type, s.Name, s.Optional, s.Timeout = h.Type, h.Name, h.Optional, h.Timeout
	s.Params = append(json.RawMessage{}, data...)
	return nil
}

// MarshalJSON renders the step with its parameters.
func (s Step) MarshalJSON() ([]byte, error) {
	if len(s.Params) > 0 {
		return s.Params, nil
	}
	type plain struct {
		Type     string         `json:"type"`
		Name     string         `json:"name,omitempty"`
		Optional bool           `json:"optional,omitempty"`
		Timeout  browser.Millis `json:"timeout,omitempty"`
	}
	return json.Marshal(plain{s.Type, s.Name, s.Optional, s.Timeout})
}

// StepResult is the outcome of one step.
type StepResult struct {
	Index      int      `json:"index" doc:"Position of the step."`
	Type       string   `json:"type" doc:"Step type."`
	Name       string   `json:"name,omitempty" doc:"Step label."`
	OK         bool     `json:"ok" doc:"Step succeeded."`
	Skipped    bool     `json:"skipped,omitempty" doc:"Step was skipped because an earlier step failed."`
	DurationMs int64    `json:"durationMs" doc:"Step duration."`
	Result     any      `json:"result,omitempty" doc:"Step specific result."`
	Error      *Problem `json:"error,omitempty" doc:"Failure details."`
}

// stepDef describes a step type for the catalogue and the runner.
type stepDef struct {
	Name        string
	Description string
	Params      any // zero value of the parameter struct, nil when none
	Returns     string
	run         func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error)
}

// ActionInfo documents a step type.
type ActionInfo struct {
	Type        string `json:"type" doc:"Step type."`
	Description string `json:"description" doc:"What the step does."`
	Params      string `json:"paramsSchema,omitempty" doc:"Name of the schema describing the parameters (see components.schemas in /openapi.json)."`
	Returns     string `json:"returns,omitempty" doc:"What the result field holds."`
}

func decodeStep[T any](raw json.RawMessage) (T, error) {
	var v T
	if len(raw) == 0 {
		return v, nil
	}
	// Strip the common step fields before decoding into the parameter type.
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return v, err
	}
	delete(m, "type")
	delete(m, "name")
	delete(m, "optional")
	delete(m, "timeout")
	b, _ := json.Marshal(m)
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, BadRequest("invalid step parameters: %v", err)
	}
	return v, nil
}

type selectorParams struct {
	Selector string `json:"selector" doc:"Selector of the element (CSS, text=, role=, testid=, xpath= … chained with >>)."`
	browser.FrameRef
}

func (p selectorParams) ref() browser.ElementRef {
	return browser.ElementRef{Selector: p.Selector, FrameRef: p.FrameRef}
}

type hoverParams struct {
	Selector string  `json:"selector,omitempty" doc:"Element to hover."`
	X        float64 `json:"x,omitempty" doc:"Viewport X when no selector."`
	Y        float64 `json:"y,omitempty" doc:"Viewport Y when no selector."`
	browser.FrameRef
}

type submitParams struct {
	Selector          string `json:"selector" doc:"Element inside the form to submit."`
	WaitForNavigation bool   `json:"waitForNavigation,omitempty" doc:"Wait for the resulting navigation."`
	WaitUntil         string `json:"waitUntil,omitempty" doc:"Lifecycle event for waitForNavigation."`
	browser.FrameRef
}

type waitPopupParams struct {
	After   int            `json:"after,omitempty" doc:"Return once more than this many popups exist (0 = any popup)."`
	Timeout browser.Millis `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
}

type sleepParams struct {
	Ms int `json:"ms" doc:"Milliseconds to wait." example:"500"`
}

type reloadParams struct {
	IgnoreCache bool   `json:"ignoreCache,omitempty" doc:"Bypass the cache."`
	WaitUntil   string `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for."`
}

type historyParams struct {
	WaitUntil string `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for."`
}

type contentParams struct {
	Selector    string `json:"selector,omitempty" doc:"Limit to this element."`
	TextContent bool   `json:"textContent,omitempty" doc:"Use textContent instead of innerText (text step)."`
	browser.FrameRef
}

type cookiesParams struct {
	Cookies []browser.Cookie `json:"cookies" doc:"Cookies to set."`
}

type deleteCookieParams struct {
	Name   string `json:"name" doc:"Cookie name."`
	Domain string `json:"domain,omitempty" doc:"Cookie domain."`
	Path   string `json:"path,omitempty" doc:"Cookie path."`
	URL    string `json:"url,omitempty" doc:"URL to match."`
}

type headersParams struct {
	Headers map[string]string `json:"headers" doc:"Extra headers sent with every request."`
}

type userAgentParams struct {
	UserAgent      string `json:"userAgent" doc:"User-Agent string."`
	AcceptLanguage string `json:"acceptLanguage,omitempty" doc:"Accept-Language value."`
	Platform       string `json:"platform,omitempty" doc:"navigator.platform value."`
}

type permissionsParams struct {
	Permissions []string `json:"permissions" doc:"Permissions to grant."`
}

type patternsParams struct {
	Patterns []string `json:"patterns" doc:"URL patterns."`
}

type storageParams struct {
	Area  string            `json:"area,omitempty" doc:"local or session." enum:"local,session"`
	Op    string            `json:"op" doc:"Operation." enum:"list,get,set,remove,clear"`
	Key   string            `json:"key,omitempty" doc:"Key for get/remove."`
	Value string            `json:"value,omitempty" doc:"Value for set with a single key."`
	Items map[string]string `json:"items,omitempty" doc:"Key/value pairs for set."`
}

type cssParams struct {
	CSS string `json:"css" doc:"CSS source."`
	ID  string `json:"id,omitempty" doc:"Id of the style element."`
}

type sourceParams struct {
	Source   string `json:"source,omitempty" doc:"JavaScript source evaluated in every new document."`
	ScriptID string `json:"scriptId,omitempty" doc:"A script pre-registered on the server (security.scripts.dir) instead of source."`
}

type selectorsParams struct {
	Selectors []string `json:"selectors" doc:"Selectors (CSS, text=, role=, … chained with >>)."`
	browser.FrameRef
}

type rulesParams struct {
	Rules []browser.InterceptRule `json:"rules" doc:"Interception rules."`
}

type htmlParams struct {
	HTML string `json:"html" doc:"Document HTML."`
}

type assertParams struct {
	Expression string `json:"expression" doc:"JavaScript expression that must be truthy." example:"document.querySelector('#ok') !== null"`
	Message    string `json:"message,omitempty" doc:"Failure message."`
}

type findParams struct {
	Text          string `json:"text" doc:"Text to search."`
	Selector      string `json:"selector,omitempty" doc:"Search inside this element."`
	CaseSensitive bool   `json:"caseSensitive,omitempty" doc:"Case sensitive search."`
	Limit         int    `json:"limit,omitempty" doc:"Maximum matches returned."`
	browser.FrameRef
}

type linksParams struct {
	Unique bool `json:"unique,omitempty" doc:"Deduplicate by href."`
	Limit  int  `json:"limit,omitempty" doc:"Maximum links."`
}

type limitParams struct {
	Limit int `json:"limit,omitempty" doc:"Maximum items."`
}

type tablesParams struct {
	Selector string `json:"selector,omitempty" doc:"Table selector (default table)."`
	Limit    int    `json:"limit,omitempty" doc:"Maximum tables."`
	MaxRows  int    `json:"maxRows,omitempty" doc:"Maximum rows per table."`
	browser.FrameRef
}

type a11yParams struct {
	Depth           int  `json:"depth,omitempty" doc:"Maximum depth."`
	InterestingOnly bool `json:"interestingOnly,omitempty" doc:"Skip ignored and anonymous nodes."`
	Nested          bool `json:"nested,omitempty" doc:"Return a nested tree instead of a flat list."`
}

type scrollBottomParams struct {
	DelayMs int `json:"delayMs,omitempty" doc:"Delay between scroll steps."`
}

type waitNavParams struct {
	WaitUntil string `json:"waitUntil,omitempty" doc:"Lifecycle event to wait for."`
}

type checkParams struct {
	Selector string `json:"selector" doc:"Checkbox or radio selector."`
	browser.FrameRef
}

type harParams struct {
	IncludeBodies bool `json:"includeBodies,omitempty" doc:"Include response bodies."`
}

type rawParams = browser.RawCommand

// stepDefs is the catalogue of step types.
func (s *Server) stepDefs() map[string]*stepDef {
	defs := []*stepDef{
		{Name: "navigate", Description: "Load a URL or HTML.", Params: browser.NavigateOptions{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.NavigateOptions](raw)
			if err != nil {
				return nil, err
			}
			if err := s.checkClientJS(o.WaitForFunction != ""); err != nil {
				return nil, err
			}
			targetFrom(ctx, o.URL)
			if o.Timeout == 0 {
				o.Timeout = browser.Millis(timeout.Milliseconds())
			}
			return p.Navigate(ctx, o)
		}},
		{Name: "reload", Description: "Reload the current document.", Params: reloadParams{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[reloadParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Reload(ctx, o.IgnoreCache, o.WaitUntil, timeout)
		}},
		{Name: "back", Description: "Go back in history.", Params: historyParams{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[historyParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Back(ctx, o.WaitUntil, timeout)
		}},
		{Name: "forward", Description: "Go forward in history.", Params: historyParams{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[historyParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Forward(ctx, o.WaitUntil, timeout)
		}},
		{Name: "waitForNavigation", Description: "Wait for the next navigation to finish.", Params: waitNavParams{}, Returns: "NavigateResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[waitNavParams](raw)
			if err != nil {
				return nil, err
			}
			return p.WaitForNavigation(ctx, o.WaitUntil, timeout)
		}},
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
		{Name: "waitForPopup", Description: "Wait for a popup opened by this page and return its summary.", Params: waitPopupParams{}, Returns: "PageInfoSummary", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[waitPopupParams](raw)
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
		{Name: "screenshot", Description: "Capture a screenshot (base64 in the result).", Params: browser.ScreenshotOptions{}, Returns: "CaptureEnvelope", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ScreenshotOptions](raw)
			if err != nil {
				return nil, err
			}
			cap, err := p.Screenshot(ctx, o)
			if err != nil {
				return nil, err
			}
			return envelope(cap, nil), nil
		}},
		{Name: "pdf", Description: "Print to PDF (base64 in the result).", Params: browser.PDFOptions{}, Returns: "CaptureEnvelope", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.PDFOptions](raw)
			if err != nil {
				return nil, err
			}
			cap, err := p.PDF(ctx, o)
			if err != nil {
				return nil, err
			}
			return envelope(cap, nil), nil
		}},
		{Name: "mhtml", Description: "Capture an MHTML archive (base64 in the result).", Returns: "CaptureEnvelope", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			cap, err := p.MHTML(ctx)
			if err != nil {
				return nil, err
			}
			return envelope(cap, nil), nil
		}},
		{Name: "content", Description: "Return the document HTML.", Params: contentParams{}, Returns: "string", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[contentParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Content(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef})
		}},
		{Name: "text", Description: "Return the visible text.", Params: contentParams{}, Returns: "string", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[contentParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Text(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.TextContent)
		}},
		{Name: "info", Description: "Return a summary of the document.", Returns: "PageInfo", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Info(ctx)
		}},
		{Name: "metadata", Description: "Return title, meta tags, Open Graph and JSON-LD.", Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Metadata(ctx)
		}},
		{Name: "links", Description: "List links.", Params: linksParams{}, Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[linksParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Links(ctx, o.Unique, o.Limit)
		}},
		{Name: "images", Description: "List images.", Params: limitParams{}, Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[limitParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Images(ctx, o.Limit)
		}},
		{Name: "tables", Description: "Extract tables.", Params: tablesParams{}, Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[tablesParams](raw)
			if err != nil {
				return nil, err
			}
			return p.Tables(ctx, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.Limit, o.MaxRows)
		}},
		{Name: "forms", Description: "Describe forms and fields.", Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Forms(ctx)
		}},
		{Name: "structuredData", Description: "Extract JSON-LD, microdata and RDFa.", Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.StructuredData(ctx)
		}},
		{Name: "seo", Description: "Run the SEO audit.", Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.SEOAudit(ctx)
		}},
		{Name: "headings", Description: "List headings.", Returns: "array", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Headings(ctx)
		}},
		{Name: "performance", Description: "Collect performance metrics.", Returns: "PerformanceMetrics", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Performance(ctx)
		}},
		{Name: "accessibility", Description: "Return the accessibility tree.", Params: a11yParams{}, Returns: "array", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[a11yParams](raw)
			if err != nil {
				return nil, err
			}
			return p.AccessibilityTree(ctx, o.Depth, o.InterestingOnly, o.Nested)
		}},
		{Name: "har", Description: "Export the network log as HAR.", Params: harParams{}, Returns: "HAR", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[harParams](raw)
			if err != nil {
				return nil, err
			}
			return p.ExportHAR(ctx, o.IncludeBodies, s.versionString())
		}},
		{Name: "find", Description: "Search visible text.", Params: findParams{}, Returns: "object", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[findParams](raw)
			if err != nil {
				return nil, err
			}
			return p.FindText(ctx, o.Text, browser.ElementRef{Selector: o.Selector, FrameRef: o.FrameRef}, o.CaseSensitive, o.Limit)
		}},
		{Name: "query", Description: "Query elements.", Params: browser.ElementQuery{}, Returns: "QueryResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ElementQuery](raw)
			if err != nil {
				return nil, err
			}
			return p.Query(ctx, o)
		}},
		{Name: "extract", Description: "Scrape structured records.", Params: browser.ExtractSpec{}, Returns: "ExtractResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.ExtractSpec](raw)
			if err != nil {
				return nil, err
			}
			return p.Extract(ctx, o)
		}},
		{Name: "cookies", Description: "Return the cookies.", Returns: "array of Cookie", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return p.Cookies(ctx, nil)
		}},
		{Name: "setCookies", Description: "Set cookies.", Params: cookiesParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[cookiesParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetCookies(ctx, o.Cookies)
		}},
		{Name: "deleteCookies", Description: "Delete cookies by name.", Params: deleteCookieParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[deleteCookieParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.DeleteCookies(ctx, o.Name, o.Domain, o.Path, o.URL)
		}},
		{Name: "clearCookies", Description: "Delete every cookie.", Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			return OKResult{OK: true}, p.ClearCookies(ctx)
		}},
		{Name: "emulate", Description: "Apply emulation options.", Params: browser.EmulationOptions{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.EmulationOptions](raw)
			if err != nil {
				return nil, err
			}
			if err := s.prepareEmulation(&o); err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.ApplyEmulation(ctx, o)
		}},
		{Name: "viewport", Description: "Set the viewport.", Params: browser.Viewport{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.Viewport](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetViewport(ctx, o)
		}},
		{Name: "headers", Description: "Set extra request headers.", Params: headersParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[headersParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetExtraHeaders(ctx, o.Headers)
		}},
		{Name: "userAgent", Description: "Override the user agent.", Params: userAgentParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[userAgentParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetUserAgent(ctx, o.UserAgent, o.AcceptLanguage, o.Platform)
		}},
		{Name: "credentials", Description: "Set HTTP authentication credentials.", Params: browser.Credentials{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.Credentials](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.ApplyEmulation(ctx, browser.EmulationOptions{Credentials: &o})
		}},
		{Name: "permissions", Description: "Grant permissions.", Params: permissionsParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[permissionsParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.GrantPermissions(ctx, o.Permissions)
		}},
		{Name: "network", Description: "Throttle the network.", Params: browser.NetworkConditions{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.NetworkConditions](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetNetworkConditions(ctx, o)
		}},
		{Name: "blockUrls", Description: "Block URL patterns.", Params: patternsParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[patternsParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetBlockedURLs(ctx, o.Patterns)
		}},
		{Name: "storage", Description: "Read or write localStorage/sessionStorage.", Params: storageParams{}, Returns: "depends on op", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[storageParams](raw)
			if err != nil {
				return nil, err
			}
			switch o.Op {
			case "list", "":
				return p.StorageList(ctx, o.Area)
			case "get":
				return p.StorageGet(ctx, o.Area, o.Key)
			case "set":
				items := o.Items
				if items == nil {
					items = map[string]string{}
				}
				if o.Key != "" {
					items[o.Key] = o.Value
				}
				return p.StorageSet(ctx, o.Area, items)
			case "remove":
				return OKResult{OK: true}, p.StorageRemove(ctx, o.Area, o.Key)
			case "clear":
				return p.StorageClear(ctx, o.Area)
			}
			return nil, BadRequest("unknown storage op %q", o.Op)
		}},
		{Name: "injectStyle", Description: "Append a style element.", Params: cssParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[cssParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.InjectStyle(ctx, o.CSS, o.ID)
		}},
		{Name: "initScript", Description: "Register a script for every new document.", Params: sourceParams{}, Returns: "object with id", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[sourceParams](raw)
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
		{Name: "hide", Description: "Hide elements.", Params: selectorsParams{}, Returns: "CountResult", run: hideStep("hide")},
		{Name: "remove", Description: "Remove elements.", Params: selectorsParams{}, Returns: "CountResult", run: hideStep("remove")},
		{Name: "highlight", Description: "Outline elements.", Params: selectorsParams{}, Returns: "CountResult", run: hideStep("highlight")},
		{Name: "intercept", Description: "Add interception rules.", Params: rulesParams{}, Returns: "array of InterceptRule", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[rulesParams](raw)
			if err != nil {
				return nil, err
			}
			var rules []browser.InterceptRule
			err = p.Do(ctx, 0, func(ctx context.Context) error {
				var e error
				rules, e = p.AddInterceptRules(ctx, o.Rules)
				return e
			})
			return rules, err
		}},
		{Name: "clearIntercept", Description: "Remove every interception rule.", Returns: "CountResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			var n int
			err := p.Do(ctx, 0, func(ctx context.Context) error {
				var e error
				n, e = p.ClearInterceptRules(ctx)
				return e
			})
			return CountResult{Count: n}, err
		}},
		{Name: "dialogs", Description: "Set the dialog policy.", Params: browser.DialogPolicy{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[browser.DialogPolicy](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetDialogPolicy(o)
		}},
		{Name: "setContent", Description: "Replace the document HTML.", Params: htmlParams{}, Returns: "OKResult", run: func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
			o, err := decodeStep[htmlParams](raw)
			if err != nil {
				return nil, err
			}
			return OKResult{OK: true}, p.SetDocumentContent(ctx, o.HTML)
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
	out := make(map[string]*stepDef, len(defs))
	for _, d := range defs {
		out[d.Name] = d
	}
	return out
}

func selectorStep(fn func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (any, error)) func(context.Context, *Server, *browser.Page, json.RawMessage, time.Duration) (any, error) {
	return func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
		o, err := decodeStep[selectorParams](raw)
		if err != nil {
			return nil, err
		}
		return fn(ctx, p, o.ref())
	}
}

func hideStep(mode string) func(context.Context, *Server, *browser.Page, json.RawMessage, time.Duration) (any, error) {
	return func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
		o, err := decodeStep[selectorsParams](raw)
		if err != nil {
			return nil, err
		}
		n, err := p.HideElements(ctx, o.Selectors, mode, o.FrameRef)
		return CountResult{Count: n}, err
	}
}

// stepTypes lists the step names sorted.
func (s *Server) stepTypes() []string {
	defs := s.stepDefs()
	names := make([]string, 0, len(defs))
	for n := range defs {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// actionCatalogue documents every step type.
func (s *Server) actionCatalogue() []ActionInfo {
	defs := s.stepDefs()
	out := make([]ActionInfo, 0, len(defs))
	for _, name := range s.stepTypes() {
		d := defs[name]
		info := ActionInfo{Type: d.Name, Description: d.Description, Returns: d.Returns}
		if d.Params != nil {
			t := reflect.TypeOf(d.Params)
			info.Params = t.Name()
			if info.Params == "" || strings.HasSuffix(info.Params, "Params") {
				info.Params = schemaNameFor(d.Name)
			}
		}
		out = append(out, info)
	}
	return out
}

func schemaNameFor(step string) string {
	return "Step" + strings.ToUpper(step[:1]) + step[1:] + "Params"
}

// runSteps executes steps sequentially. Execution stops at the first failing
// non-optional step; the error is returned together with the results so far.
func (s *Server) runSteps(ctx context.Context, p *browser.Page, steps []Step, timeout time.Duration) ([]StepResult, error) {
	if len(steps) > s.limits().MaxActionsPerRequest {
		return []StepResult{}, BadRequest("at most %d steps are allowed", s.limits().MaxActionsPerRequest)
	}
	defs := s.stepDefs()
	results := make([]StepResult, 0, len(steps))
	var failed error
	for i, st := range steps {
		res := StepResult{Index: i, Type: st.Type, Name: st.Name}
		if failed != nil {
			res.Skipped = true
			results = append(results, res)
			continue
		}
		def, ok := defs[st.Type]
		if !ok {
			err := BadRequest("unknown step type %q at index %d", st.Type, i)
			res.Error = toProblem(err, "", "")
			results = append(results, res)
			return results, err
		}
		start := time.Now()
		stepTimeout := timeout
		if st.Timeout > 0 {
			stepTimeout = st.Timeout.Duration()
		}
		sctx, cancel := context.WithTimeout(ctx, stepTimeout)
		sctx, span := telemetry.Start(sctx, telemetry.ScopeAPI, "step."+st.Type, attribute.Int("surfmonkey.step.index", i), attribute.String("surfmonkey.step.name", st.Name))
		value, err := def.run(sctx, s, p, st.Params, stepTimeout)
		telemetry.End(span, err)
		cancel()
		res.DurationMs = time.Since(start).Milliseconds()
		if err != nil {
			res.Error = toProblem(err, "", "")
			res.Result = value
			if !st.Optional {
				failed = Errorf(res.Error.Status, "step_failed", "step %d (%s) failed: %s", i, st.Type, res.Error.Detail).WithDetails(map[string]any{"step": i, "type": st.Type, "error": res.Error})
				if res.Error.Status >= 500 && res.Error.Status != 502 && res.Error.Status != 504 {
					failed.(*APIError).Status = res.Error.Status
				}
				if ctx.Err() != nil {
					failed = err
				}
			}
			results = append(results, res)
			continue
		}
		res.OK = true
		res.Result = value
		results = append(results, res)
	}
	return results, failed
}

func (s *Server) versionString() string {
	return versionValue()
}
