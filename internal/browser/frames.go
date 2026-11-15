package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// frameState caches what the page knows about execution contexts.
type frameState struct {
	// worlds holds the isolated "surfmonkey" world per frame, created on
	// demand for the embedded helper scripts.
	worlds map[cdp.FrameID]runtime.ExecutionContextID
	// mains holds the default (page) world per frame, learned from
	// Runtime.executionContextCreated events; user scripts run there.
	mains map[cdp.FrameID]runtime.ExecutionContextID
	// unique maps context unique ids to numeric ids, because destruction
	// events only carry the former.
	unique map[string]runtime.ExecutionContextID
}

// onExecutionContextCreated records main worlds. Callers hold evMu.
func (p *Page) onExecutionContextCreated(e *runtime.EventExecutionContextCreated) {
	if e.Context == nil || len(e.Context.AuxData) == 0 {
		return
	}
	var aux struct {
		FrameID   string `json:"frameId"`
		IsDefault bool   `json:"isDefault"`
	}
	if err := json.Unmarshal(e.Context.AuxData, &aux); err != nil {
		return
	}
	if p.frames.unique == nil {
		p.frames.unique = map[string]runtime.ExecutionContextID{}
	}
	if e.Context.UniqueID != "" {
		p.frames.unique[e.Context.UniqueID] = e.Context.ID
	}
	if !aux.IsDefault || aux.FrameID == "" {
		return
	}
	if p.frames.mains == nil {
		p.frames.mains = map[cdp.FrameID]runtime.ExecutionContextID{}
	}
	p.frames.mains[cdp.FrameID(aux.FrameID)] = e.Context.ID
}

// onExecutionContextDestroyed forgets a context. Callers hold evMu.
func (p *Page) onExecutionContextDestroyed(uniqueID string) {
	id, ok := p.frames.unique[uniqueID]
	if !ok {
		return
	}
	delete(p.frames.unique, uniqueID)
	for fid, cid := range p.frames.mains {
		if cid == id {
			delete(p.frames.mains, fid)
		}
	}
	for fid, cid := range p.frames.worlds {
		if cid == id {
			delete(p.frames.worlds, fid)
		}
	}
}

// onExecutionContextsCleared forgets everything. Callers hold evMu.
func (p *Page) onExecutionContextsCleared() {
	p.frames.mains = nil
	p.frames.worlds = nil
	p.frames.unique = nil
}

// resolveFrame turns a FrameRef into a frame id. Callers hold the page lock.
func (p *Page) resolveFrame(ctx context.Context, ref FrameRef) (cdp.FrameID, error) {
	switch {
	case ref.FrameID != "" && ref.FrameSelector != "":
		return "", NewError(CodeInvalidArgument, "frameId and frameSelector are mutually exclusive")
	case ref.FrameID != "":
		return cdp.FrameID(ref.FrameID), nil
	case ref.FrameSelector != "":
		return p.frameBySelector(ctx, ref.FrameSelector)
	default:
		return p.frameID, nil
	}
}

// frameBySelector finds the frame owned by the <iframe> matching selector.
// A chain such as "iframe#outer >> iframe#inner" walks into nested frames:
// each time the selector accumulated so far resolves to a frame owner the
// search descends into that frame and continues with the remaining steps,
// so "section.checkout >> iframe >> nth=1" refines before descending.
func (p *Page) frameBySelector(ctx context.Context, selector string) (cdp.FrameID, error) {
	current := p.frameID
	parts := splitSelectorChain(selector)
	acc := ""
	for i, part := range parts {
		if acc == "" {
			acc = part
		} else {
			acc += " >> " + part
		}
		// Filters only narrow the previous step; keep accumulating.
		if i+1 < len(parts) && isFilterStep(parts[i+1]) {
			continue
		}
		obj, err := p.resolveElementObject(ctx, current, acc)
		if err != nil {
			if AsError(err).Code == CodeElementNotFound {
				return "", NewError(CodeElementNotFound, "no element matches %q", selector)
			}
			return "", err
		}
		node, err := call(ctx, p, dom.DescribeNode, dom.DescribeNodeParams{ObjectID: obj.ObjectID})
		_, _ = call(ctx, p, runtime.ReleaseObject, runtime.ReleaseObjectParams{ObjectID: obj.ObjectID})
		if err != nil {
			return "", WrapError(CodeProtocol, err, "describe element %q", acc)
		}
		if node.Node != nil && node.Node.FrameID != "" && node.Node.FrameID != current {
			current = node.Node.FrameID
			acc = ""
			continue
		}
		if i == len(parts)-1 {
			return "", NewError(CodeInvalidArgument, "%q is not an <iframe> or <frame> element", selector)
		}
	}
	if acc != "" {
		return "", NewError(CodeInvalidArgument, "%q is not an <iframe> or <frame> element", selector)
	}
	return current, nil
}

