package api

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// The description of a property of the OpenAPI document is the doc tag of the field that it comes from, and a field
// without one is a property that the reference shows with a name and a type and nothing to say about it. These tests
// hold the document to having words for every property of every schema (the named ones and the ones that an operation
// spells out) and for the operations, parameters, responses, tags, headers and security schemes around them, so that
// the coverage that the reference has stays where it is. A field that lacks its tag is reported where it is declared.

// A gap is a place in the document that has to describe itself and does not.
type gap struct {
	kind string // property, operation, parameter, response, tag, header or security scheme
	at   string // where in the document: components.schemas.HAREntry
	name string // the property, the parameter, the status, the tag or the scheme
}

// coverage is what a pass over the document found.
type coverage struct {
	gaps    []gap
	checked map[string]int // what was looked at, by kind
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// isReference reports whether a node of the document is a reference, which has the words of what it points to.
func isReference(m map[string]any) bool {
	_, ok := m["$ref"]
	return ok
}

// require notes that something has to carry words, and whether it does.
func (c *coverage) require(kind, at, name string, words any) {
	c.checked[kind]++
	if strings.TrimSpace(asString(words)) == "" {
		c.gaps = append(c.gaps, gap{kind, at, name})
	}
}

// schema walks a schema and every schema inside it. A reference is not followed: the schemas that are named are walked
// on their own.
func (c *coverage) schema(at string, v any) {
	s := asMap(v)
	if s == nil {
		return
	}
	props := asMap(s["properties"])
	for _, name := range sortedKeys(props) {
		c.require("property", at, name, asMap(props[name])["description"])
		c.schema(at+"."+name, props[name])
	}
	for _, k := range []string{"items", "additionalProperties", "not", "if", "then", "else"} {
		c.schema(at+"."+k, s[k])
	}
	for _, k := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		list, _ := s[k].([]any)
		for i, member := range list {
			c.schema(fmt.Sprintf("%s.%s[%d]", at, k, i), member)
		}
	}
}

func (c *coverage) content(at string, v any) {
	media := asMap(v)
	for _, mediaType := range sortedKeys(media) {
		c.schema(at+"."+mediaType, asMap(media[mediaType])["schema"])
	}
}

func (c *coverage) headers(at string, v any) {
	headers := asMap(v)
	for _, name := range sortedKeys(headers) {
		h := asMap(headers[name])
		if isReference(h) {
			continue
		}
		c.require("header", at, name, h["description"])
	}
}

func (c *coverage) parameters(at string, v any) {
	list, _ := v.([]any)
	for _, raw := range list {
		p := asMap(raw)
		if isReference(p) {
			continue
		}
		c.require("parameter", at, asString(p["in"])+" "+asString(p["name"]), p["description"])
		c.schema(at+".parameters."+asString(p["name"]), p["schema"])
	}
}

func (c *coverage) responses(at string, v any) {
	responses := asMap(v)
	for _, status := range sortedKeys(responses) {
		r := asMap(responses[status])
		if isReference(r) {
			continue
		}
		c.require("response", at, status, r["description"])
		c.content(at+"."+status, r["content"])
		c.headers(at+"."+status, r["headers"])
	}
}

var methods = map[string]bool{"get": true, "put": true, "post": true, "delete": true, "options": true, "head": true, "patch": true, "trace": true}

