package config

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// SchemaURL is where the schema of the latest release is published; the
	// server also serves the schema of its own version at /config.schema.json.
	SchemaURL = "https://newfoundcodes.github.io/surfmonkey/config.schema.json"

	// SchemaHeader is the comment that makes editors with a YAML language
	// server (VS Code, IntelliJ, Neovim, Helix) validate and complete a
	// configuration file.
	SchemaHeader = "# yaml-language-server: $schema=" + SchemaURL

	// durationPattern is what Duration.UnmarshalText accepts as text: Go
	// duration syntax, or a bare number of milliseconds.
	durationPattern = `^([0-9]+(\.[0-9]+)?(ns|us|ms|s|m|h))+$|^[0-9]+(\.[0-9]+)?$`
)

// schemaPatterns are the formats Validate enforces on text, by dotted path
// with [] for list items.
var schemaPatterns = map[string]*regexp.Regexp{
	"security.keys[].name":               keyNameRe,
	"security.keys[].hash":               keyHashRe,
	"security.tenants[].name":            tenantNameRe,
	"security.clientCertificates[].name": keyNameRe,
	"server.nodeName":                    nodeNameRe,
	"server.affinity.cookie":             cookieNameRe,
}

// optionalPatterns are the settings of schemaPatterns that may also be empty.
var optionalPatterns = map[string]bool{
	"security.keys[].hash":   true,
	"server.nodeName":        true,
	"server.affinity.cookie": true,
}

// Schema returns the JSON Schema (draft-07, which editors support best) of
// the configuration file, generated from the configuration structs: the
// same reflection that produces the reference, so the schema cannot drift
// from the settings. Defaults come from Default(); the constraints
// (`enum`, `min`, `max`, `exclusiveMin`, `itemEnum` tags and the patterns
// above) are checked against Validate by the tests.
func Schema() ([]byte, error) {
	g := &schemaGen{fields: map[string]Field{}}
	def := Default()
	for _, f := range Fields(def) {
		g.fields[f.Path] = f
	}
	root := g.object(newOrdered(), reflect.TypeOf(*def), reflect.ValueOf(*def), "")
	doc := newOrdered()
	doc.set("$schema", "http://json-schema.org/draft-07/schema#")
	doc.set("$id", SchemaURL)
	doc.set("title", "Surfmonkey configuration")
	doc.set("description", "Configuration file of the Surfmonkey server, in YAML or JSON. Every setting can also be given as an environment variable or a command line flag; later sources override earlier ones in the order defaults, file, environment, flags. Reference: https://newfoundcodes.github.io/surfmonkey/reference/configuration/")
	doc.set("type", "object")
	doc.set("additionalProperties", false)
	doc.set("properties", root.vals["properties"])
	raw, err := encodeJSON(doc)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

type schemaGen struct {
	fields map[string]Field
}

var (
	durationType = reflect.TypeOf(Duration(0))
	timePtrType  = reflect.TypeOf((*time.Time)(nil))
)

// object fills m with the description of a struct as a JSON object with one
// property per field.
func (g *schemaGen) object(m *orderedMap, t reflect.Type, v reflect.Value, path string) *orderedMap {
	props := newOrdered()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		name := strings.Split(sf.Tag.Get("yaml"), ",")[0]
		if name == "-" {
			continue
		}
		if name == "" {
			name = strings.ToLower(sf.Name)
		}
		p := name
		if path != "" {
			p = path + "." + name
		}
		props.set(name, g.field(sf, v.Field(i), p))
	}
	m.set("type", []string{"object", "null"})
	m.set("additionalProperties", false)
	m.set("properties", props)
	return m
}