// splitSelectorChain splits a selector on " >> " boundaries outside quotes;
// the shadow-piercing ">>>" combinator is left alone.
func splitSelectorChain(sel string) []string {
	var parts []string
	var cur strings.Builder
	quote := rune(0)
	runes := []rune(sel)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote != 0 {
			cur.WriteRune(r)
			if r == quote && (i == 0 || runes[i-1] != '\\') {
				quote = 0
			}
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
			cur.WriteRune(r)
			continue
		}
		if r == '>' && i+1 < len(runes) && runes[i+1] == '>' && (i+2 >= len(runes) || runes[i+2] != '>') && (i == 0 || runes[i-1] != '>') {
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
			i++
			continue
		}
		cur.WriteRune(r)
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// isFilterStep reports whether a chain step only narrows previous results.
func isFilterStep(step string) bool {
	l := strings.ToLower(strings.TrimSpace(step))
	return strings.HasPrefix(l, "nth=") || strings.HasPrefix(l, "visible=")
}

// frameWorld returns the isolated world used for the embedded helpers in
// frame fid, creating and caching it.
func (p *Page) frameWorld(ctx context.Context, fid cdp.FrameID) (runtime.ExecutionContextID, error) {
	p.evMu.Lock()
	if id, ok := p.frames.worlds[fid]; ok {
		p.evMu.Unlock()
		return id, nil
	}
	p.evMu.Unlock()
	res, err := call(ctx, p, page.CreateIsolatedWorld, page.CreateIsolatedWorldParams{FrameID: fid, WorldName: "surfmonkey", GrantUniveralAccess: ptr(true)})
	if err != nil {
		return 0, WrapError(CodeNotFound, err, "frame %q not found", string(fid))
	}
	p.evMu.Lock()
	if p.frames.worlds == nil {
		p.frames.worlds = map[cdp.FrameID]runtime.ExecutionContextID{}
	}
	p.frames.worlds[fid] = res.ExecutionContextID
	p.evMu.Unlock()
	return res.ExecutionContextID, nil
}

// forgetWorld drops a cached world after it turned out to be gone.
func (p *Page) forgetWorld(fid cdp.FrameID) {
	p.evMu.Lock()
	delete(p.frames.worlds, fid)
	p.evMu.Unlock()
}

// mainWorld returns the page world of a frame when it is known.
func (p *Page) mainWorld(fid cdp.FrameID) (runtime.ExecutionContextID, bool) {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	id, ok := p.frames.mains[fid]
	return id, ok
}

// isStaleContextError recognises evaluations against a context that was
// destroyed by a navigation.
func isStaleContextError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "Cannot find context with specified id") || strings.Contains(msg, "Execution context was destroyed") || strings.Contains(msg, "uniqueContextId not found")
}

// evalRaw runs expr in the given context (0 = main frame's main world) and
// returns the JSON value. Callers hold the page lock.
func (p *Page) evalRaw(ctx context.Context, contextID runtime.ExecutionContextID, expr string) (json.RawMessage, error) {
	params := runtime.EvaluateParams{Expression: expr, AwaitPromise: ptr(true), ReturnByValue: ptr(true), UserGesture: ptr(true)}
	if contextID != 0 {
		params.ContextID = contextID
	}
	res, err := call(ctx, p, runtime.Evaluate, params)
	if err != nil {
		return nil, AsError(err)
	}
	if res.ExceptionDetails != nil {
		return nil, AsError(&chromedp.ExceptionError{ExceptionDetails: res.ExceptionDetails})
	}
	if res.Result == nil || len(res.Result.Value) == 0 {
		return json.RawMessage("null"), nil
	}
	return json.RawMessage(res.Result.Value), nil
}

