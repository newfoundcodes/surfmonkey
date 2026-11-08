// Package openapi builds an OpenAPI 3.1 document from Go types and route
// metadata registered by the HTTP router. It has no external dependencies and
// keeps declaration order so the generated document is stable and readable.
package openapi

import (
	"bytes"
	"encoding/json"
	"sort"
)

// OrderedMap is a JSON object that preserves insertion order.
type OrderedMap[T any] struct {
	keys   []string
	values map[string]T
}

// NewOrderedMap creates an empty ordered map.
func NewOrderedMap[T any]() *OrderedMap[T] {
	return &OrderedMap[T]{values: map[string]T{}}
}

// Set stores a value, keeping the original position of existing keys.
func (m *OrderedMap[T]) Set(key string, value T) {
	if m.values == nil {
		m.values = map[string]T{}
	}
	if _, ok := m.values[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.values[key] = value
}

// Get returns a value.
func (m *OrderedMap[T]) Get(key string) (T, bool) {
	if m == nil || m.values == nil {
		var zero T
		return zero, false
	}
	v, ok := m.values[key]
	return v, ok
}

// Keys returns the keys in insertion order.
func (m *OrderedMap[T]) Keys() []string {
	if m == nil {
		return nil
	}
	return append([]string{}, m.keys...)
}

// Len returns the number of entries.
func (m *OrderedMap[T]) Len() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}

// Sort orders the keys alphabetically.
func (m *OrderedMap[T]) Sort() {
	if m != nil {
		sort.Strings(m.keys)
	}
}

// MarshalJSON implements json.Marshaler.
func (m *OrderedMap[T]) MarshalJSON() ([]byte, error) {
	if m == nil || len(m.keys) == 0 {
		return []byte("{}"), nil
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range m.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		vb, err := json.Marshal(m.values[k])
		if err != nil {
			return nil, err
		}
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// UnmarshalJSON implements json.Unmarshaler (order follows the document).
func (m *OrderedMap[T]) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') {
		return &json.UnmarshalTypeError{Value: "non-object", Type: nil}
	}
	m.keys = nil
	m.values = map[string]T{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		key := kt.(string)
		var v T
		if err := dec.Decode(&v); err != nil {
			return err
		}
		m.Set(key, v)
	}
	_, err = dec.Token()
	return err
}

// Spec is the root OpenAPI document.
type Spec struct {
	OpenAPI      string                 `json:"openapi"`
	Info         Info                   `json:"info"`
	Servers      []Server               `json:"servers,omitempty"`
	Tags         []Tag                  `json:"tags,omitempty"`
	Paths        *OrderedMap[*PathItem] `json:"paths"`
	Components   *Components            `json:"components,omitempty"`
	Security     []SecurityRequirement  `json:"security,omitempty"`
	ExternalDocs *ExternalDocs          `json:"externalDocs,omitempty"`
	// Extensions holds document level x- vendor extensions such as the
	// automation step catalogue.
	Extensions map[string]any `json:"-"`
}

// MarshalJSON includes document level extensions.
func (s Spec) MarshalJSON() ([]byte, error) {
	type plain Spec
	return marshalWithExtensions(plain(s), s.Extensions)
}

// Info describes the API.
type Info struct {
	Title          string   `json:"title"`
	Summary        string   `json:"summary,omitempty"`
	Description    string   `json:"description,omitempty"`
	TermsOfService string   `json:"termsOfService,omitempty"`
	Contact        *Contact `json:"contact,omitempty"`
	License        *License `json:"license,omitempty"`
	Version        string   `json:"version"`
}

// Contact information.
type Contact struct {
	Name  string `json:"name,omitempty"`
	URL   string `json:"url,omitempty"`
	Email string `json:"email,omitempty"`
}

// License information.
type License struct {
	Name       string `json:"name"`
	Identifier string `json:"identifier,omitempty"`
	URL        string `json:"url,omitempty"`
}

// Server is an API server.
type Server struct {
	URL         string                     `json:"url"`
	Description string                     `json:"description,omitempty"`
	Variables   map[string]*ServerVariable `json:"variables,omitempty"`
}

// ServerVariable is a server URL template variable.
type ServerVariable struct {
	Enum        []string `json:"enum,omitempty"`
	Default     string   `json:"default"`
	Description string   `json:"description,omitempty"`
}

// Tag groups operations.
type Tag struct {
	Name         string         `json:"name"`
	Description  string         `json:"description,omitempty"`
	ExternalDocs *ExternalDocs  `json:"externalDocs,omitempty"`
	Extensions   map[string]any `json:"-"`
}

// MarshalJSON includes extensions.
func (t Tag) MarshalJSON() ([]byte, error) {
	type plain Tag
	return marshalWithExtensions(plain(t), t.Extensions)
}

