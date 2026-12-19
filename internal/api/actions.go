package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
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

// stepDomains lists the step types by domain. Each domain is defined in its own file, actions_<domain>.go.
var stepDomains = []struct {
	name  string
	steps func() []*stepDef
}{
	{"navigation", navigationSteps},
	{"input", inputSteps},
	{"dom", domSteps},
	{"emulation", emulationSteps},
	{"network", networkSteps},
	{"scripting", scriptingSteps},
}

// stepDefs is the catalogue of step types.
func (s *Server) stepDefs() map[string]*stepDef {
	out := make(map[string]*stepDef)
	for _, domain := range stepDomains {
		for _, d := range domain.steps() {
			out[d.Name] = d
		}
	}
	return out
}

func selectorStep(fn func(ctx context.Context, p *browser.Page, sel browser.ElementRef) (any, error)) func(context.Context, *Server, *browser.Page, json.RawMessage, time.Duration) (any, error) {
	return func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
		o, err := decodeStep[SelectorParams](raw)
		if err != nil {
			return nil, err
		}
		return fn(ctx, p, o.Ref())
	}
}

func hideStep(mode string) func(context.Context, *Server, *browser.Page, json.RawMessage, time.Duration) (any, error) {
	return func(ctx context.Context, s *Server, p *browser.Page, raw json.RawMessage, timeout time.Duration) (any, error) {
		o, err := decodeStep[SelectorsParams](raw)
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

// stepFailure is the error of a run that stopped at step i, because of the problem p. It answers with the
// status of that problem, and not with one of its own: a step that timed out is a 504 and one whose element
// is not there a 404, so a client that retries on a status keeps doing so for a sequence of steps.
func stepFailure(i int, typ string, p *Problem) *APIError {
	return Errorf(p.Status, "step_failed", "step %d (%s) failed: %s", i, typ, p.Detail).WithDetails(map[string]any{"step": i, "type": typ, "error": p})
}

// errorOfAnswer is the error that an answer with an error status stands for, for the callers that run
// an operation on behalf of another request (a job, a message of the websocket) and see only its answer.
// Operations answer an error with a problem document, except those that run steps: their answer is the
// document of the run, and what failed is one of its steps.
func errorOfAnswer(status int, body []byte) *APIError {
	var p Problem
	if json.Unmarshal(body, &p) == nil && p.Code != "" {
		return Errorf(p.Status, p.Code, "%s", p.Detail).WithDetails(p.Details)
	}
	var run AutomateResponse
	if json.Unmarshal(body, &run) == nil {
		for _, st := range run.Steps {
			if st.Error != nil {
				return stepFailure(st.Index, st.Type, st.Error)
			}
		}
	}
	return Errorf(http.StatusInternalServerError, browser.CodeInternal, "the operation answered %d without saying why", status)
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
				failed = stepFailure(i, st.Type, res.Error)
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
