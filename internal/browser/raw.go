package browser

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// RawCommand is a Chrome DevTools Protocol command.
type RawCommand struct {
	Method  string          `json:"method" doc:"Protocol method, e.g. Page.getLayoutMetrics." example:"Runtime.evaluate"`
	Params  json.RawMessage `json:"params,omitempty" doc:"Method parameters as defined by the protocol." example:"{\"expression\":\"1+1\"}"`
	Timeout Millis          `json:"timeout,omitempty" doc:"Timeout in milliseconds."`
}

// RawResult is the response of a raw command.
type RawResult struct {
	Method     string          `json:"method" doc:"Method that was executed."`
	Result     json.RawMessage `json:"result" doc:"Raw protocol result."`
	DurationMs int64           `json:"durationMs" doc:"Round trip time."`
}

// deniedRawMethods are refused on the passthrough because they would break
// the server's own bookkeeping or escape the sandbox.
var deniedRawMethods = map[string]string{
	"Browser.close":                "closing the browser would terminate every session",
	"Browser.crash":                "crashing the browser is not allowed",
	"Browser.crashGpuProcess":      "crashing the GPU process is not allowed",
	"Target.closeTarget":           "use the page delete endpoint instead",
	"Target.disposeBrowserContext": "use the session delete endpoint instead",
	"Target.createBrowserContext":  "use the session create endpoint instead",
	"Page.crash":                   "crashing the page is not allowed",
	"Page.close":                   "use the page delete endpoint instead",
	"Fetch.enable":                 "interception is managed by the server; use the intercept endpoints",
	"Fetch.disable":                "interception is managed by the server; use the intercept endpoints",
	"Browser.setDownloadBehavior":  "downloads are managed by the server",
}

// RawCall sends a protocol command to the page target.
func (p *Page) RawCall(ctx context.Context, cmd RawCommand) (*RawResult, error) {
	method := strings.TrimSpace(cmd.Method)
	if method == "" || !strings.Contains(method, ".") {
		return nil, NewError(CodeInvalidArgument, "method must look like Domain.command")
	}
	if reason, denied := deniedRawMethods[method]; denied {
		return nil, NewError(CodeInvalidArgument, "method %s is not allowed: %s", method, reason)
	}
	var out *RawResult
	err := p.Do(ctx, cmd.Timeout.Duration(), func(ctx context.Context) error {
		start := time.Now()
		var params any
		if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
			params = cmd.Params
		}
		var res json.RawMessage
		if err := p.target().Call(ctx, method, params, &res); err != nil {
			return classifyRawError(err)
		}
		if len(res) == 0 {
			res = json.RawMessage("{}")
		}
		out = &RawResult{Method: method, Result: res, DurationMs: time.Since(start).Milliseconds()}
		return nil
	})
	return out, err
}

// RawBrowserCall sends a protocol command to the browser target of the
// instance hosting the page's session.
func (s *Session) RawBrowserCall(ctx context.Context, cmd RawCommand) (*RawResult, error) {
	method := strings.TrimSpace(cmd.Method)
	if method == "" || !strings.Contains(method, ".") {
		return nil, NewError(CodeInvalidArgument, "method must look like Domain.command")
	}
	if reason, denied := deniedRawMethods[method]; denied {
		return nil, NewError(CodeInvalidArgument, "method %s is not allowed: %s", method, reason)
	}
	c := chromedp.FromContext(s.inst.ctx)
	if c == nil || c.Browser == nil {
		return nil, NewError(CodeBrowserUnavailable, "browser is not available")
	}
	timeout := cmd.Timeout.Duration()
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctxWithParent(ctx, s.inst.ctx), timeout)
	defer cancel()
	start := time.Now()
	var params any
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		params = cmd.Params
	}
	var res json.RawMessage
	if err := c.Browser.Call(cctx, method, params, &res); err != nil {
		return nil, s.rawCallError(ctx, err)
	}
	if len(res) == 0 {
		res = json.RawMessage("{}")
	}
	return &RawResult{Method: method, Result: res, DurationMs: time.Since(start).Milliseconds()}, nil
}

// rawCallError classifies the failure of a browser-level command. A command that was cut short because the browser
// process hosting the session has exited is the end of the session, and not a client that went away.
func (s *Session) rawCallError(ctx context.Context, err error) error {
	if ctx.Err() == nil && s.inst.ctx.Err() != nil {
		return NewError(CodeSessionClosed, "the browser process hosting the session has exited")
	}
	return classifyRawError(err)
}

func classifyRawError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "wasn't found"):
		return WrapError(CodeNotFound, err, "unknown protocol method")
	case strings.Contains(msg, "Invalid parameters"), strings.Contains(msg, "invalid"):
		return WrapError(CodeInvalidArgument, err, "invalid protocol parameters")
	}
	return AsError(err)
}

// DeniedRawMethods lists methods refused by the passthrough.
func DeniedRawMethods() map[string]string {
	out := make(map[string]string, len(deniedRawMethods))
	for k, v := range deniedRawMethods {
		out[k] = v
	}
	return out
}
