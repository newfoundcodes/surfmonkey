package browser

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// callJS evaluates one of the embedded page functions with args and returns
// the raw JSON result. Callers hold the page lock.
func (p *Page) callJS(ctx context.Context, fn string, args any) (json.RawMessage, error) {
	expr, err := jsCall(fn, args)
	if err != nil {
		return nil, NewError(CodeInvalidArgument, "%v", err)
	}
	raw, err := chromedp.Run(ctx, chromedp.Evaluate[[]byte](expr, chromedp.EvalAwaitPromise, chromedp.EvalAsValue))
	if err != nil {
		return nil, AsError(err)
	}
	if len(raw) == 0 {
		return json.RawMessage("null"), nil
	}
	return json.RawMessage(raw), nil
}

// callJSInto evaluates a page function and decodes the result into out.
func (p *Page) callJSInto(ctx context.Context, fn string, args any, out any) error {
	raw, err := p.callJS(ctx, fn, args)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return WrapError(CodeInternal, err, "decode script result")
	}
	return nil
}

// EvaluateOptions configure script evaluation.
type EvaluateOptions struct {
	Expression            string            `json:"expression,omitempty" doc:"JavaScript expression, function or statements to evaluate. Promises are awaited. Required unless scriptId is set." example:"document.title"`
	ScriptID              string            `json:"scriptId,omitempty" doc:"Run a script pre-registered on the server (security.scripts.dir) instead of expression; args apply when the script is a function. Allowed even when client JavaScript is disabled." example:"cookie-banner"`
	Args                  []json.RawMessage `json:"args,omitempty" doc:"Arguments passed to the function when expression is a function."`
	AwaitPromise          *bool             `json:"awaitPromise,omitempty" doc:"Await a returned promise (default true)."`
	Timeout               Millis            `json:"timeout,omitempty" doc:"Evaluation timeout in milliseconds."`
	ReturnByValue         *bool             `json:"returnByValue,omitempty" doc:"Serialize the result to JSON (default true). When false a remote object description is returned."`
	WorldName             string            `json:"world,omitempty" doc:"Evaluate in an isolated world with this name instead of the page's main world."`
	FrameID               string            `json:"frameId,omitempty" doc:"Evaluate inside this frame instead of the main frame."`
	IncludeCommandLineAPI bool              `json:"includeCommandLineApi,omitempty" doc:"Expose the DevTools console API ($, $$, copy, ...)."`
}

// EvaluateResult is the outcome of an evaluation.
type EvaluateResult struct {
	Result      json.RawMessage `json:"result" doc:"JSON encoded result (null for undefined)."`
	Type        string          `json:"type,omitempty" doc:"JavaScript type of the result."`
	Subtype     string          `json:"subtype,omitempty" doc:"JavaScript subtype of the result."`
	Description string          `json:"description,omitempty" doc:"Description of non-serializable results."`
	DurationMs  int64           `json:"durationMs" doc:"Evaluation time."`
}

// Evaluate runs user supplied JavaScript.
func (p *Page) Evaluate(ctx context.Context, o EvaluateOptions) (*EvaluateResult, error) {
	if strings.TrimSpace(o.Expression) == "" {
		return nil, NewError(CodeInvalidArgument, "expression is required")
	}
	if l := p.engine.limits.MaxScriptLength; l > 0 && len(o.Expression) > l {
		return nil, NewError(CodeInvalidArgument, "expression exceeds %d bytes", l)
	}
	var out *EvaluateResult
	err := p.Do(ctx, o.Timeout.Duration(), func(ctx context.Context) error {
		var err error
		out, err = p.evaluate(ctx, o)
		return err
	})
	return out, err
}

