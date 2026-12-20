package openapi

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// SchemaOverride lets callers map Go types to hand written schemas.
type SchemaOverride func(t reflect.Type) (*Schema, bool)

// Generator derives JSON schemas from Go types and collects named component
// schemas.
type Generator struct {
	Components *OrderedMap[*Schema]
	// Overrides are consulted before reflection.
	Overrides []SchemaOverride
	names     map[reflect.Type]string
	// registered is the type of each component that Register gave its name, which names does not hold:
	// registering must not make a later use of the type refer to the registered name.
	registered map[string]reflect.Type
	inflight   map[reflect.Type]bool
}

// NewGenerator creates a generator.
func NewGenerator() *Generator {
	return &Generator{Components: NewOrderedMap[*Schema](), names: map[reflect.Type]string{}, registered: map[string]reflect.Type{}, inflight: map[reflect.Type]bool{}}
}

var (
	timeType       = reflect.TypeOf(time.Time{})
	durationType   = reflect.TypeOf(time.Duration(0))
	rawMessageType = reflect.TypeOf(json.RawMessage{})
	bytesType      = reflect.TypeOf([]byte{})
)

// Types returns the Go type behind each named schema, by the name of the schema, for the schemas that the
// generator named itself and for the ones that Register named: what a check of the document needs to say
// which field of which type a property comes from. The map is the caller's to change.
func (g *Generator) Types() map[string]reflect.Type {
	out := make(map[string]reflect.Type, len(g.names)+len(g.registered))
	for t, name := range g.names {
		out[name] = t
	}
	for name, t := range g.registered {
		out[name] = t
	}
	return out
}

// SchemaOf returns the schema for a value's type.
func (g *Generator) SchemaOf(v any) *Schema {
	if v == nil {
		return AnySchema("")
	}
	if t, ok := v.(reflect.Type); ok {
		return g.SchemaFor(t)
	}
	return g.SchemaFor(reflect.TypeOf(v))
}

// durationSchema describes a duration written as a string such as 30s or 5m.
func durationSchema() *Schema {
	return &Schema{Type: "string", Description: "Duration such as 30s or 5m.", Example: "30s"}
}

// isConfigDuration reports whether t is the Duration of the configuration, which is a number of
// nanoseconds in Go and a string such as 30s in JSON.
func isConfigDuration(t reflect.Type) bool {
	return t.Kind() == reflect.Int64 && t.Name() == "Duration" && inConfigPackage(t)
}

// inConfigPackage reports whether t is declared in the configuration package. Its structs are
// shown as they are encoded when nothing is set: a missing list is null, a missing choice is "".
func inConfigPackage(t reflect.Type) bool {
	return strings.HasSuffix(t.PkgPath(), "/internal/config")
}