// ExternalDocs links to documentation.
type ExternalDocs struct {
	Description string `json:"description,omitempty"`
	URL         string `json:"url"`
}

// PathItem holds the operations of one path.
type PathItem struct {
	Summary     string       `json:"summary,omitempty"`
	Description string       `json:"description,omitempty"`
	Get         *Operation   `json:"get,omitempty"`
	Put         *Operation   `json:"put,omitempty"`
	Post        *Operation   `json:"post,omitempty"`
	Delete      *Operation   `json:"delete,omitempty"`
	Options     *Operation   `json:"options,omitempty"`
	Head        *Operation   `json:"head,omitempty"`
	Patch       *Operation   `json:"patch,omitempty"`
	Parameters  []*Parameter `json:"parameters,omitempty"`
}

// Set assigns an operation for a method.
func (p *PathItem) Set(method string, op *Operation) {
	switch method {
	case "GET":
		p.Get = op
	case "PUT":
		p.Put = op
	case "POST":
		p.Post = op
	case "DELETE":
		p.Delete = op
	case "OPTIONS":
		p.Options = op
	case "HEAD":
		p.Head = op
	case "PATCH":
		p.Patch = op
	}
}

// Operations returns method/operation pairs in a stable order.
func (p *PathItem) Operations() []struct {
	Method string
	Op     *Operation
} {
	var out []struct {
		Method string
		Op     *Operation
	}
	add := func(m string, op *Operation) {
		if op != nil {
			out = append(out, struct {
				Method string
				Op     *Operation
			}{m, op})
		}
	}
	add("GET", p.Get)
	add("POST", p.Post)
	add("PUT", p.Put)
	add("PATCH", p.Patch)
	add("DELETE", p.Delete)
	add("HEAD", p.Head)
	add("OPTIONS", p.Options)
	return out
}

// Operation is one API operation.
type Operation struct {
	Tags         []string               `json:"tags,omitempty"`
	Summary      string                 `json:"summary,omitempty"`
	Description  string                 `json:"description,omitempty"`
	ExternalDocs *ExternalDocs          `json:"externalDocs,omitempty"`
	OperationID  string                 `json:"operationId,omitempty"`
	Parameters   []*Parameter           `json:"parameters,omitempty"`
	RequestBody  *RequestBody           `json:"requestBody,omitempty"`
	Responses    *OrderedMap[*Response] `json:"responses"`
	Deprecated   bool                   `json:"deprecated,omitempty"`
	Security     []SecurityRequirement  `json:"security,omitempty"`
	Extensions   map[string]any         `json:"-"`
}

// MarshalJSON includes x- extensions.
func (o Operation) MarshalJSON() ([]byte, error) {
	type plain Operation
	return marshalWithExtensions(plain(o), o.Extensions)
}

// Parameter is a path, query or header parameter.
type Parameter struct {
	Name            string  `json:"name"`
	In              string  `json:"in"`
	Description     string  `json:"description,omitempty"`
	Required        bool    `json:"required,omitempty"`
	Deprecated      bool    `json:"deprecated,omitempty"`
	AllowEmptyValue bool    `json:"allowEmptyValue,omitempty"`
	Style           string  `json:"style,omitempty"`
	Explode         *bool   `json:"explode,omitempty"`
	Schema          *Schema `json:"schema,omitempty"`
	Example         any     `json:"example,omitempty"`
}

// RequestBody describes a request payload.
type RequestBody struct {
	Description string                  `json:"description,omitempty"`
	Content     *OrderedMap[*MediaType] `json:"content"`
	Required    bool                    `json:"required,omitempty"`
}

// MediaType describes a payload for one content type.
type MediaType struct {
	Schema   *Schema             `json:"schema,omitempty"`
	Example  any                 `json:"example,omitempty"`
	Examples map[string]*Example `json:"examples,omitempty"`
	Encoding map[string]any      `json:"encoding,omitempty"`
}

// Example is a named example.
type Example struct {
	Summary       string `json:"summary,omitempty"`
	Description   string `json:"description,omitempty"`
	Value         any    `json:"value,omitempty"`
	ExternalValue string `json:"externalValue,omitempty"`
}

// Response describes a response.
type Response struct {
	Ref         string                  `json:"$ref,omitempty"`
	Description string                  `json:"description,omitempty"`
	Headers     *OrderedMap[*Header]    `json:"headers,omitempty"`
	Content     *OrderedMap[*MediaType] `json:"content,omitempty"`
}

// Header describes a response header.
type Header struct {
	Description string  `json:"description,omitempty"`
	Schema      *Schema `json:"schema,omitempty"`
	Required    bool    `json:"required,omitempty"`
}