// evaluate performs the evaluation. Callers hold the page lock.
func (p *Page) evaluate(ctx context.Context, o EvaluateOptions) (*EvaluateResult, error) {
	start := time.Now()
	p.engine.Stats.Evaluations.Add(1)
	await := o.AwaitPromise == nil || *o.AwaitPromise
	byValue := o.ReturnByValue == nil || *o.ReturnByValue

	expr := o.Expression
	if len(o.Args) > 0 {
		args := make([]string, 0, len(o.Args))
		for _, a := range o.Args {
			args = append(args, string(a))
		}
		expr = "(" + strings.TrimSpace(expr) + ")(" + strings.Join(args, ", ") + ")"
	} else if await {
		expr = wrapUserExpression(expr)
	}
	params := runtime.EvaluateParams{Expression: expr, AwaitPromise: ptr(await), ReturnByValue: ptr(byValue), IncludeCommandLineAPI: ptr(o.IncludeCommandLineAPI), UserGesture: ptr(true)}
	if o.WorldName != "" || o.FrameID != "" {
		ctxID, err := p.isolatedWorld(ctx, o.FrameID, o.WorldName)
		if err != nil {
			return nil, err
		}
		params.ContextID = ctxID
	}
	res, err := call(ctx, p, runtime.Evaluate, params)
	if err != nil {
		return nil, AsError(err)
	}
	if res.ExceptionDetails != nil {
		// Retry statements such as "const x = 1; return x" as a function body.
		if isSyntaxError(res.ExceptionDetails) && len(o.Args) == 0 && !looksLikeFunction(strings.TrimSpace(o.Expression)) {
			params.Expression = "(async () => {\n" + o.Expression + "\n})()"
			res, err = call(ctx, p, runtime.Evaluate, params)
			if err != nil {
				return nil, AsError(err)
			}
		}
		if res.ExceptionDetails != nil {
			return nil, AsError(&chromedp.ExceptionError{ExceptionDetails: res.ExceptionDetails})
		}
	}
	out := &EvaluateResult{DurationMs: time.Since(start).Milliseconds(), Result: json.RawMessage("null")}
	if res.Result != nil {
		out.Type = string(res.Result.Type)
		out.Subtype = string(res.Result.Subtype)
		out.Description = res.Result.Description
		if len(res.Result.Value) > 0 {
			out.Result = json.RawMessage(res.Result.Value)
		} else if res.Result.UnserializableValue != "" {
			b, _ := json.Marshal(string(res.Result.UnserializableValue))
			out.Result = b
		} else if res.Result.ObjectID != "" {
			_, _ = call(ctx, p, runtime.ReleaseObject, runtime.ReleaseObjectParams{ObjectID: res.Result.ObjectID})
		}
	}
	return out, nil
}

func isSyntaxError(d *runtime.ExceptionDetails) bool {
	if d == nil {
		return false
	}
	if d.Exception != nil && (strings.HasPrefix(d.Exception.Description, "SyntaxError") || d.Exception.ClassName == "SyntaxError") {
		return true
	}
	return strings.Contains(d.Text, "SyntaxError")
}

// isolatedWorld returns an execution context for the frame / world name.
func (p *Page) isolatedWorld(ctx context.Context, frameID, world string) (runtime.ExecutionContextID, error) {
	fid := p.frameID
	if frameID != "" {
		fid = cdpFrameID(frameID)
	}
	if world == "" {
		world = "surfmonkey"
	}
	res, err := call(ctx, p, page.CreateIsolatedWorld, page.CreateIsolatedWorldParams{FrameID: fid, WorldName: world, GrantUniveralAccess: ptr(true)})
	if err != nil {
		return 0, WrapError(CodeNotFound, err, "create isolated world for frame %q", frameID)
	}
	return res.ExecutionContextID, nil
}

// CallFunction calls a function declaration with arguments.
func (p *Page) CallFunction(ctx context.Context, declaration string, args []json.RawMessage, timeout time.Duration) (*EvaluateResult, error) {
	if !looksLikeFunction(strings.TrimSpace(declaration)) {
		return nil, NewError(CodeInvalidArgument, "declaration must be a function expression")
	}
	return p.Evaluate(ctx, EvaluateOptions{Expression: declaration, Args: args, Timeout: Millis(timeout.Milliseconds())})
}

// ExposeBindingResult describes an exposed binding.
type ExposeBindingResult struct {
	Name string `json:"name"`
}

// AddBinding exposes window.<name>(payload) which records calls into the console buffer.
func (p *Page) AddBinding(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, " .-()[]{}") {
		return NewError(CodeInvalidArgument, "binding name must be a valid identifier")
	}
	return p.Do(ctx, 0, func(ctx context.Context) error {
		if _, err := call(ctx, p, runtime.AddBinding, runtime.AddBindingParams{Name: name}); err != nil {
			return WrapError(CodeProtocol, err, "add binding")
		}
		return nil
	})
}