// documentCoverage looks at everything in the document that has a place for words.
func documentCoverage(doc map[string]any) *coverage {
	c := &coverage{checked: map[string]int{}}
	tags, _ := doc["tags"].([]any)
	for _, raw := range tags {
		t := asMap(raw)
		c.require("tag", "tags", asString(t["name"]), t["description"])
	}
	paths := asMap(doc["paths"])
	for _, p := range sortedKeys(paths) {
		item := asMap(paths[p])
		for _, method := range sortedKeys(item) {
			if !methods[method] {
				continue
			}
			op := asMap(item[method])
			at := "paths." + p + "." + method
			c.require("operation", at, asString(op["operationId"]), op["summary"])
			c.parameters(at, op["parameters"])
			c.content(at+".requestBody", asMap(op["requestBody"])["content"])
			c.responses(at, op["responses"])
		}
	}
	components := asMap(doc["components"])
	schemas := asMap(components["schemas"])
	for _, name := range sortedKeys(schemas) {
		c.schema("components.schemas."+name, schemas[name])
	}
	c.responses("components.responses", components["responses"])
	c.headers("components.headers", components["headers"])
	schemes := asMap(components["securitySchemes"])
	for _, name := range sortedKeys(schemes) {
		c.require("security scheme", "components.securitySchemes", name, asMap(schemes[name])["description"])
	}
	return c
}

// fieldOfProperty returns the field that a property of a struct comes from, and the struct that declares it, which is an
// embedded one when encoding/json flattens its fields into the struct.
func fieldOfProperty(t reflect.Type, property string) (reflect.Type, reflect.StructField, bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, reflect.StructField{}, false
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		if f.Anonymous && tag == "" {
			if owner, field, ok := fieldOfProperty(f.Type, property); ok {
				return owner, field, true
			}
			continue
		}
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		if name == property {
			return t, f, true
		}
	}
	return nil, reflect.StructField{}, false
}

// declaredAt is where a field of a struct is declared, as path:line from the root of the module; it is empty when the
// source of the struct is not to be found.
func declaredAt(owner reflect.Type, field string) string {
	module := strings.TrimSuffix(reflect.TypeOf(Server{}).PkgPath(), "/internal/api")
	rel, inModule := strings.CutPrefix(owner.PkgPath(), module+"/")
	if !inModule {
		return ""
	}
	dir := filepath.Join("..", "..", filepath.FromSlash(rel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			continue
		}
		found := ""
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok || spec.Name.Name != owner.Name() {
				return true
			}
			if st, ok := spec.Type.(*ast.StructType); ok {
				for _, f := range st.Fields.List {
					for _, id := range f.Names {
						if id.Name == field {
							found = fmt.Sprintf("%s/%s:%d", rel, name, fset.Position(id.Pos()).Line)
						}
					}
				}
			}
			return false
		})
		if found != "" {
			return found
		}
	}
	return ""
}

// say describes a gap: for a property of a named schema, the field that it comes from and where that is declared.
func (g gap) say(types map[string]reflect.Type) string {
	if name, ok := strings.CutPrefix(g.at, "components.schemas."); ok && g.kind == "property" {
		if owner, f, ok := fieldOfProperty(types[name], g.name); ok {
			where := declaredAt(owner, f.Name)
			if where == "" {
				where = owner.PkgPath()
			}
			return fmt.Sprintf("%s: %s.%s (json %q) has no description; give the field a doc tag", where, owner.Name(), f.Name, g.name)
		}
	}
	words := "description"
	if g.kind == "operation" {
		words = "summary"
	}
	return fmt.Sprintf("%s %q of %s has no %s", g.kind, g.name, g.at, words)
}

