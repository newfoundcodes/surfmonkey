package openapi

import (
	"encoding/json"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// build returns the document of a builder that has the operations as JSON maps.
func build(t *testing.T, add func(b *Builder)) map[string]any {
	t.Helper()
	b := NewBuilder(Info{Title: "T", Version: "1"}, problem{})
	add(b)
	js, err := b.Finish().JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(js, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func responsesOf(doc map[string]any, path, method string) map[string]any {
	return doc["paths"].(map[string]any)[path].(map[string]any)[method].(map[string]any)["responses"].(map[string]any)
}

func contentOf(resp any) map[string]any {
	return resp.(map[string]any)["content"].(map[string]any)
}

func TestAnOperationListsTheStatusesItsCallersCanGet(t *testing.T) {
	doc := build(t, func(b *Builder) {
		_ = b.Add("GET", "/open", Op{ID: "open", NoAuth: true})
		_ = b.Add("GET", "/keyed", Op{ID: "keyed", NeedsScope: true, Params: []Param{{Name: "limit", Type: "integer"}}})
		_ = b.Add("GET", "/unscoped", Op{ID: "unscoped"})
		_ = b.Add("GET", "/plain", Op{ID: "plain"})
		_ = b.Add("GET", "/sessions/{sessionId}/title", Op{ID: "title", Params: []Param{{Name: "sessionId", In: "path"}}})
	})
	// A public operation asks for no key and is not counted against one.
	open := responsesOf(doc, "/open", "get")
	for _, code := range []string{"401", "403", "429"} {
		if _, ok := open[code]; ok {
			t.Errorf("a public operation never answers %s", code)
		}
	}
	// A key that opens every door a key can open has no scope to lack.
	if _, ok := responsesOf(doc, "/unscoped", "get")["403"]; ok {
		t.Errorf("an operation that asks for no scope never answers 403")
	}
	// An operation that takes a key refuses a missing key, a key with too narrow a scope, and a client over its rate.
	keyed := responsesOf(doc, "/keyed", "get")
	for _, code := range []string{"400", "401", "403", "429", "500"} {
		if _, ok := keyed[code]; !ok {
			t.Errorf("an operation with a key answers %s", code)
		}
	}
	// An operation that takes no input has nothing to refuse as malformed: an identifier it does not know
	// is a 404, and the ones that are checked for their form say so in their own responses.
	for _, name := range []string{"/open", "/plain", "/sessions/{sessionId}/title"} {
		if _, ok := responsesOf(doc, name, "get")["400"]; ok {
			t.Errorf("%s takes no input and never answers 400", name)
		}
	}
	// A page can stay busy for longer than a request waits, so whatever is asked of a page can time out;
	// only an operation that needs a browser slot can find them all taken.
	if _, ok := keyed["504"]; ok {
		t.Errorf("an operation that needs no session never times out waiting for a page")
	}
	if _, ok := responsesOf(doc, "/sessions/{sessionId}/title", "get")["504"]; !ok {
		t.Errorf("whatever is asked of a session can time out")
	}
	if _, ok := responsesOf(doc, "/sessions/{sessionId}/title", "get")["503"]; ok {
		t.Errorf("a read that needs no browser slot never answers 503")
	}
}

func TestAProblemIsProblemJSONAndAnythingElseIsJSON(t *testing.T) {
	type outcome struct {
		OK bool `json:"ok"`
	}
	doc := build(t, func(b *Builder) {
		_ = b.Add("POST", "/x", Op{ID: "x", Responses: []Resp{
			{Status: 200, Description: "Done.", Body: outcome{}},
			{Status: 409, Description: "Taken.", Body: problem{}},
			{Status: 422, Description: "Failed, with the outcome.", Body: outcome{}},
		}})
	})
	r := responsesOf(doc, "/x", "post")
	if _, ok := contentOf(r["409"])["application/problem+json"]; !ok {
		t.Errorf("a problem body is application/problem+json: %v", contentOf(r["409"]))
	}
	if _, ok := contentOf(r["422"])["application/json"]; !ok {
		t.Errorf("another body in an error response stays application/json: %v", contentOf(r["422"]))
	}
	if _, ok := contentOf(r["200"])["application/json"]; !ok {
		t.Errorf("a result is application/json: %v", contentOf(r["200"]))
	}
}

func TestAResponseCanHaveSeveralShapesAndMediaTypes(t *testing.T) {
	type one struct {
		A string `json:"a"`
	}
	type two struct {
		B string `json:"b"`
	}
	doc := build(t, func(b *Builder) {
		_ = b.Add("DELETE", "/x", Op{ID: "x", Responses: []Resp{{Status: 200, Description: "Either.", OneOf: []any{one{}, two{}}}}})
		_ = b.Add("POST", "/y", Op{ID: "y", Responses: []Resp{{Status: 200, Description: "A result, or lines of it.", Body: one{},
			Also: []Alt{{ContentType: "application/x-ndjson", Description: "Lines."}, {ContentType: "application/problem+json", Body: problem{}}}}}})
	})
	either := contentOf(responsesOf(doc, "/x", "delete")["200"])["application/json"].(map[string]any)["schema"].(map[string]any)["oneOf"].([]any)
	if len(either) != 2 || either[0].(map[string]any)["$ref"] != "#/components/schemas/one" || either[1].(map[string]any)["$ref"] != "#/components/schemas/two" {
		t.Errorf("oneOf %v", either)
	}
	media := contentOf(responsesOf(doc, "/y", "post")["200"])
	for _, ct := range []string{"application/json", "application/x-ndjson", "application/problem+json"} {
		if _, ok := media[ct]; !ok {
			t.Errorf("media type %s is missing: %v", ct, media)
		}
	}
	lines := media["application/x-ndjson"].(map[string]any)["schema"].(map[string]any)
	if lines["type"] != "string" || lines["description"] != "Lines." {
		t.Errorf("a text media type is a string that says what it holds: %v", lines)
	}
}

func TestADocumentIsAnObjectAndTextIsAString(t *testing.T) {
	doc := build(t, func(b *Builder) {
		_ = b.Add("GET", "/spec.json", Op{ID: "j", NoAuth: true, Responses: []Resp{{Status: 200, Description: "J.", ContentType: "application/json"}}})
		_ = b.Add("GET", "/spec.yaml", Op{ID: "y", NoAuth: true, Responses: []Resp{{Status: 200, Description: "Y.", ContentType: "application/yaml"}}})
		_ = b.Add("GET", "/schema", Op{ID: "s", NoAuth: true, Responses: []Resp{{Status: 200, Description: "S.", ContentType: "application/schema+json"}}})
		_ = b.Add("GET", "/page", Op{ID: "p", NoAuth: true, Responses: []Resp{{Status: 200, Description: "P.", ContentType: "text/html"}}})
		_ = b.Add("GET", "/trace", Op{ID: "t", Responses: []Resp{{Status: 200, Description: "T.", Binary: true, BinaryTypes: []string{"application/json", "image/png"}}}})
	})
	typeOf := func(path, ct string) any {
		return contentOf(responsesOf(doc, path, "get")["200"])[ct].(map[string]any)["schema"].(map[string]any)["type"]
	}
	for path, ct := range map[string]string{"/spec.json": "application/json", "/spec.yaml": "application/yaml", "/schema": "application/schema+json", "/trace": "application/json"} {
		if got := typeOf(path, ct); got != "object" {
			t.Errorf("%s %s should be an object, is %v", path, ct, got)
		}
	}
	if got := typeOf("/page", "text/html"); got != "string" {
		t.Errorf("a web page is a string, is %v", got)
	}
	if got := contentOf(responsesOf(doc, "/trace", "get")["200"])["image/png"].(map[string]any)["schema"].(map[string]any)["format"]; got != "binary" {
		t.Errorf("an image stays binary, is %v", got)
	}
}

func TestTheConfigurationIsDescribedAsItIsEncoded(t *testing.T) {
	g := NewGenerator()
	g.SchemaOf(config.Config{})
	// The durations are strings such as 30s, not the nanoseconds of the Go type.
	limits, ok := g.Components.Get("LimitsConfig")
	if !ok {
		t.Fatal("LimitsConfig is not a component")
	}
	timeout, _ := limits.Properties.Get("maxOperationTimeout")
	if timeout.Type != "string" {
		t.Errorf("a duration is a string, is %v", timeout.Type)
	}
	// A list that is not set encodes as null, so its schema allows null.
	server, _ := g.Components.Get("ServerConfig")
	for _, name := range server.Properties.Keys() {
		prop, _ := server.Properties.Get(name)
		if name == "trustedProxies" {
			if types, ok := prop.Type.([]string); !ok || len(types) != 2 || types[1] != "null" {
				t.Errorf("an unset list may be null, is %v", prop.Type)
			}
		}
	}
	// A choice that has not been made encodes as the empty string, so its schema allows it.
	tls, _ := g.Components.Get("TLSConfig")
	min, _ := tls.Properties.Get("minVersion")
	if len(min.Enum) == 0 || min.Enum[0] != "" {
		t.Errorf("an unset choice may be empty, enum is %v", min.Enum)
	}
}

// OpenAPI asks every header for a schema or a content, and linters refuse a document that has a header with neither.
func TestEveryResponseHeaderHasASchema(t *testing.T) {
	doc := build(t, func(b *Builder) {
		_ = b.Add("GET", "/made", Op{ID: "made", Responses: []Resp{
			{Status: 200, Description: "OK.", Headers: map[string]string{"X-Made": "Made up."}},
			{Status: 404, Description: "Not found."},
		}})
	})
	for code, resp := range responsesOf(doc, "/made", "get") {
		headers, _ := resp.(map[string]any)["headers"].(map[string]any)
		for name, header := range headers {
			if _, ok := header.(map[string]any)["schema"]; !ok {
				t.Errorf("%s: the header %s has no schema", code, name)
			}
		}
	}
}
