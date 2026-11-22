package main

import "encoding/json"

// exampleBody returns the indented JSON of a request body: the example the
// document gives for the media type when there is one, and otherwise one built
// from the schema.
func (d *document) exampleBody(media *omap) (string, error) {
	if v, ok := media.get("example"); ok {
		return pretty(v, "  ")
	}
	if ex := media.obj("examples"); ex != nil && len(ex.keys) > 0 {
		if first := ex.obj(ex.keys[0]); first != nil {
			if v, ok := first.get("value"); ok {
				return pretty(v, "  ")
			}
		}
	}
	schema := media.obj("schema")
	if schema == nil {
		return "{}", nil
	}
	g := &generator{doc: d, active: map[string]bool{}}
	v, _ := g.value(schema, "", true, 0)
	if v == nil {
		v = newOmap()
	}
	return pretty(v, "  ")
}

// maxDepth stops a schema that nests deeply, or refers to itself, from
// producing a body nobody wants to read.
const maxDepth = 5

// generator builds an example value from a schema. It writes what a request
// needs to be valid and what the document illustrates with an example, and
// leaves the rest out: a body listing all ninety options of a screenshot
// would hide the three that matter.
type generator struct {
	doc    *document
	active map[string]bool // $refs being expanded, against cycles
}

// value returns the example for schema and whether it is worth writing. A
// property that is neither required nor illustrated is not.
func (g *generator) value(schema *omap, name string, required bool, depth int) (any, bool) {
	if schema == nil || depth > maxDepth {
		return nil, false
	}
	if ref := schema.str("$ref"); ref != "" {
		if g.active[ref] {
			return nil, false
		}
		resolved, err := g.doc.resolve(ref)
		if err != nil {
			return nil, false
		}
		g.active[ref] = true
		defer delete(g.active, ref)
		// An example written next to the reference wins over the schema's.
		if v, ok := schema.get("example"); ok {
			return v, true
		}
		return g.value(resolved, name, required, depth)
	}
	if v, ok := schema.get("example"); ok {
		return v, true
	}
	if alts := schema.arr("allOf"); len(alts) > 0 {
		merged := newOmap()
		for _, a := range alts {
			am, _ := a.(*omap)
			v, ok := g.value(am, name, required, depth+1)
			if m, isObj := v.(*omap); ok && isObj {
				for _, k := range m.keys {
					merged.set(k, m.vals[k])
				}
			}
		}
		if len(merged.keys) > 0 || required {
			return merged, true
		}
		return nil, false
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		if alts := schema.arr(key); len(alts) > 0 {
			for _, a := range alts {
				am, _ := a.(*omap)
				if t := g.doc.deref(am).str("type"); t == "null" {
					continue
				}
				return g.value(am, name, required, depth+1)
			}
		}
	}

	switch typ := schemaType(schema); typ {
	case "object":
		return g.object(schema, required, depth)
	case "array":
		if items := schema.obj("items"); items != nil {
			if v, ok := g.value(items, name, false, depth+1); ok {
				return []any{v}, true
			}
		}
		if required {
			return []any{}, true
		}
		return nil, false
	}

	// The remaining types are single values, written only when they are needed.
	if !required {
		return nil, false
	}
	if enum := schema.arr("enum"); len(enum) > 0 {
		return enum[0], true
	}
	if v, ok := schema.get("default"); ok {
		return v, true
	}
	switch schemaType(schema) {
	case "integer", "number":
		if min, ok := schema.get("minimum"); ok {
			return min, true
		}
		return json.Number("1"), true
	case "boolean":
		return false, true
	case "string":
		switch schema.str("format") {
		case "uri", "url":
			return "https://example.com", true
		case "date-time":
			return "2026-01-01T00:00:00Z", true
		case "byte", "binary":
			return "", true
		}
		if name == "" {
			return "", true
		}
		return "<" + name + ">", true
	}
	// No type: anything goes, and the example says nothing.
	return nil, false
}

func (g *generator) object(schema *omap, required bool, depth int) (any, bool) {
	props := schema.obj("properties")
	need := map[string]bool{}
	for _, r := range schema.arr("required") {
		if s, ok := r.(string); ok {
			need[s] = true
		}
	}
	out := newOmap()
	if props != nil {
		for _, k := range props.keys {
			ps, _ := props.vals[k].(*omap)
			if v, ok := g.value(ps, k, need[k], depth+1); ok {
				out.set(k, v)
			}
		}
	}
	if len(out.keys) == 0 && !required {
		return nil, false
	}
	return out, true
}

// schemaType is the type of a schema; of a list of types such as
// ["string", "null"] the first one that is not null.
func schemaType(s *omap) string {
	v, _ := s.get("type")
	switch t := v.(type) {
	case string:
		return t
	case []any:
		for _, e := range t {
			if str, ok := e.(string); ok && str != "null" {
				return str
			}
		}
	}
	switch {
	case s.obj("properties") != nil:
		return "object"
	case s.obj("items") != nil:
		return "array"
	}
	return ""
}