func publishedDocument(t *testing.T, srv *Server) map[string]any {
	t.Helper()
	data, err := srv.Spec().JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestEveryPropertyOfTheDocumentIsDescribed(t *testing.T) {
	srv := newTestServer(t, nil)
	c := documentCoverage(publishedDocument(t, srv))
	if c.checked["property"] < 2000 {
		t.Fatalf("only %d properties were looked at: the walk does not reach the schemas", c.checked["property"])
	}
	types := srv.Router().spec.Gen.Types()
	for _, g := range c.gaps {
		if g.kind == "property" {
			t.Error(g.say(types))
		}
	}
}

func TestEveryOperationParameterAndResponseOfTheDocumentIsDescribed(t *testing.T) {
	srv := newTestServer(t, nil)
	c := documentCoverage(publishedDocument(t, srv))
	for kind, least := range map[string]int{"operation": 100, "parameter": 200, "response": 200, "tag": 15, "header": 2, "security scheme": 2} {
		if c.checked[kind] < least {
			t.Errorf("only %d of the %ss were looked at: the walk does not reach them", c.checked[kind], kind)
		}
	}
	types := srv.Router().spec.Gen.Types()
	for _, g := range c.gaps {
		if g.kind != "property" {
			t.Error(g.say(types))
		}
	}
}

func TestTheCoverageCheckSeesWhatIsMissing(t *testing.T) {
	const doc = `{
	  "tags": [{"name": "Told", "description": "Fine."}, {"name": "Untold"}],
	  "paths": {
	    "/p": {
	      "parameters": [{"name": "ignored"}],
	      "get": {
	        "operationId": "unsummarised",
	        "parameters": [
	          {"name": "q", "in": "query", "schema": {"type": "string"}},
	          {"name": "r", "in": "query", "description": "Fine.", "schema": {"type": "string"}},
	          {"$ref": "#/components/parameters/Shared"}
	        ],
	        "requestBody": {"content": {"application/json": {"schema": {"type": "object", "properties": {
	          "inline": {"type": "string"}, "told": {"type": "string", "description": "Fine."}}}}}},
	        "responses": {
	          "200": {"description": "Fine.", "content": {"application/json": {"schema": {"$ref": "#/components/schemas/S"}}}},
	          "404": {"$ref": "#/components/responses/NotFound"},
	          "500": {"description": "  "}
	        }
	      },
	      "post": {"operationId": "summarised", "summary": "Fine.", "responses": {"204": {"description": "Fine.", "headers": {"X-One": {"description": "Fine."}, "X-Two": {}, "X-Ref": {"$ref": "#/components/headers/H"}}}}}
	    }
	  },
	  "components": {
	    "schemas": {"S": {"type": "object", "properties": {
	      "a": {"type": "string", "description": "Fine."},
	      "b": {"type": "string"},
	      "c": {"$ref": "#/components/schemas/S"},
	      "d": {"allOf": [{"$ref": "#/components/schemas/S"}], "description": "Fine."},
	      "e": {"type": "array", "description": "Fine.", "items": {"type": "object", "properties": {"deep": {"type": "integer"}}}},
	      "f": {"type": "object", "description": "Fine.", "additionalProperties": {"type": "object", "properties": {"deeper": {"type": "integer", "description": "Fine."}, "deepest": {"type": "string"}}}},
	      "g": {"description": "Fine.", "oneOf": [{"type": "object", "properties": {"alternative": {"type": "string"}}}, {"type": "null"}]},
	      "properties": {"type": "object", "description": "A property that is called like the keyword."},
	      "schema": {"type": "string"}
	    }}},
	    "responses": {"NotFound": {"description": "Fine."}, "Bare": {}},
	    "headers": {"Told": {"description": "Fine."}, "Untold": {}},
	    "securitySchemes": {"told": {"type": "apiKey", "description": "Fine."}, "untold": {"type": "apiKey"}}
	  }
	}`
	var parsed map[string]any
	if err := json.Unmarshal([]byte(doc), &parsed); err != nil {
		t.Fatal(err)
	}
	c := documentCoverage(parsed)
	got := make([]string, 0, len(c.gaps))
	for _, g := range c.gaps {
		got = append(got, g.kind+" | "+g.at+" | "+g.name)
	}
	want := []string{
		"tag | tags | Untold",
		"operation | paths./p.get | unsummarised",
		"parameter | paths./p.get | query q",
		"property | paths./p.get.requestBody.application/json | inline",
		"response | paths./p.get | 500",
		"header | paths./p.post.204 | X-Two",
		"property | components.schemas.S | b",
		"property | components.schemas.S | c",
		"property | components.schemas.S.e.items | deep",
		"property | components.schemas.S.f.additionalProperties | deepest",
		"property | components.schemas.S.g.oneOf[0] | alternative",
		"property | components.schemas.S | schema",
		"response | components.responses | Bare",
		"header | components.headers | Untold",
		"security scheme | components.securitySchemes | untold",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("gaps:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// What it looked at is what there is to look at: the path item's own parameters are not an operation's.
	wantChecked := map[string]int{"tag": 2, "operation": 2, "parameter": 2, "property": 15, "response": 5, "header": 4, "security scheme": 2}
	if !reflect.DeepEqual(c.checked, wantChecked) {
		t.Errorf("looked at %v, want %v", c.checked, wantChecked)
	}
}

func TestAFieldIsFoundWhereItIsDeclared(t *testing.T) {
	for _, tc := range []struct {
		typ       reflect.Type
		property  string
		owner     string
		file      string
		fieldName string
	}{
		{reflect.TypeOf(browser.HARRequest{}), "method", "HARRequest", "internal/browser/network.go", "Method"},
		{reflect.TypeOf(&browser.HAREntry{}), "_resourceType", "HAREntry", "internal/browser/network.go", "ResourceType"},
		{reflect.TypeOf(keys.Info{}), "tenant", "Spec", "internal/keys/keys.go", "Tenant"}, // declared by the struct that Info embeds
		{reflect.TypeOf(keys.Info{}), "hint", "Info", "internal/keys/keys.go", "Hint"},
	} {
		owner, f, ok := fieldOfProperty(tc.typ, tc.property)
		if !ok || owner.Name() != tc.owner || f.Name != tc.fieldName {
			t.Errorf("%s %q: found %v %v %v, want %s.%s", tc.typ, tc.property, owner, f.Name, ok, tc.owner, tc.fieldName)
			continue
		}
		where := declaredAt(owner, f.Name)
		file, lineText, ok := strings.Cut(where, ":")
		if !ok || file != tc.file {
			t.Errorf("%s %q is declared at %q, want a line of %s", tc.typ, tc.property, where, tc.file)
			continue
		}
		var line int
		if _, err := fmt.Sscanf(lineText, "%d", &line); err != nil {
			t.Errorf("%q has no line number", where)
			continue
		}
		src, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Split(string(src), "\n")[line-1]
		if !strings.Contains(text, f.Name) || !strings.Contains(text, `json:"`+tc.property) {
			t.Errorf("%s names line %d, which is %q", where, line, strings.TrimSpace(text))
		}
	}
	if _, _, ok := fieldOfProperty(reflect.TypeOf(browser.HARRequest{}), "nothing"); ok {
		t.Error("a property that no field has was found")
	}
	if _, _, ok := fieldOfProperty(reflect.TypeOf(""), "x"); ok {
		t.Error("a field of a string was found")
	}
}

func TestAGapIsReportedWithTheFieldThatLacksItsTag(t *testing.T) {
	srv := newTestServer(t, nil)
	types := srv.Router().spec.Gen.Types()
	// The schema is called BrowserHARRequest because the API has a type of that name of its own.
	got := gap{"property", "components.schemas.BrowserHARRequest", "method"}.say(types)
	if !strings.Contains(got, "internal/browser/network.go:") || !strings.Contains(got, "HARRequest.Method") || !strings.Contains(got, `json "method"`) || !strings.Contains(got, "doc tag") {
		t.Errorf("a property of a named schema is reported as %q", got)
	}
	// The schema of a step has a name of its own, which Register gave it, and leads to its type as well.
	got = gap{"property", "components.schemas.StepSleepParams", "ms"}.say(types)
	if !strings.Contains(got, "internal/api/actions_params.go:") || !strings.Contains(got, "sleepParams.Ms") {
		t.Errorf("a property of the schema of a step is reported as %q", got)
	}
	if got := (gap{"property", "paths./x.get.requestBody.application/json", "inline"}).say(types); got != `property "inline" of paths./x.get.requestBody.application/json has no description` {
		t.Errorf("an inline property is reported as %q", got)
	}
	if got := (gap{"operation", "paths./x.get", "xGet"}).say(types); got != `operation "xGet" of paths./x.get has no summary` {
		t.Errorf("an operation is reported as %q", got)
	}
}