// field describes one setting or section.
func (g *schemaGen) field(sf reflect.StructField, fv reflect.Value, path string) *orderedMap {
	t := sf.Type
	m := newOrdered()
	f, hasField := g.fields[path]
	if doc := sf.Tag.Get("doc"); doc != "" {
		m.set("description", doc)
		if hasField {
			md := doc + "\n\n`" + f.Env + "` · `--" + f.Flag + "`"
			if f.Live {
				md += " · reloads live"
			}
			m.set("markdownDescription", md)
		}
	}
	leaf := true
	switch {
	case t == durationType:
		m.set("type", []string{"string", "number"})
		m.set("pattern", durationPattern)
		m.set("minimum", 0)
	case t.Kind() == reflect.Struct:
		g.object(m, t, fv, path)
		leaf = false
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Struct:
		item := g.object(newOrdered(), t.Elem(), reflect.Zero(t.Elem()), path+"[]")
		item.set("type", "object")
		m.set("type", []string{"array", "null"})
		m.set("items", item)
		leaf = false
	case t.Kind() == reflect.Slice:
		items := newOrdered().set("type", scalarType(t.Elem()))
		if e := sf.Tag.Get("itemEnum"); e != "" {
			items.set("enum", strings.Split(e, ","))
		}
		m.set("type", []string{"array", "null"})
		m.set("items", items)
	case t.Kind() == reflect.Map:
		m.set("type", []string{"object", "null"})
		m.set("additionalProperties", newOrdered().set("type", scalarType(t.Elem())))
	case t == timePtrType:
		m.set("type", "string")
		m.set("format", "date-time")
	default:
		m.set("type", scalarType(t))
		g.constraints(m, sf, fv)
		if re, ok := schemaPatterns[path]; ok {
			pattern := re.String()
			if optionalPatterns[path] {
				pattern = "^$|" + pattern
			}
			m.set("pattern", pattern)
		}
	}
	if leaf {
		if def, ok := schemaDefault(fv); ok {
			m.set("default", def)
		}
		switch {
		case t == durationType:
			m.set("examples", []string{"30s"})
		case sf.Tag.Get("example") != "":
			var v any
			if json.Unmarshal([]byte(sf.Tag.Get("example")), &v) != nil {
				v = sf.Tag.Get("example")
			}
			m.set("examples", []any{v})
		}
		if sf.Tag.Get("secret") == "true" {
			m.set("writeOnly", true)
		}
		if hasField && f.Live {
			m.set("x-reload", "live")
		}
	}
	return m
}

// constraints applies the enum and range tags of a scalar.
func (g *schemaGen) constraints(m *orderedMap, sf reflect.StructField, fv reflect.Value) {
	t := sf.Type
	if e := sf.Tag.Get("enum"); e != "" {
		vals := strings.Split(e, ",")
		// A setting whose default is empty accepts the empty value too:
		// the default configuration document writes it out.
		if t.Kind() == reflect.String && fv.String() == "" {
			vals = append([]string{""}, vals...)
		}
		m.set("enum", vals)
	}
	num := func(tag string) (any, bool) {
		s := sf.Tag.Get(tag)
		if s == "" {
			return nil, false
		}
		switch t.Kind() {
		case reflect.Float32, reflect.Float64:
			f, err := strconv.ParseFloat(s, 64)
			return f, err == nil
		default:
			n, err := strconv.ParseInt(s, 10, 64)
			return n, err == nil
		}
	}
	if v, ok := num("min"); ok {
		m.set("minimum", v)
	}
	if v, ok := num("exclusiveMin"); ok {
		m.set("exclusiveMinimum", v)
	}
	if v, ok := num("max"); ok {
		m.set("maximum", v)
	}
}

// scalarType maps a Go kind to a JSON Schema type.
func scalarType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	}
	return "string"
}

// schemaDefault renders the default of a setting as the JSON value a
// configuration file would hold; empty defaults are left out.
func schemaDefault(v reflect.Value) (any, bool) {
	if !v.IsValid() {
		return nil, false
	}
	switch {
	case v.Type() == durationType:
		if v.Int() == 0 {
			return nil, false
		}
		return Duration(v.Int()).String(), true
	}
	switch v.Kind() {
	case reflect.Bool:
		return v.Bool(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint(), true
	case reflect.Float32, reflect.Float64:
		return v.Float(), true
	case reflect.String:
		if v.String() == "" {
			return nil, false
		}
		return v.String(), true
	case reflect.Slice:
		if v.Len() == 0 || v.Type().Elem().Kind() != reflect.String {
			return nil, false
		}
		out := make([]string, v.Len())
		for i := range out {
			out[i] = v.Index(i).String()
		}
		return out, true
	}
	return nil, false
}

// orderedMap is a JSON object that keeps the order its keys were added in,
// so the published schema reads like the configuration.
type orderedMap struct {
	keys []string
	vals map[string]any
}

func newOrdered() *orderedMap { return &orderedMap{vals: map[string]any{}} }

func (m *orderedMap) set(k string, v any) *orderedMap {
	if _, ok := m.vals[k]; !ok {
		m.keys = append(m.keys, k)
	}
	m.vals[k] = v
	return m
}

// MarshalJSON writes the keys in insertion order.
func (m *orderedMap) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range m.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, err := encodeJSON(k)
		if err != nil {
			return nil, err
		}
		b.Write(kb)
		b.WriteByte(':')
		vb, err := encodeJSON(m.vals[k])
		if err != nil {
			return nil, err
		}
		b.Write(vb)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// encodeJSON marshals without escaping <, > and &, which descriptions use.
func encodeJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}
