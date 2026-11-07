package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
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
		if err := p.waitSelector(ctx, o.Selector, o.State); err != nil {
			return nil, err
		}
	}
	if o.Function != "" {
		matched = true
		res.Condition = "function"
		v, err := p.waitFunction(ctx, o.Function, o.PollingMs)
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
			if err := p.callJSInto(ctx, jsWaitText, map[string]any{"text": o.Text}, &found); err != nil {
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

// waitSelector waits for an element state.
func (p *Page) waitSelector(ctx context.Context, selector, state string) error {
	sel := chromedp.CSS(selector)
	var action chromedp.Action[chromedp.Void]
	switch strings.ToLower(state) {
	case "", "attached", "present", "ready":
		action = chromedp.WaitReady(sel)
	case "visible":
		action = chromedp.WaitVisible(sel)
	case "hidden", "notvisible":
		action = chromedp.WaitNotVisible(sel)
	case "detached", "notpresent", "removed":
		action = chromedp.WaitNotPresent(sel)
	case "enabled":
		action = chromedp.WaitEnabled(sel)
	case "selected":
		action = chromedp.WaitSelected(sel)
	default:
		return NewError(CodeInvalidArgument, "unknown element state %q", state)
	}
	if err := chromedp.Do(ctx, action); err != nil {
		if errIsContextCanceled(err) || ctx.Err() != nil {
			return waitErr(ctx, "selector "+selector)
		}
		return AsError(err)
	}
	return nil
}

// waitFunction polls an expression until truthy.
func (p *Page) waitFunction(ctx context.Context, expr string, pollingMs int) (json.RawMessage, error) {
	if l := p.engine.limits.MaxScriptLength; l > 0 && len(expr) > l {
		return nil, NewError(CodeInvalidArgument, "function exceeds %d bytes", l)
	}
	opts := []chromedp.PollOption{chromedp.WithPollingTimeout(0)}
	if pollingMs > 0 {
		opts = append(opts, chromedp.WithPollingInterval(time.Duration(pollingMs)*time.Millisecond))
	}
	e := strings.TrimSpace(expr)
	var raw []byte
	var err error
	if looksLikeFunction(e) {
		raw, err = chromedp.Run(ctx, chromedp.PollFunction[[]byte](e, opts...))
	} else {
		raw, err = chromedp.Run(ctx, chromedp.Poll[[]byte](e, opts...))
	}
	if err != nil {
		if errIsContextCanceled(err) || ctx.Err() != nil {
			return nil, waitErr(ctx, "function to return a truthy value")
		}
		return nil, AsError(err)
	}
	if len(raw) == 0 {
		raw = []byte("true")
	}
	return json.RawMessage(raw), nil
}
