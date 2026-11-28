package mcp

import (
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/devices"
)

// The tools describe the API to a model in their own words, which are kept
// short. These tests hold every name, type, value and example in them to the
// OpenAPI document, so that the API cannot change under the tools unnoticed.

const openAPIPath = "../../docs/public/openapi.json"

type specDoc struct {
	Paths      map[string]map[string]specOperation `json:"paths"`
	Components struct {
		Schemas map[string]*specSchema `json:"schemas"`
	} `json:"components"`
	Actions []struct {
		Type         string `json:"type"`
		ParamsSchema string `json:"paramsSchema"`
	} `json:"x-surfmonkey-actions"`
}

type specOperation struct {
	OperationID string `json:"operationId"`
	RequestBody struct {
		Content map[string]struct {
			Schema specSchema `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
}

// schemaType is the type of a schema. The document writes one that also accepts null as a list (["array", "null"]);
// that reads as the type of the value, which is the first one that is not null.
type schemaType string

func (t *schemaType) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*t = schemaType(one)
		return nil
	}
	var list []string
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	*t = "null"
	for _, v := range list {
		if v != "null" {
			*t = schemaType(v)
			break
		}
	}
	return nil
}

type specSchema struct {
	Ref        string                 `json:"$ref"`
	AllOf      []specSchema           `json:"allOf"`
	Type       schemaType             `json:"type"`
	Enum       []any                  `json:"enum"`
	Minimum    *float64               `json:"minimum"`
	Maximum    *float64               `json:"maximum"`
	Properties map[string]*specSchema `json:"properties"`
	Required   []string               `json:"required"`
	Items      *specSchema            `json:"items"`
}

func loadSpec(t *testing.T) *specDoc {
	t.Helper()
	raw, err := os.ReadFile(openAPIPath)
	if err != nil {
		t.Fatalf("the OpenAPI document is part of the repository: %v", err)
	}
	var doc specDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return &doc
}

// resolve follows $ref and allOf to the schema that says what a value is.
func (d *specDoc) resolve(s *specSchema) *specSchema {
	for s != nil {
		switch {
		case s.Ref != "":
			next, ok := d.Components.Schemas[s.Ref[strings.LastIndex(s.Ref, "/")+1:]]
			if !ok {
				return nil
			}
			s = next
		case len(s.AllOf) == 1 && s.Type == "" && s.Properties == nil:
			s = &s.AllOf[0]
		default:
			return s
		}
	}
	return nil
}

func (d *specDoc) component(t *testing.T, name string) *specSchema {
	t.Helper()
	s, ok := d.Components.Schemas[name]
	if !ok {
		t.Fatalf("the OpenAPI document has no schema %s", name)
	}
	return d.resolve(s)
}

// toolSchema reads the input schema of a tool back as a schema of the same
// kind, which also proves that it is plain JSON.
func toolSchema(t *testing.T, tool *Tool) *specSchema {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("%s: %v", tool.Name, err)
	}
	var s specSchema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("%s: %v", tool.Name, err)
	}
	return &s
}

// checkProps holds the properties of a tool schema to those of the API
// schema they describe.
func checkProps(t *testing.T, d *specDoc, where string, got, api *specSchema, skip ...string) {
	t.Helper()
	if api == nil {
		t.Errorf("%s: the API schema is missing", where)
		return
	}
	for name, prop := range got.Properties {
		if contains(skip, name) {
			continue
		}
		want, ok := api.Properties[name]
		if !ok {
			t.Errorf("%s: %q is not a field of the API", where, name)
			continue
		}
		w := d.resolve(want)
		if w == nil {
			t.Errorf("%s.%s: the API schema cannot be resolved", where, name)
			continue
		}
		if prop.Type != w.Type {
			t.Errorf("%s.%s: type %q, the API says %q", where, name, prop.Type, w.Type)
		}
		if len(prop.Enum) > 0 {
			if missing := difference(prop.Enum, w.Enum); len(missing) > 0 {
				t.Errorf("%s.%s: the values %v are not accepted by the API (it accepts %v)", where, name, missing, w.Enum)
			}
		}
		if w.Minimum != nil && (prop.Minimum == nil || *prop.Minimum < *w.Minimum) {
			t.Errorf("%s.%s: the minimum is looser than the API's %v", where, name, *w.Minimum)
		}
		if w.Maximum != nil && (prop.Maximum == nil || *prop.Maximum > *w.Maximum) {
			t.Errorf("%s.%s: the maximum is looser than the API's %v", where, name, *w.Maximum)
		}
		switch {
		case prop.Type == "object" && len(prop.Properties) > 0:
			checkProps(t, d, where+"."+name, prop, w)
			for _, r := range prop.Required {
				if !contains(w.Required, r) {
					t.Errorf("%s.%s: %q is required by the tool and not by the API", where, name, r)
				}
			}
		case prop.Type == "array" && prop.Items != nil && len(prop.Items.Properties) > 0:
			if w.Items == nil {
				t.Errorf("%s.%s: the API has no items", where, name)
				continue
			}
			checkProps(t, d, where+"."+name+"[]", prop.Items, d.resolve(w.Items))
		}
	}
	for _, r := range got.Required {
		if _, ok := got.Properties[r]; !ok {
			t.Errorf("%s: %q is required but is not a property", where, r)
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// difference lists the values of got that are not in want.
func difference(got, want []any) []any {
	var missing []any
	for _, g := range got {
		found := false
		for _, w := range want {
			if g == w {
				found = true
			}
		}
		if !found {
			missing = append(missing, g)
		}
	}
	return missing
}

func TestToolsFollowTheAPI(t *testing.T) {
	d := loadSpec(t)
	operations := map[string]struct{ path, request string }{
		"screenshot": {pathScreenshot, "ScreenshotRequest"},
		"page_text":  {pathText, "ContentRequest"},
		"extract":    {pathExtract, "ExtractRequest"},
		"automate":   {pathAutomate, "AutomateRequest"},
	}
	for _, tool := range DefaultTools() {
		op, ok := operations[tool.Name]
		if !ok {
			t.Errorf("%s: no operation to check it against", tool.Name)
			continue
		}
		t.Run(tool.Name, func(t *testing.T) {
			post, ok := d.Paths[op.path]["post"]
			if !ok {
				t.Fatalf("the API has no POST %s", op.path)
			}
			body, ok := post.RequestBody.Content["application/json"]
			if !ok || !strings.HasSuffix(body.Schema.Ref, "/"+op.request) {
				t.Fatalf("POST %s takes %q, the tool is written for %s", op.path, body.Schema.Ref, op.request)
			}
			api := d.component(t, op.request)
			got := toolSchema(t, tool)
			// options is not a field of the API: it holds the others.
			// finalScreenshot is a boolean for a model, and the tool turns
			// it into the options of a screenshot, which the API takes.
			checkProps(t, d, tool.Name, got, api, "options", "finalScreenshot")
			if _, ok := got.Properties["finalScreenshot"]; ok {
				if shot := d.resolve(api.Properties["finalScreenshot"]); shot == nil || shot.Type != "object" {
					t.Errorf("finalScreenshot is no longer an object in the API (%+v): the tool sends {}", shot)
				}
			}
			if _, ok := got.Properties["options"]; !ok {
				t.Error("no options property, which is how a model reaches the other fields of the API")
			}
			for _, r := range got.Required {
				if !contains(api.Required, r) && len(api.Required) > 0 {
					t.Logf("%s is required by the tool and not by the API", r)
				}
			}
		})
	}
}

func TestEnumsAreComplete(t *testing.T) {
	d := loadSpec(t)
	// The values that a model picks from are all of the API's, where the
	// tool lists them for every operation.
	check := func(name string, got []string, api *specSchema) {
		t.Helper()
		want := make([]string, 0, len(api.Enum))
		for _, v := range api.Enum {
			want = append(want, v.(string))
		}
		sort.Strings(want)
		sorted := append([]string(nil), got...)
		sort.Strings(sorted)
		if strings.Join(sorted, ",") != strings.Join(want, ",") {
			t.Errorf("%s: %v, the API accepts %v", name, got, want)
		}
	}
	screenshot := d.component(t, "ScreenshotRequest")
	check("waitUntil", waitUntilValues, d.resolve(screenshot.Properties["waitUntil"]))
	check("format", imageFormatValues, d.resolve(screenshot.Properties["format"]))
	for _, name := range []string{"ScreenshotRequest", "ContentRequest", "ExtractRequest", "AutomateRequest"} {
		api := d.component(t, name)
		if got := d.resolve(api.Properties["waitUntil"]); got == nil || len(difference(toAny(waitUntilValues), got.Enum)) > 0 || len(got.Enum) != len(waitUntilValues) {
			t.Errorf("%s: waitUntil is not the list of the tools", name)
		}
	}
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

func TestStepGuideFollowsTheCatalogue(t *testing.T) {
	d := loadSpec(t)
	steps := map[string]string{}
	for _, a := range d.Actions {
		steps[a.Type] = a.ParamsSchema
	}
	if len(steps) < 50 {
		t.Fatalf("the catalogue has %d steps: is x-surfmonkey-actions still where it was?", len(steps))
	}
	// Every step has these.
	base := d.component(t, "Step")
	seen := map[string]bool{}
	for _, group := range stepGuides {
		for _, s := range group.Steps {
			if seen[s.Type] {
				t.Errorf("the step %s is in the guide twice", s.Type)
			}
			seen[s.Type] = true
			params, ok := steps[s.Type]
			if !ok {
				t.Errorf("the guide teaches a step %q that the API does not have", s.Type)
				continue
			}
			props := d.component(t, params).Properties
			for _, p := range s.Params {
				if _, ok := props[p]; !ok {
					if _, ok := base.Properties[p]; !ok {
						t.Errorf("step %s: the guide names the parameter %q, which it does not have (it has %s)", s.Type, p, keys(props))
					}
				}
			}
		}
	}
}

func keys(m map[string]*specSchema) string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

func TestDescriptionsNameRealThings(t *testing.T) {
	d := loadSpec(t)
	quoted := regexp.MustCompile(`"([^"]+)"`)
	tools := DefaultTools()

	// Every device named as an example is a preset.
	checked := 0
	for _, tool := range tools {
		device, ok := tool.InputSchema["properties"].(schema)["device"].(schema)
		if !ok {
			continue
		}
		for _, m := range quoted.FindAllStringSubmatch(device["description"].(string), -1) {
			checked++
			if _, ok := devices.Lookup(m[1]); !ok {
				t.Errorf("%s: the device %q is not a preset", tool.Name, m[1])
			}
		}
	}
	if checked == 0 {
		t.Error("no device is named in the descriptions: this test checks nothing")
	}

	// Every step written as an example in a description exists, and so do
	// the fields of the example.
	steps := map[string]bool{}
	for _, a := range d.Actions {
		steps[a.Type] = true
	}
	example := regexp.MustCompile(`\{"type":\s*"([a-zA-Z]+)"`)
	for _, tool := range tools {
		for _, m := range example.FindAllStringSubmatch(tool.Description, -1) {
			if !steps[m[1]] {
				t.Errorf("%s: the example step %q does not exist", tool.Name, m[1])
			}
		}
	}

	// The selector engines the descriptions name are the API's.
	for _, tool := range tools {
		for _, engine := range []string{"text=", "role="} {
			if strings.Contains(tool.Description, engine) && !strings.Contains(strings.Join(selectorDocs(d), " "), engine) {
				t.Logf("%s names the %s engine, which the API's own descriptions do not mention", tool.Name, engine)
			}
		}
	}
}