// SchemaFor returns the schema for a type, registering named structs as
// components and returning references to them.
func (g *Generator) SchemaFor(t reflect.Type) *Schema {
	for _, o := range g.Overrides {
		if s, ok := o(t); ok {
			return s
		}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t {
	case timeType:
		return &Schema{Type: "string", Format: "date-time"}
	case durationType:
		return durationSchema()
	case rawMessageType:
		return &Schema{Description: "Arbitrary JSON value."}
	case bytesType:
		return &Schema{Type: "string", ContentEncoding: "base64"}
	}
	if isConfigDuration(t) {
		return durationSchema()
	}
	if t.Implements(reflect.TypeOf((*json.Marshaler)(nil)).Elem()) && t.Kind() == reflect.Struct && t.Name() != "" {
		// Types with custom marshaling that we do not know are treated as opaque.
		if t.PkgPath() != "" && !strings.Contains(t.PkgPath(), "surfmonkey") {
			return AnySchema("")
		}
	}
	switch t.Kind() {
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		s := &Schema{Type: "integer"}
		if t.Kind() == reflect.Int64 || t.Kind() == reflect.Uint64 {
			s.Format = "int64"
		}
		if t.Name() == "Millis" {
			s.Description = "Duration in milliseconds."
		}
		return s
	case reflect.Float32, reflect.Float64:
		return &Schema{Type: "number"}
	case reflect.String:
		return &Schema{Type: "string"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return &Schema{Type: "string", ContentEncoding: "base64"}
		}
		return &Schema{Type: "array", Items: g.SchemaFor(t.Elem())}
	case reflect.Map:
		s := &Schema{Type: "object"}
		if t.Elem().Kind() == reflect.Interface {
			s.AdditionalProperties = true
		} else {
			s.AdditionalProperties = g.SchemaFor(t.Elem())
		}
		return s
	case reflect.Interface:
		return AnySchema("")
	case reflect.Struct:
		if t.Name() == "" {
			return g.structSchema(t)
		}
		name := g.componentName(t)
		if _, ok := g.Components.Get(name); !ok && !g.inflight[t] {
			g.inflight[t] = true
			g.Components.Set(name, nil) // reserve for recursion
			g.Components.Set(name, g.structSchema(t))
			delete(g.inflight, t)
		}
		return RefSchema(name)
	}
	return AnySchema("")
}

// componentName picks a unique component name for a type.
func (g *Generator) componentName(t reflect.Type) string {
	if n, ok := g.names[t]; ok {
		return n
	}
	name := t.Name()
	for other, existing := range g.names {
		if existing == name && other != t {
			pkg := t.PkgPath()
			if i := strings.LastIndex(pkg, "/"); i >= 0 {
				pkg = pkg[i+1:]
			}
			name = strings.ToUpper(pkg[:1]) + pkg[1:] + name
			break
		}
	}
	g.names[t] = name
	return name
}

// structSchema builds an object schema from struct fields, flattening
// embedded structs like encoding/json does.
func (g *Generator) structSchema(t reflect.Type) *Schema {
	s := &Schema{Type: "object", Properties: NewOrderedMap[*Schema]()}
	g.addFields(s, t)
	if s.Properties.Len() == 0 {
		s.Properties = nil
		s.AdditionalProperties = true
	}
	return s
}

func (g *Generator) addFields(s *Schema, t reflect.Type) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		if f.Anonymous && tag == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				g.addFields(s, ft)
			}
			continue
		}
		if !f.IsExported() {
			continue
		}
		name := f.Name
		omitempty := false
		if tag != "" {
			parts := strings.Split(tag, ",")
			if parts[0] != "" {
				name = parts[0]
			}
			for _, p := range parts[1:] {
				if p == "omitempty" || p == "omitzero" {
					omitempty = true
				}
			}
		}
		prop := g.fieldSchema(f)
		if inConfigPackage(t) && !omitempty {
			markUnset(prop, f.Type)
		}
		s.Properties.Set(name, prop)
		required := !omitempty && f.Type.Kind() != reflect.Pointer && f.Type.Kind() != reflect.Map && f.Type.Kind() != reflect.Slice && f.Type.Kind() != reflect.Interface
		if r := f.Tag.Get("required"); r != "" {
			required = r == "true"
		}
		if required {
			s.Required = append(s.Required, name)
		}
	}
}

// markUnset widens the schema of a configuration field to what the field encodes as when it is not
// set: null for a list, a map or a pointer that has nothing, the empty string for a choice that has not
// been made.
func markUnset(prop *Schema, t reflect.Type) {
	switch {
	case t.Kind() == reflect.Slice && t.Elem().Kind() != reflect.Uint8, t.Kind() == reflect.Map, t.Kind() == reflect.Pointer:
		allowNull(prop)
	case t.Kind() == reflect.String && len(prop.Enum) > 0:
		for _, v := range prop.Enum {
			if v == "" {
				return
			}
		}
		prop.Enum = append([]any{""}, prop.Enum...)
	}
}

