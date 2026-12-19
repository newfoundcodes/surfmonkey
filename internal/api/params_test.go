package api

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

type schemaOf struct {
	Properties map[string]any `json:"properties"`
	Required   []string       `json:"required"`
}

func publishedSchemas(t *testing.T) map[string]schemaOf {
	t.Helper()
	rec := do(t, newTestServer(t, nil).Handler(), "GET", "/openapi.json", "", nil)
	if rec.Code != 200 {
		t.Fatalf("openapi.json: %d", rec.Code)
	}
	var doc struct {
		Components struct {
			Schemas map[string]schemaOf `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Components.Schemas
}

func (s schemaOf) names() []string {
	out := make([]string, 0, len(s.Properties))
	for n := range s.Properties {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// sharedOptions say which requests and which steps ask for the same operation. Their options are declared once
// (params.go), so what a step takes is what the request takes, field for field, with the same description,
// example and values; only what the request alone has (where the page is, a timeout) differs, and is listed.
var sharedOptions = []struct {
	steps   []string
	request string
	extra   []string // what only the request has
	oneShot bool     // the request is a one-shot request: the properties of RenderRequest are not options of the operation
}{
	{[]string{"links"}, "LinksRequest", nil, true},
	{[]string{"images"}, "LimitRequest", nil, true},
	{[]string{"tables"}, "TablesRequest", nil, true},
	{[]string{"find"}, "FindRequest", nil, true},
	{[]string{"find"}, "FindTextRequest", nil, false},
	{[]string{"content", "text"}, "ContentRequest", nil, true},
	{[]string{"accessibility"}, "AccessibilityRequest", nil, true},
	{[]string{"har"}, "HARRequest", nil, true},
	{[]string{"reload"}, "ReloadRequest", []string{"timeout"}, false},
	{[]string{"back", "forward", "waitForNavigation"}, "HistoryNavRequest", []string{"timeout", "entryId"}, false},
	{[]string{"submit"}, "SubmitRequest", nil, false},
	{[]string{"hover"}, "HoverRequest", nil, false},
	{[]string{"focus", "blur", "clear", "scrollIntoView"}, "SelectorRequest", nil, false},
	{[]string{"hide", "remove", "highlight"}, "SelectorsRequest", []string{"mode"}, false},
	{[]string{"userAgent"}, "UserAgentRequest", nil, false},
	{[]string{"headers"}, "HeadersRequest", nil, false},
	{[]string{"permissions"}, "PermissionsRequest", nil, false},
	{[]string{"blockUrls"}, "PatternsRequest", nil, false},
	{[]string{"initScript"}, "InitScriptRequest", []string{"id"}, false},
	{[]string{"injectStyle"}, "StyleRequest", nil, false},
	{[]string{"intercept"}, "InterceptRulesRequest", nil, false},
	{[]string{"waitForPopup"}, "WaitPopupRequest", nil, false},
	{[]string{"setContent"}, "SetContentRequest", []string{"templateData", "templateStrict"}, false},
}

func TestAStepTakesWhatItsRequestTakes(t *testing.T) {
	schemas := publishedSchemas(t)
	render, ok := schemas["RenderRequest"]
	if !ok {
		t.Fatal("RenderRequest is not a published schema")
	}
	for _, row := range sharedOptions {
		req, ok := schemas[row.request]
		if !ok {
			t.Errorf("%s is not a published schema", row.request)
			continue
		}
		covered := map[string]bool{}
		for _, step := range row.steps {
			name := schemaNameFor(step)
			st, ok := schemas[name]
			if !ok {
				t.Errorf("step %s: %s is not a published schema", step, name)
				continue
			}
			for prop, def := range st.Properties {
				covered[prop] = true
				got, ok := req.Properties[prop]
				if !ok {
					t.Errorf("step %s takes %q, which %s does not", step, prop, row.request)
					continue
				}
				if !reflect.DeepEqual(def, got) {
					t.Errorf("%q of step %s and of %s are described differently:\n  step:    %v\n  request: %v", prop, step, row.request, def, got)
				}
			}
			for _, r := range st.Required {
				if !slices.Contains(req.Required, r) {
					t.Errorf("step %s requires %q, which %s does not", step, r, row.request)
				}
			}
		}
		for _, prop := range req.names() {
			if covered[prop] || slices.Contains(row.extra, prop) {
				continue
			}
			if _, own := render.Properties[prop]; row.oneShot && own {
				continue
			}
			t.Errorf("%s takes %q, which step(s) %s do not: declare it in params.go, or list it as what only the request has", row.request, prop, strings.Join(row.steps, ", "))
		}
	}
}

// The values of waitUntil are listed in a good many tags, and the engine is what accepts them.
func TestEveryWaitUntilNamesTheValuesThatTheEngineAccepts(t *testing.T) {
	schemas := publishedSchemas(t)
	var seen int
	for name, s := range schemas {
		def, ok := s.Properties["waitUntil"].(map[string]any)
		if !ok || def["type"] != "string" {
			continue // Capabilities and the reference list the values themselves
		}
		seen++
		var got []string
		values, _ := def["enum"].([]any)
		for _, v := range values {
			if v != "" { // a setting that may be left empty lists the empty value too
				got = append(got, v.(string))
			}
		}
		if !slices.Equal(got, waitUntilValues) {
			t.Errorf("%s: waitUntil is %v, want %v", name, got, waitUntilValues)
		}
	}
	if seen < 15 {
		t.Fatalf("only %d schemas have a waitUntil", seen)
	}
	limits := newTestServer(t, nil).limits()
	for _, v := range waitUntilValues {
		if err := browser.ValidateNavigateOptions(limits, &browser.NavigateOptions{URL: "https://example.com/", WaitUntil: v}); err != nil {
			t.Errorf("the engine does not accept the waitUntil %q that the documents list: %v", v, err)
		}
	}
	if err := browser.ValidateNavigateOptions(limits, &browser.NavigateOptions{URL: "https://example.com/", WaitUntil: "sometime"}); err == nil {
		t.Error("the engine accepts a waitUntil that nothing lists")
	}
}