// callJSFrame evaluates one of the embedded page functions inside the frame
// ref points at (the main frame when empty). Helper scripts always run in
// Surfmonkey's isolated world so page code cannot tamper with them; the
// main frame keeps using the page world for compatibility with scripts the
// request injected earlier.
func (p *Page) callJSFrame(ctx context.Context, ref FrameRef, fn string, args any) (json.RawMessage, error) {
	expr, err := jsCall(fn, args)
	if err != nil {
		return nil, NewError(CodeInvalidArgument, "%v", err)
	}
	if ref.IsMain() {
		return p.evalRaw(ctx, 0, expr)
	}
	fid, err := p.resolveFrame(ctx, ref)
	if err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		world, err := p.frameWorld(ctx, fid)
		if err != nil {
			return nil, err
		}
		raw, err := p.evalRaw(ctx, world, expr)
		if err != nil && isStaleContextError(err) && attempt == 0 {
			p.forgetWorld(fid)
			continue
		}
		return raw, err
	}
	return nil, NewError(CodeInternal, "frame context unavailable")
}

// callJSFrameInto decodes the result of callJSFrame into out.
func (p *Page) callJSFrameInto(ctx context.Context, ref FrameRef, fn string, args any, out any) error {
	raw, err := p.callJSFrame(ctx, ref, fn, args)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return WrapError(CodeInternal, err, "decode script result")
	}
	return nil
}

// resolveElementObject returns the element matching selector in frame fid as
// a remote object (released by the caller).
func (p *Page) resolveElementObject(ctx context.Context, fid cdp.FrameID, selector string) (*runtime.RemoteObject, error) {
	expr, err := jsCall(jsResolveElement, map[string]any{"selector": selector})
	if err != nil {
		return nil, NewError(CodeInvalidArgument, "%v", err)
	}
	params := runtime.EvaluateParams{Expression: expr, AwaitPromise: ptr(true), ReturnByValue: ptr(false), UserGesture: ptr(true)}
	if fid != p.frameID {
		world, err := p.frameWorld(ctx, fid)
		if err != nil {
			return nil, err
		}
		params.ContextID = world
	}
	res, err := call(ctx, p, runtime.Evaluate, params)
	if err != nil {
		return nil, AsError(err)
	}
	if res.ExceptionDetails != nil {
		return nil, AsError(&chromedp.ExceptionError{ExceptionDetails: res.ExceptionDetails})
	}
	if res.Result == nil || res.Result.ObjectID == "" {
		return nil, NewError(CodeElementNotFound, "no element matches %q", selector)
	}
	return res.Result, nil
}

// frameOffset returns where frame fid's viewport origin lies in the main
// frame's viewport, by summing the content-box origins of the owning
// <iframe> elements up the frame tree. Same-process frames only; frames
// rendered by another process report an error.
func (p *Page) frameOffset(ctx context.Context, fid cdp.FrameID) (float64, float64, error) {
	if fid == p.frameID {
		return 0, 0, nil
	}
	tree, err := call(ctx, p, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		return 0, 0, WrapError(CodeProtocol, err, "frame tree")
	}
	parents := map[cdp.FrameID]cdp.FrameID{}
	var walk func(t *page.FrameTree)
	walk = func(t *page.FrameTree) {
		if t == nil || t.Frame == nil {
			return
		}
		for _, c := range t.ChildFrames {
			if c.Frame != nil {
				parents[c.Frame.ID] = t.Frame.ID
			}
			walk(c)
		}
	}
	walk(tree.FrameTree)
	var dx, dy float64
	current := fid
	for depth := 0; current != p.frameID; depth++ {
		if depth > 32 {
			return 0, 0, NewError(CodeInternal, "frame tree too deep")
		}
		parent, ok := parents[current]
		if !ok {
			return 0, 0, NewError(CodeNotFound, "frame %q is not part of this page (frames rendered by another process cannot be targeted)", string(current))
		}
		owner, err := call(ctx, p, dom.GetFrameOwner, dom.GetFrameOwnerParams{FrameID: current})
		if err != nil {
			return 0, 0, WrapError(CodeNotFound, err, "owner of frame %q", string(current))
		}
		resolveParams := dom.ResolveNodeParams{BackendNodeID: owner.BackendNodeID}
		if parent != p.frameID {
			world, err := p.frameWorld(ctx, parent)
			if err != nil {
				return 0, 0, err
			}
			resolveParams.ExecutionContextID = world
		}
		obj, err := call(ctx, p, dom.ResolveNode, resolveParams)
		if err != nil || obj.Object == nil {
			return 0, 0, WrapError(CodeProtocol, err, "resolve iframe element")
		}
		res, err := call(ctx, p, runtime.CallFunctionOn, runtime.CallFunctionOnParams{FunctionDeclaration: jsFrameOffset, ObjectID: obj.Object.ObjectID, ReturnByValue: ptr(true)})
		_, _ = call(ctx, p, runtime.ReleaseObject, runtime.ReleaseObjectParams{ObjectID: obj.Object.ObjectID})
		if err != nil {
			return 0, 0, WrapError(CodeProtocol, err, "iframe position")
		}
		if res.ExceptionDetails != nil {
			return 0, 0, AsError(&chromedp.ExceptionError{ExceptionDetails: res.ExceptionDetails})
		}
		var off struct{ X, Y float64 }
		if res.Result != nil && len(res.Result.Value) > 0 {
			if err := json.Unmarshal(res.Result.Value, &off); err != nil {
				return 0, 0, WrapError(CodeInternal, err, "decode iframe position")
			}
		}
		dx += off.X
		dy += off.Y
		current = parent
	}
	return dx, dy, nil
}

