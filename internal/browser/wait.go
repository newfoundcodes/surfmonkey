package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
)

func cdpFrameID(s string) cdp.FrameID { return cdp.FrameID(s) }

// WaitResult reports how a wait completed.
type WaitResult struct {
	Condition  string          `json:"condition" doc:"Condition that completed the wait."`
	DurationMs int64           `json:"durationMs" doc:"Time spent waiting."`
	Value      json.RawMessage `json:"value,omitempty" doc:"Truthy value returned by a function wait."`
	URL        string          `json:"url,omitempty" doc:"Current URL after the wait."`
}

// WaitFor blocks until the condition holds.
func (p *Page) WaitFor(ctx context.Context, o WaitOptions) (*WaitResult, error) {
	timeout := o.Timeout.Duration()
	if max := p.engine.limits.MaxWaitTimeout.Std(); max > 0 && (timeout <= 0 || timeout > max) {
		if timeout > max {
			return nil, NewError(CodeInvalidArgument, "timeout exceeds the maximum of %s", max)
		}
	}
	var out *WaitResult
	err := p.Do(ctx, timeout, func(ctx context.Context) error {
		start := time.Now()
		res, err := p.waitForResult(ctx, o)
		if err != nil {
			return err
		}
		res.DurationMs = time.Since(start).Milliseconds()
		res.URL = p.CurrentURL()
		out = res
		return nil
	})
	return out, err
}

// waitFor runs a wait without returning details. Callers hold the page lock.
func (p *Page) waitFor(ctx context.Context, o WaitOptions) error {
	_, err := p.waitForResult(ctx, o)
	return err
}

// waitForResult evaluates every condition present in o, in order.
func (p *Page) waitForResult(ctx context.Context, o WaitOptions) (*WaitResult, error) {
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout.Duration())
		defer cancel()
	} else if _, has := ctx.Deadline(); !has {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	res := &WaitResult{Condition: "none"}
	matched := false
	if o.Selector != "" {
		matched = true
		res.Condition = "selector"
		if err := p.waitSelector(ctx, o.Selector, o.State, o.FrameRef); err != nil {
			return nil, err
		}
	}
	if o.Function != "" {
		matched = true
		res.Condition = "function"
		v, err := p.waitFunction(ctx, o.Function, o.PollingMs, o.FrameRef)
		if err != nil {
			return nil, err
		}
		res.Value = v
	}
	if o.URL != "" {
		matched = true
		res.Condition = "url"
		if err := p.pollUntil(ctx, "url to match "+o.URL, func() bool { return globMatch(o.URL, p.CurrentURL()) }); err != nil {
			return nil, err
		}
	}
	if o.LoadState != "" {
		matched = true
		res.Condition = "loadState"
		name, err := normaliseWaitUntil(o.LoadState)
		if err != nil {
			return nil, err
		}
		loader := p.currentLoaderID()
		if name != "none" && loader != "" {
			if err := p.waitLifecycle(ctx, loader, name); err != nil {
				return nil, err
			}
		}
	}
	if o.Text != "" {
		matched = true
		res.Condition = "text"
		err := p.pollUntil(ctx, "text to appear", func() bool {
			var found bool
			if err := p.callJSFrameInto(ctx, o.FrameRef, jsWaitText, map[string]any{"text": o.Text}, &found); err != nil {
				return false
			}
			return found
		})
		if err != nil {
			return nil, err
		}
	}
	if o.NetworkIdleMs > 0 {
		matched = true
		res.Condition = "networkIdle"
		idle := time.Duration(o.NetworkIdleMs) * time.Millisecond
		if err := p.pollUntil(ctx, "network to become idle", func() bool {
			p.evMu.Lock()
			defer p.evMu.Unlock()
			return len(p.inflight) == 0 && time.Since(p.lastActivity) >= idle
		}); err != nil {
			return nil, err
		}
	}
	if o.RequestPattern != "" {
		matched = true
		res.Condition = "request"
		if err := p.pollUntil(ctx, "request matching "+o.RequestPattern, func() bool {
			return len(p.Network(NetworkFilter{URLPattern: o.RequestPattern, Limit: 1})) > 0
		}); err != nil {
			return nil, err
		}
	}
	if o.ResponsePattern != "" {
		matched = true
		res.Condition = "response"
		if err := p.pollUntil(ctx, "response matching "+o.ResponsePattern, func() bool {
			for _, e := range p.Network(NetworkFilter{URLPattern: o.ResponsePattern}) {
				if e.Status > 0 || e.Failed {
					return true
				}
			}
			return false
		}); err != nil {
			return nil, err
		}
	}
	if o.WebSocketURL != "" && o.WebSocketMessage == "" {
		matched = true
		res.Condition = "webSocket"
		if err := p.pollUntil(ctx, "websocket matching "+o.WebSocketURL, func() bool { return p.hasWebSocketOpen(o.WebSocketURL) }); err != nil {
			return nil, err
		}
	}
	if o.WebSocketMessage != "" {
		matched = true
		res.Condition = "webSocketMessage"
		if err := p.pollUntil(ctx, "websocket message matching "+o.WebSocketMessage, func() bool {
			return p.hasWebSocketFrame(o.WebSocketURL, o.WebSocketMessage, o.WebSocketDirection, o.AfterSeq)
		}); err != nil {
			return nil, err
		}
	}
	if o.DelayMs > 0 {
		matched = true
		if res.Condition == "none" {
			res.Condition = "delay"
		}
		if max := p.engine.limits.MaxWaitTimeout.Std(); max > 0 && time.Duration(o.DelayMs)*time.Millisecond > max {
			return nil, NewError(CodeInvalidArgument, "delayMs exceeds the maximum of %s", max)
		}
		select {
		case <-time.After(time.Duration(o.DelayMs) * time.Millisecond):
		case <-ctx.Done():
			return nil, waitErr(ctx, "delay")
		}
	}
	if !matched {
		return nil, NewError(CodeInvalidArgument, "no wait condition given")
	}
	return res, nil
}