// allowNull lets a schema accept null as well as what it describes.
func allowNull(prop *Schema) {
	switch typ := prop.Type.(type) {
	case string:
		prop.Type = []string{typ, "null"}
	case nil:
		// A reference or a composition: offer it or null.
		inner := *prop
		inner.Description = ""
		*prop = Schema{Description: prop.Description, OneOf: []*Schema{&inner, {Type: "null"}}}
	}
}

// fieldSchema builds the schema of one field, applying tag metadata. Field
// level metadata is attached to a wrapper so component references stay pure.
func (g *Generator) fieldSchema(f reflect.StructField) *Schema {
	base := g.SchemaFor(f.Type)
	doc := f.Tag.Get("doc")
	example := f.Tag.Get("example")
	enum := f.Tag.Get("enum")
	min := f.Tag.Get("min")
	max := f.Tag.Get("max")
	def := f.Tag.Get("default")
	format := f.Tag.Get("format")
	pattern := f.Tag.Get("pattern")
	deprecated := f.Tag.Get("deprecated") == "true"
	if doc == "" && example == "" && enum == "" && min == "" && max == "" && def == "" && format == "" && pattern == "" && !deprecated {
		return base
	}
	var s *Schema
	if base.Ref != "" {
		// Wrap references so the description applies to the property only.
		s = &Schema{AllOf: []*Schema{base}}
	} else {
		cp := *base
		s = &cp
	}
	s.Description = doc
	if format != "" {
		s.Format = format
	}
	if pattern != "" {
		s.Pattern = pattern
	}
	s.Deprecated = deprecated
	elemType := f.Type
	for elemType.Kind() == reflect.Pointer {
		elemType = elemType.Elem()
	}
	isSlice := elemType.Kind() == reflect.Slice && elemType.Elem().Kind() != reflect.Uint8
	target := elemType
	if isSlice {
		target = elemType.Elem()
	}
	if enum != "" {
		vals := []any{}
		for _, v := range strings.Split(enum, ",") {
			vals = append(vals, parseLiteral(strings.TrimSpace(v), target))
		}
		if isSlice {
			if s.Items != nil {
				cp := *s.Items
				cp.Enum = vals
				s.Items = &cp
			}
		} else {
			s.Enum = vals
		}
	}
	if example != "" {
		s.Example = parseLiteral(example, elemType)
	}
	if def != "" {
		s.Default = parseLiteral(def, elemType)
	}
	if min != "" {
		if v, err := strconv.ParseFloat(min, 64); err == nil {
			s.Minimum = &v
		}
	}
	if max != "" {
		if v, err := strconv.ParseFloat(max, 64); err == nil {
			s.Maximum = &v
		}
	}
	return s
}

// parseLiteral converts a tag literal into a typed JSON value.
func parseLiteral(lit string, t reflect.Type) any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Bool:
		b, err := strconv.ParseBool(lit)
		if err == nil {
			return b
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n, err := strconv.ParseInt(lit, 10, 64); err == nil {
			return n
		}
	case reflect.Float32, reflect.Float64:
		if f, err := strconv.ParseFloat(lit, 64); err == nil {
			return f
		}
	case reflect.Map, reflect.Slice, reflect.Struct, reflect.Interface:
		var v any
		if err := json.Unmarshal([]byte(lit), &v); err == nil {
			return v
		}
	}
	return lit
}

// Register adds the struct type of v as a component under an explicit name
// and returns a reference to it.
func (g *Generator) Register(name string, v any) *Schema {
	t := reflect.TypeOf(v)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return g.SchemaFor(t)
	}
	if _, ok := g.Components.Get(name); !ok {
		g.Components.Set(name, nil)
		g.Components.Set(name, g.structSchema(t))
		if g.registered == nil {
			g.registered = map[string]reflect.Type{}
		}
		g.registered[name] = t
	}
	return RefSchema(name)
}
