package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// testDoc is a document whose only content is the schemas it is given, so a
// $ref can point at them.
func testDoc(t *testing.T, schemas string) *document {
	t.Helper()
	doc, err := loadDocument([]byte(`{"openapi": "3.1.0", "info": {"title": "t", "version": "1"}, "paths": {}, "components": {"schemas": ` + schemas + `}}`))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// bodyOf is the example body of a request whose media type is mediaJSON.
func bodyOf(t *testing.T, doc *document, mediaJSON string) string {
	t.Helper()
	v, err := decodeOrdered([]byte(mediaJSON))
	if err != nil {
		t.Fatalf("%s: %v", mediaJSON, err)
	}
	body, err := doc.exampleBody(v.(*omap))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(body)) {
		t.Fatalf("the body is not JSON:\n%s", body)
	}
	return body
}

func compact(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return b.String()
}

func TestExampleBodies(t *testing.T) {
	doc := testDoc(t, `{
		"Cookie": {"type": "object", "required": ["name", "value"], "properties": {"name": {"type": "string"}, "value": {"type": "string"}, "secure": {"type": "boolean"}}},
		"Node": {"type": "object", "required": ["child"], "properties": {"child": {"$ref": "#/components/schemas/Node"}}},
		"Base": {"type": "object", "required": ["id"], "properties": {"id": {"type": "string"}}},
		"Deep": {"type": "object", "required": ["next"], "properties": {"next": {"$ref": "#/components/schemas/Deep2"}}},
		"Deep2": {"type": "object", "required": ["next"], "properties": {"next": {"$ref": "#/components/schemas/Deep"}, "leaf": {"type": "string", "example": "x"}}}
	}`)
	cases := []struct {
		name, media, want string
	}{
		{"no schema", `{}`, `{}`},
		{"required properties only, in the document's order",
			`{"schema": {"type": "object", "required": ["url", "n"], "properties": {"zeta": {"type": "string"}, "url": {"type": "string", "format": "uri"}, "n": {"type": "integer"}}}}`,
			`{"url":"https://example.com","n":1}`},
		{"an optional property with an example is shown",
			`{"schema": {"type": "object", "properties": {"name": {"type": "string", "example": "checkout"}, "other": {"type": "string"}}}}`,
			`{"name":"checkout"}`},
		{"the media type's example wins",
			`{"schema": {"type": "object", "required": ["a"], "properties": {"a": {"type": "string"}}}, "example": {"url": "https://example.com"}}`,
			`{"url":"https://example.com"}`},
		{"the first of the examples wins over the schema",
			`{"schema": {"type": "object"}, "examples": {"one": {"value": {"a": 1}}, "two": {"value": {"a": 2}}}}`,
			`{"a":1}`},
		{"enum, default and minimum",
			`{"schema": {"type": "object", "required": ["e", "d", "m", "b", "s", "t"], "properties": {"e": {"type": "string", "enum": ["png", "jpeg"]}, "d": {"type": "integer", "default": 30}, "m": {"type": "integer", "minimum": 5}, "b": {"type": "boolean"}, "s": {"type": "string"}, "t": {"type": "string", "format": "date-time"}}}}`,
			`{"e":"png","d":30,"m":5,"b":false,"s":"<s>","t":"2026-01-01T00:00:00Z"}`},
		{"integers stay integers",
			`{"schema": {"type": "object", "properties": {"ttl": {"type": "integer", "example": 600000}, "ratio": {"type": "number", "example": 1.5}, "big": {"type": "integer", "example": 9007199254740993}}}}`,
			`{"ttl":600000,"ratio":1.5,"big":9007199254740993}`},
		{"a nullable type is the type that is not null",
			`{"schema": {"type": "object", "required": ["a"], "properties": {"a": {"type": ["null", "integer"]}}}}`,
			`{"a":1}`},
		{"an array of objects holds one of them",
			`{"schema": {"type": "object", "properties": {"cookies": {"type": "array", "items": {"$ref": "#/components/schemas/Cookie"}}}}}`,
			`{"cookies":[{"name":"<name>","value":"<value>"}]}`},
		{"a required array of strings is empty",
			`{"schema": {"type": "object", "required": ["steps"], "properties": {"steps": {"type": "array", "items": {"type": "string"}}, "more": {"type": "array", "items": {"type": "string"}}}}}`,
			`{"steps":[]}`},
		{"allOf is merged",
			`{"schema": {"allOf": [{"$ref": "#/components/schemas/Base"}, {"type": "object", "required": ["url"], "properties": {"url": {"type": "string", "format": "uri"}}}]}}`,
			`{"id":"<id>","url":"https://example.com"}`},
		{"oneOf takes the first alternative that is not null",
			`{"schema": {"type": "object", "required": ["a"], "properties": {"a": {"oneOf": [{"type": "null"}, {"type": "string", "enum": ["x", "y"]}]}}}}`,
			`{"a":"x"}`},
		{"a schema that refers to itself ends",
			`{"schema": {"$ref": "#/components/schemas/Node"}}`,
			`{}`},
		{"two that refer to each other end",
			`{"schema": {"$ref": "#/components/schemas/Deep"}}`,
			`{"next":{"leaf":"x"}}`},
		{"an example next to a reference wins over the schema",
			`{"schema": {"type": "object", "required": ["c"], "properties": {"c": {"$ref": "#/components/schemas/Cookie", "example": {"name": "sid", "value": "1"}}}}}`,
			`{"c":{"name":"sid","value":"1"}}`},
		{"markup is written as it is",
			`{"schema": {"type": "object", "properties": {"html": {"type": "string", "example": "<h1>A & B</h1>"}}}}`,
			`{"html":"<h1>A & B</h1>"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := compact(t, bodyOf(t, doc, c.media))
			if got != c.want {
				t.Errorf("body:\n got: %s\nwant: %s", got, c.want)
			}
		})
	}
}

func TestExampleBodyDepthIsLimited(t *testing.T) {
	// Twelve levels of required objects, none of which refers to another.
	level := `{"type": "object", "required": ["n"], "properties": {"n": {"type": "string", "example": "end"}}}`
	for i := 0; i < 12; i++ {
		level = `{"type": "object", "required": ["n"], "properties": {"n": ` + level + `}}`
	}
	doc := testDoc(t, `{}`)
	body := bodyOf(t, doc, `{"schema": `+level+`}`)
	if depth := strings.Count(body, "{"); depth > maxDepth+1 {
		t.Errorf("%d levels deep, the limit is %d:\n%s", depth, maxDepth, body)
	}
}

func TestOrderedDecodeKeepsKeysAndNumbers(t *testing.T) {
	in := `{"z": 1, "a": {"y": [1, 2.50, "x"], "b": null}, "m": 12345678901234567890}`
	v, err := decodeOrdered([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	out, err := pretty(v, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := compact(t, out); got != `{"z":1,"a":{"y":[1,2.50,"x"],"b":null},"m":12345678901234567890}` {
		t.Errorf("round trip changed the document: %s", got)
	}
}