func waitErr(ctx context.Context, what string) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return NewError(CodeTimeout, "timed out waiting for %s", what)
	}
	return WrapError(CodeCanceled, ctx.Err(), "wait for %s canceled", what)
}

// pollUntil calls cond until it returns true or ctx ends.
func (p *Page) pollUntil(ctx context.Context, what string, cond func() bool) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if cond() {
			return nil
		}
		select {
		case <-ctx.Done():
			return waitErr(ctx, what)
		case <-ticker.C:
		}
	}
}

// waitSelector waits for an element state inside the frame o points at.
func (p *Page) waitSelector(ctx context.Context, selector, state string, frame FrameRef) error {
	switch strings.ToLower(state) {
	case "", "attached", "present", "ready", "visible", "hidden", "notvisible", "detached", "notpresent", "removed", "enabled", "disabled", "selected", "checked", "unchecked":
	default:
		return NewError(CodeInvalidArgument, "unknown element state %q", state)
	}
	return p.waitElementState(ctx, ElementRef{Selector: selector, FrameRef: frame}, state)
}

// waitFunction polls an expression until truthy. The polling loop runs in
// the page (in the frame and world the request asked for) so a navigation
// of another frame does not disturb it.
func (p *Page) waitFunction(ctx context.Context, expr string, pollingMs int, frame FrameRef) (json.RawMessage, error) {
	if l := p.engine.limits.MaxScriptLength; l > 0 && len(expr) > l {
		return nil, NewError(CodeInvalidArgument, "function exceeds %d bytes", l)
	}
	e := strings.TrimSpace(expr)
	if e == "" {
		return nil, NewError(CodeInvalidArgument, "function is required")
	}
	timeoutMs := int64(30000)
	if dl, ok := ctx.Deadline(); ok {
		if remaining := time.Until(dl).Milliseconds() - 100; remaining > 50 {
			timeoutMs = remaining
		} else {
			timeoutMs = 50
		}
	}
	raw, err := p.callJSFrame(ctx, frame, jsPoll, map[string]any{"source": e, "isFunction": looksLikeFunction(e), "timeoutMs": timeoutMs, "intervalMs": pollingMs})
	if err != nil {
		return nil, classifyWaitError(ctx, err, "function to return a truthy value")
	}
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("true")
	}
	return raw, nil
}