// Components holds reusable objects.
type Components struct {
	Schemas         *OrderedMap[*Schema]         `json:"schemas,omitempty"`
	Responses       *OrderedMap[*Response]       `json:"responses,omitempty"`
	Parameters      *OrderedMap[*Parameter]      `json:"parameters,omitempty"`
	SecuritySchemes *OrderedMap[*SecurityScheme] `json:"securitySchemes,omitempty"`
	Headers         *OrderedMap[*Header]         `json:"headers,omitempty"`
}

// SecurityScheme describes an authentication method.
type SecurityScheme struct {
	Type         string `json:"type"`
	Description  string `json:"description,omitempty"`
	Name         string `json:"name,omitempty"`
	In           string `json:"in,omitempty"`
	Scheme       string `json:"scheme,omitempty"`
	BearerFormat string `json:"bearerFormat,omitempty"`
}

// SecurityRequirement maps scheme names to scopes.
type SecurityRequirement map[string][]string

// Schema is a JSON Schema (2020-12 dialect as used by OpenAPI 3.1).
type Schema struct {
	Ref                  string               `json:"$ref,omitempty"`
	Type                 any                  `json:"type,omitempty"`
	Format               string               `json:"format,omitempty"`
	Title                string               `json:"title,omitempty"`
	Description          string               `json:"description,omitempty"`
	Default              any                  `json:"default,omitempty"`
	Example              any                  `json:"example,omitempty"`
	Examples             []any                `json:"examples,omitempty"`
	Enum                 []any                `json:"enum,omitempty"`
	Const                any                  `json:"const,omitempty"`
	Properties           *OrderedMap[*Schema] `json:"properties,omitempty"`
	Required             []string             `json:"required,omitempty"`
	AdditionalProperties any                  `json:"additionalProperties,omitempty"`
	Items                *Schema              `json:"items,omitempty"`
	MinItems             *int                 `json:"minItems,omitempty"`
	MaxItems             *int                 `json:"maxItems,omitempty"`
	UniqueItems          bool                 `json:"uniqueItems,omitempty"`
	Minimum              *float64             `json:"minimum,omitempty"`
	Maximum              *float64             `json:"maximum,omitempty"`
	ExclusiveMinimum     *float64             `json:"exclusiveMinimum,omitempty"`
	ExclusiveMaximum     *float64             `json:"exclusiveMaximum,omitempty"`
	MinLength            *int                 `json:"minLength,omitempty"`
	MaxLength            *int                 `json:"maxLength,omitempty"`
	Pattern              string               `json:"pattern,omitempty"`
	OneOf                []*Schema            `json:"oneOf,omitempty"`
	AnyOf                []*Schema            `json:"anyOf,omitempty"`
	AllOf                []*Schema            `json:"allOf,omitempty"`
	Not                  *Schema              `json:"not,omitempty"`
	ReadOnly             bool                 `json:"readOnly,omitempty"`
	WriteOnly            bool                 `json:"writeOnly,omitempty"`
	Deprecated           bool                 `json:"deprecated,omitempty"`
	ContentEncoding      string               `json:"contentEncoding,omitempty"`
	ContentMediaType     string               `json:"contentMediaType,omitempty"`
	Discriminator        *Discriminator       `json:"discriminator,omitempty"`
	Extensions           map[string]any       `json:"-"`
}

// Discriminator helps clients pick a oneOf branch.
type Discriminator struct {
	PropertyName string            `json:"propertyName"`
	Mapping      map[string]string `json:"mapping,omitempty"`
}

// MarshalJSON includes x- extensions.
func (s Schema) MarshalJSON() ([]byte, error) {
	type plain Schema
	return marshalWithExtensions(plain(s), s.Extensions)
}

// marshalWithExtensions marshals v and merges extra keys.
func marshalWithExtensions(v any, ext map[string]any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(ext) == 0 {
		return b, nil
	}
	keys := make([]string, 0, len(ext))
	for k := range ext {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var buf bytes.Buffer
	buf.Write(b[:len(b)-1])
	for _, k := range keys {
		if len(buf.Bytes()) > 1 {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		vb, err := json.Marshal(ext[k])
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// RefSchema returns a reference to a component schema.
func RefSchema(name string) *Schema {
	return &Schema{Ref: "#/components/schemas/" + name}
}

// StringSchema returns a string schema with a description.
func StringSchema(desc string) *Schema { return &Schema{Type: "string", Description: desc} }

// IntSchema returns an integer schema.
func IntSchema(desc string) *Schema { return &Schema{Type: "integer", Description: desc} }

// BoolSchema returns a boolean schema.
func BoolSchema(desc string) *Schema { return &Schema{Type: "boolean", Description: desc} }

// AnySchema returns a schema accepting any value.
func AnySchema(desc string) *Schema { return &Schema{Description: desc} }

// MarshalIndent renders the spec as indented JSON.
func (s *Spec) MarshalIndent() ([]byte, error) {
	return json.MarshalIndent(s, "", "  ")
}