// elementRectIn returns the box of the first element matching ref, with the
// viewport coordinates translated into the main frame's viewport so mouse
// and touch events can target elements inside frames.
func (p *Page) elementRectIn(ctx context.Context, ref ElementRef, scroll bool) (*elementRect, error) {
	if strings.TrimSpace(ref.Selector) == "" {
		return nil, NewError(CodeInvalidArgument, "selector is required")
	}
	raw, err := p.callJSFrame(ctx, ref.FrameRef, jsElementRect, map[string]any{"selector": ref.Selector, "scrollIntoView": scroll})
	if err != nil {
		return nil, err
	}
	if string(raw) == "null" {
		return nil, NewError(CodeElementNotFound, "no element matches %q", ref.Selector)
	}
	var r struct {
		X, Y, Width, Height float64
		ViewportX           float64 `json:"viewportX"`
		ViewportY           float64 `json:"viewportY"`
		Visible             bool
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, WrapError(CodeInternal, err, "decode element rect")
	}
	out := &elementRect{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height, ViewportX: r.ViewportX, ViewportY: r.ViewportY, Visible: r.Visible}
	if ref.IsMain() {
		return out, nil
	}
	fid, err := p.resolveFrame(ctx, ref.FrameRef)
	if err != nil {
		return nil, err
	}
	dx, dy, err := p.frameOffset(ctx, fid)
	if err != nil {
		return nil, err
	}
	out.ViewportX += dx
	out.ViewportY += dy
	// Page coordinates are the main frame's scroll offset plus the viewport
	// position (the frame's own scroll offset is already folded in).
	var scrollPos struct{ X, Y float64 }
	if err := p.callJSFrameInto(ctx, FrameRef{}, "(() => ({ x: window.scrollX, y: window.scrollY }))", nil, &scrollPos); err == nil {
		out.X = out.ViewportX + scrollPos.X
		out.Y = out.ViewportY + scrollPos.Y
	}
	return out, nil
}

// waitElementState blocks until the element matching ref is in state. The
// polling runs inside the page; the remaining context deadline bounds it.
func (p *Page) waitElementState(ctx context.Context, ref ElementRef, state string) error {
	if strings.TrimSpace(ref.Selector) == "" {
		return NewError(CodeInvalidArgument, "selector is required")
	}
	timeoutMs := int64(30000)
	if dl, ok := ctx.Deadline(); ok {
		remaining := time.Until(dl).Milliseconds() - 100
		if remaining < 50 {
			remaining = 50
		}
		timeoutMs = remaining
	}
	var out struct{ Found bool }
	err := p.callJSFrameInto(ctx, ref.FrameRef, jsWaitState, map[string]any{"selector": ref.Selector, "state": strings.ToLower(state), "timeoutMs": timeoutMs}, &out)
	if err != nil {
		return classifyWaitError(ctx, err, "selector "+ref.Selector)
	}
	return nil
}

// classifyWaitError maps in-page timeouts and canceled contexts to the
// usual wait errors.
func classifyWaitError(ctx context.Context, err error, what string) error {
	if ctx.Err() != nil {
		return waitErr(ctx, what)
	}
	var be *Error
	if errors.As(err, &be) && be.Code == CodeTimeout {
		return NewError(CodeTimeout, "timed out waiting for %s", what)
	}
	return err
}