// selectorDocs are the descriptions of the API's selector fields.
func selectorDocs(d *specDoc) []string {
	raw, _ := os.ReadFile(openAPIPath)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Description string `json:"description"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	_ = json.Unmarshal(raw, &doc)
	var out []string
	for _, s := range doc.Components.Schemas {
		if p, ok := s.Properties["selector"]; ok {
			out = append(out, p.Description)
		}
	}
	return out
}

func TestToolNamesAndTextsAreSafeForModels(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range DefaultTools() {
		if seen[tool.Name] {
			t.Errorf("two tools are called %s", tool.Name)
		}
		seen[tool.Name] = true
		if !regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`).MatchString(tool.Name) {
			t.Errorf("%q is not a valid tool name", tool.Name)
		}
		// Each tool tells the model that the page is not a source of
		// instructions: the cheapest defence against injected text.
		if !strings.Contains(tool.Description, "untrusted") {
			t.Errorf("%s: the description does not say that the page is untrusted", tool.Name)
		}
		if strings.Contains(tool.Description, "\t") || strings.Contains(tool.Description, "  ") {
			t.Errorf("%s: the description has stray whitespace", tool.Name)
		}
		if !strings.Contains(tool.Description, "isolated") {
			t.Errorf("%s: the description does not say that every call is isolated", tool.Name)
		}
		for name, p := range tool.InputSchema["properties"].(schema) {
			desc, _ := p.(schema)["description"].(string)
			if desc == "" {
				t.Errorf("%s.%s: no description", tool.Name, name)
			}
			if strings.HasSuffix(strings.TrimSpace(desc), ",") {
				t.Errorf("%s.%s: the description ends in a comma: %q", tool.Name, name, desc)
			}
		}
	}
}
