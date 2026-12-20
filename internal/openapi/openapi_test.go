package openapi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

type nested struct {
	Width  int     `json:"width" doc:"Width." min:"1" max:"100"`
	Height *int    `json:"height,omitempty" doc:"Height."`
	Ratio  float64 `json:"ratio,omitempty" example:"1.5"`
}

type embedded struct {
	Common string `json:"common" doc:"Common field."`
}

type sample struct {
	embedded
	Name   string            `json:"name" doc:"The name." example:"demo"`
	Mode   string            `json:"mode,omitempty" enum:"a,b,c" default:"a"`
	Tags   []string          `json:"tags,omitempty" doc:"Tags."`
	Nested *nested           `json:"nested,omitempty" doc:"Nested object."`
	Items  []nested          `json:"items,omitempty"`
	Meta   map[string]string `json:"meta,omitempty"`
	Raw    json.RawMessage   `json:"raw,omitempty"`
	When   time.Time         `json:"when"`
	Data   []byte            `json:"data,omitempty"`
	Any    any               `json:"any,omitempty"`
	Hidden string            `json:"-"`
	Levels []string          `json:"levels,omitempty" enum:"low,high"`
}

func TestOrderedMapKeepsOrder(t *testing.T) {
	m := NewOrderedMap[int]()
	m.Set("zeta", 1)
	m.Set("alpha", 2)
	m.Set("zeta", 3)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"zeta":3,"alpha":2}` {
		t.Fatalf("unexpected json %s", b)
	}
	var back OrderedMap[int]
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Keys(), []string{"zeta", "alpha"}) {
		t.Fatalf("round trip keys %v", back.Keys())
	}
	empty := NewOrderedMap[int]()
	if b, _ := json.Marshal(empty); string(b) != "{}" {
		t.Fatalf("empty map should marshal to {} got %s", b)
	}
}

func TestSchemaGeneration(t *testing.T) {
	g := NewGenerator()
	ref := g.SchemaOf(sample{})
	if ref.Ref != "#/components/schemas/sample" {
		t.Fatalf("expected a reference, got %+v", ref)
	}
	s, ok := g.Components.Get("sample")
	if !ok || s == nil {
		t.Fatal("component not registered")
	}
	keys := s.Properties.Keys()
	want := []string{"common", "name", "mode", "tags", "nested", "items", "meta", "raw", "when", "data", "any", "levels"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("property order %v, want %v", keys, want)
	}
	if !reflect.DeepEqual(s.Required, []string{"common", "name", "when"}) {
		t.Fatalf("required %v", s.Required)
	}
	name, _ := s.Properties.Get("name")
	if name.Type != "string" || name.Description != "The name." || name.Example != "demo" {
		t.Fatalf("name schema %+v", name)
	}
	mode, _ := s.Properties.Get("mode")
	if len(mode.Enum) != 3 || mode.Default != "a" {
		t.Fatalf("mode schema %+v", mode)
	}
	levels, _ := s.Properties.Get("levels")
	if levels.Type != "array" || levels.Items == nil || len(levels.Items.Enum) != 2 {
		t.Fatalf("levels schema %+v", levels)
	}
	nestedProp, _ := s.Properties.Get("nested")
	if len(nestedProp.AllOf) != 1 || nestedProp.AllOf[0].Ref != "#/components/schemas/nested" || nestedProp.Description != "Nested object." {
		t.Fatalf("nested schema %+v", nestedProp)
	}
	n, _ := g.Components.Get("nested")
	w, _ := n.Properties.Get("width")
	if w.Minimum == nil || *w.Minimum != 1 || w.Maximum == nil || *w.Maximum != 100 {
		t.Fatalf("width bounds %+v", w)
	}
	when, _ := s.Properties.Get("when")
	if when.Format != "date-time" {
		t.Fatalf("time schema %+v", when)
	}
	data, _ := s.Properties.Get("data")
	if data.ContentEncoding != "base64" {
		t.Fatalf("bytes schema %+v", data)
	}
	meta, _ := s.Properties.Get("meta")
	if meta.Type != "object" {
		t.Fatalf("map schema %+v", meta)
	}
	if _, hidden := s.Properties.Get("Hidden"); hidden {
		t.Fatal("ignored field leaked")
	}
}

func TestSchemaRecursion(t *testing.T) {
	type node struct {
		Name     string  `json:"name"`
		Children []*node `json:"children,omitempty"`
	}
	g := NewGenerator()
	ref := g.SchemaOf(node{})
	if ref.Ref == "" {
		t.Fatal("expected ref")
	}
	s, _ := g.Components.Get("node")
	children, _ := s.Properties.Get("children")
	if children.Items == nil || children.Items.Ref != "#/components/schemas/node" {
		t.Fatalf("recursive items %+v", children)
	}
}

func TestRegister(t *testing.T) {
	g := NewGenerator()
	type params struct {
		Selector string `json:"selector"`
	}
	ref := g.Register("StepFocusParams", params{})
	if ref.Ref != "#/components/schemas/StepFocusParams" {
		t.Fatalf("ref %+v", ref)
	}
	if _, ok := g.Components.Get("StepFocusParams"); !ok {
		t.Fatal("not registered")
	}
}

func TestTypesGiveTheGoTypeBehindEachSchema(t *testing.T) {
	g := NewGenerator()
	// Two types that are called alike get two names, and each name leads back to its own type.
	first := func() any {
		type item struct {
			A string `json:"a" doc:"A."`
		}
		return item{}
	}()
	second := func() any {
		type item struct {
			B string `json:"b" doc:"B."`
		}
		return item{}
	}()
	type params struct {
		Selector string `json:"selector" doc:"Selector."`
	}
	for _, v := range []any{sample{}, first, second} {
		ref := g.SchemaOf(v)
		name := strings.TrimPrefix(ref.Ref, "#/components/schemas/")
		if got := g.Types()[name]; got != reflect.TypeOf(v) {
			t.Errorf("schema %q is of %v, not of %v", name, got, reflect.TypeOf(v))
		}
	}
	if a, b := g.SchemaOf(first).Ref, g.SchemaOf(second).Ref; a == b {
		t.Fatalf("two types called alike share the schema %s", a)
	}
	// A type that a schema of the sample refers to is behind its schema too.
	if got := g.Types()["nested"]; got != reflect.TypeOf(nested{}) {
		t.Errorf("the schema of a nested type is of %v", got)
	}
	// A type that Register named is behind the name that it was given, also when it was handed over as a pointer,
	// and registering it does not turn the name of the type into the registered one.
	g.Register("StepFocusParams", &params{})
	if got := g.Types()["StepFocusParams"]; got != reflect.TypeOf(params{}) {
		t.Errorf("a registered schema is of %v", got)
	}
	if ref := g.SchemaOf(params{}).Ref; ref != "#/components/schemas/params" {
		t.Errorf("a registered type is referred to as %s afterwards", ref)
	}
	// Every component that the generator made is accounted for.
	types := g.Types()
	for _, name := range g.Components.Keys() {
		if _, ok := types[name]; !ok {
			t.Errorf("the schema %q has no type", name)
		}
	}
	// What is handed back is a copy.
	delete(types, "sample")
	if _, ok := g.Types()["sample"]; !ok {
		t.Error("the caller changed the types of the generator")
	}
	// A generator that was not made by NewGenerator can register too.
	bare := &Generator{Components: NewOrderedMap[*Schema](), names: map[reflect.Type]string{}, inflight: map[reflect.Type]bool{}}
	bare.Register("StepBareParams", params{})
	if got := bare.Types()["StepBareParams"]; got != reflect.TypeOf(params{}) {
		t.Errorf("a registered schema of a bare generator is of %v", got)
	}
}

type problem struct {
	Code   string `json:"code"`
	Status int    `json:"status"`
}

type body struct {
	URL string `json:"url" doc:"Target."`
}

type result struct {
	OK bool `json:"ok"`
}

func TestBuilder(t *testing.T) {
	b := NewBuilder(Info{Title: "T", Version: "1"}, problem{})
	b.Tag("Things", "Things.")
	err := b.Add("POST", "/api/v1/things/{id}", Op{ID: "createThing", Summary: "Create", Tags: []string{"Things"}, Request: body{}, Heavy: true,
		Params:    []Param{{Name: "verbose", Type: "boolean", Description: "More output."}, {Name: "id", In: "path", Description: "Thing id."}},
		Responses: []Resp{{Status: 201, Description: "Created.", Body: result{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Add("GET", "/api/v1/things/{id}", Op{ID: "getThing", Tags: []string{"Things"}, NoAuth: true, Responses: []Resp{{Status: 200, Description: "Thing.", Body: result{}}}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Add("GET", "/binary", Op{ID: "bin", SSE: false, Responses: []Resp{{Status: 200, Binary: true, BinaryTypes: []string{"image/png"}, Body: result{}}}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Add("GET", "/events", Op{ID: "events", SSE: true}); err != nil {
		t.Fatal(err)
	}
	if err := b.Add("GET", "/dup", Op{ID: "getThing"}); err == nil {
		t.Fatal("duplicate operation id must fail")
	}
	spec := b.Finish()
	js, err := spec.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(js, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["openapi"] != "3.1.0" {
		t.Fatal("version")
	}
	paths := doc["paths"].(map[string]any)
	item := paths["/api/v1/things/{id}"].(map[string]any)
	post := item["post"].(map[string]any)
	params := post["parameters"].([]any)
	if len(params) != 2 {
		t.Fatalf("expected path + query params, got %d", len(params))
	}
	first := params[0].(map[string]any)
	if first["name"] != "id" || first["in"] != "path" || first["required"] != true || first["description"] != "Thing id." {
		t.Fatalf("path param %+v", first)
	}
	responses := post["responses"].(map[string]any)
	for _, code := range []string{"201", "400", "401", "404", "413", "429", "500", "502", "503", "504"} {
		if _, ok := responses[code]; !ok {
			t.Errorf("missing response %s", code)
		}
	}
	// No page is named and the request carries no script: nothing to conflict with, nothing that can throw.
	for _, code := range []string{"409", "422"} {
		if _, ok := responses[code]; ok {
			t.Errorf("response %s is listed for an operation that cannot send it", code)
		}
	}
	if ext := post["x-surfmonkey-browser-slot"]; ext != true {
		t.Fatalf("extension missing: %v", ext)
	}
	get := item["get"].(map[string]any)
	sec := get["security"].([]any)
	if len(sec) != 1 || len(sec[0].(map[string]any)) != 0 {
		t.Fatalf("public security %v", sec)
	}
	bin := paths["/binary"].(map[string]any)["get"].(map[string]any)["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)
	for _, ct := range []string{"image/png", "text/plain", "application/json"} {
		if _, ok := bin[ct]; !ok {
			t.Errorf("binary content missing %s", ct)
		}
	}
	events := paths["/events"].(map[string]any)["get"].(map[string]any)
	ev := events["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)
	if _, ok := ev["text/event-stream"]; !ok {
		t.Fatal("sse content type missing")
	}
	if events["x-surfmonkey-sse"] != true {
		t.Fatalf("a stream carries x-surfmonkey-sse, got %v", events["x-surfmonkey-sse"])
	}
	if _, ok := paths["/binary"].(map[string]any)["get"].(map[string]any)["x-surfmonkey-sse"]; ok {
		t.Fatal("only streams carry x-surfmonkey-sse")
	}
	st := spec.Stats()
	if st.Paths != 3 || st.Operations != 4 || st.Tags != 1 {
		t.Fatalf("stats %+v", st)
	}
	yml, err := spec.YAML()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(yml), "openapi: 3.1.0") {
		t.Fatalf("yaml should keep key order, got %q", string(yml)[:40])
	}
}

func TestParseLiteral(t *testing.T) {
	if v := parseLiteral("true", reflect.TypeOf(false)); v != true {
		t.Fatal("bool")
	}
	if v := parseLiteral("42", reflect.TypeOf(0)); v != int64(42) {
		t.Fatal("int")
	}
	if v := parseLiteral("1.5", reflect.TypeOf(0.0)); v != 1.5 {
		t.Fatal("float")
	}
	if v := parseLiteral(`{"a":1}`, reflect.TypeOf(map[string]string{})); v.(map[string]any)["a"] != float64(1) {
		t.Fatal("json")
	}
	if v := parseLiteral("x", reflect.TypeOf("")); v != "x" {
		t.Fatal("string")
	}
}

type scripted struct {
	Embedded
	URL string `json:"url"`
}

type Embedded struct {
	WaitForFunction string `json:"waitForFunction,omitempty"`
}

type withSteps struct {
	Steps []string `json:"steps"`
}

// A mouse move that is cut into steps runs nothing of the caller's.
type withStepCount struct {
	Steps int `json:"steps"`
}

// A status is listed for the operations that can send it: a conflict for what is asked of a page, a thrown
// script for a request that carries one.
func TestDefaultStatusesFollowWhatAnOperationCanDo(t *testing.T) {
	b := NewBuilder(Info{Title: "T", Version: "1"}, problem{})
	ok := []Resp{{Status: 200, Description: "Done.", Body: result{}}}
	add := func(method, path string, op Op) {
		t.Helper()
		op.Responses = ok
		if err := b.Add(method, path, op); err != nil {
			t.Fatal(err)
		}
	}
	add("POST", "/api/v1/sessions/{sessionId}/pages/{pageId}/click", Op{ID: "click", Request: body{}, Heavy: true})
	add("POST", "/api/v1/sessions/{sessionId}/pages/{pageId}/navigate", Op{ID: "navigate", Request: scripted{}, Heavy: true, Upstream: true})
	add("POST", "/api/v1/sessions/{sessionId}/pages/{pageId}/actions", Op{ID: "actions", Request: withSteps{}, Heavy: true})
	add("POST", "/api/v1/sessions/{sessionId}/pages/{pageId}/mouse", Op{ID: "mouse", Request: withStepCount{}, Heavy: true})
	add("GET", "/api/v1/sessions/{sessionId}", Op{ID: "session"})
	add("GET", "/api/v1/sessions/{sessionId}/cookies", Op{ID: "cookies", Browser: true})
	add("GET", "/api/v1/sessions/{sessionId}/pages/{pageId}/url", Op{ID: "url"})
	add("POST", "/api/v1/shot", Op{ID: "shot", Request: body{}, Heavy: true})
	add("POST", "/api/v1/eval", Op{ID: "eval", Request: scripted{}, Heavy: true})
	spec := b.Finish()
	js, err := spec.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]any `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(js, &doc); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, path string
		has, lacks   []string
	}{
		{"post", "/api/v1/sessions/{sessionId}/pages/{pageId}/click", []string{"409", "504", "404"}, []string{"422", "502"}},
		{"post", "/api/v1/sessions/{sessionId}/pages/{pageId}/navigate", []string{"409", "422", "502", "504"}, nil},
		{"post", "/api/v1/sessions/{sessionId}/pages/{pageId}/actions", []string{"409", "422"}, nil},
		{"post", "/api/v1/sessions/{sessionId}/pages/{pageId}/mouse", []string{"409"}, []string{"422"}},
		{"get", "/api/v1/sessions/{sessionId}", []string{"504"}, []string{"409", "422", "503"}},
		{"get", "/api/v1/sessions/{sessionId}/cookies", []string{"409", "503", "504"}, []string{"422"}},
		{"get", "/api/v1/sessions/{sessionId}/pages/{pageId}/url", []string{"409"}, []string{"422"}},
		{"post", "/api/v1/shot", []string{"502"}, []string{"409", "422"}},
		{"post", "/api/v1/eval", []string{"422"}, []string{"409"}},
	} {
		got := doc.Paths[c.path][c.method].Responses
		for _, code := range c.has {
			if _, ok := got[code]; !ok {
				t.Errorf("%s %s: %s is not listed", c.method, c.path, code)
			}
		}
		for _, code := range c.lacks {
			if _, ok := got[code]; ok {
				t.Errorf("%s %s: %s is listed for an operation that cannot send it", c.method, c.path, code)
			}
		}
	}
}
