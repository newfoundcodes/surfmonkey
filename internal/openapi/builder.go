package openapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Param describes a path, query or header parameter of an operation.
type Param struct {
	Name        string
	In          string // path, query, header
	Description string
	Required    bool
	Type        string // string, integer, number, boolean
	Enum        []string
	Example     any
	Default     any
}

// Resp describes a documented response.
type Resp struct {
	Status      int
	Description string
	// Body is a Go value or reflect.Type describing the JSON body.
	Body any
	// ContentType overrides application/json; when set and Body is nil the
	// response is documented as binary.
	ContentType string
	// Binary marks a response that may be binary, base64 text or a JSON envelope.
	Binary bool
	// BinaryTypes lists the possible binary media types.
	BinaryTypes []string
	Headers     map[string]string
}

// Op is the metadata of one route.
type Op struct {
	ID          string
	Summary     string
	Description string
	Tags        []string
	Params      []Param
	// Request is a Go value or reflect.Type for the JSON request body.
	Request         any
	RequestDesc     string
	RequestOptional bool
	RequestExample  any
	Responses       []Resp
	Deprecated      bool
	// Sunset is the date after which a deprecated operation may be removed
	// (sent as the Sunset header, RFC 8594). Zero means not announced.
	Sunset time.Time
	// Replacement names the operation that supersedes a deprecated one.
	Replacement string
	// NoAuth documents the operation as public.
	NoAuth bool
	// Admin documents the operation as requiring the admin key.
	Admin bool
	// SSE documents a text/event-stream response.
	SSE bool
	// Heavy marks operations that use a browser slot (documented and rate limited).
	Heavy bool
	// Idempotent documents that the operation honours an Idempotency-Key
	// header: a repeated key returns the first response.
	Idempotent bool
	// CodeSamples adds x-codeSamples for documentation renderers.
	CodeSamples []CodeSample
	Extensions  map[string]any
	// Internal keeps an operation out of the document (diagnostic routes
	// such as /debug/pprof) while it still goes through the router.
	Internal bool
}

// CodeSample is a documentation code sample.
type CodeSample struct {
	Lang   string `json:"lang"`
	Label  string `json:"label,omitempty"`
	Source string `json:"source"`
}

// Builder accumulates operations and produces the Spec.
type Builder struct {
	Spec      *Spec
	Gen       *Generator
	tags      map[string]string
	tagOrder  []string
	problem   any
	opIDs     map[string]bool
	errStatus []int
}

// NewBuilder creates a builder with security schemes and common responses.
func NewBuilder(info Info, problemType any) *Builder {
	b := &Builder{
		Spec: &Spec{
			OpenAPI: "3.1.0",
			Info:    info,
			Paths:   NewOrderedMap[*PathItem](),
			Components: &Components{
				Schemas:         NewOrderedMap[*Schema](),
				Responses:       NewOrderedMap[*Response](),
				SecuritySchemes: NewOrderedMap[*SecurityScheme](),
				Headers:         NewOrderedMap[*Header](),
			},
		},
		Gen:     NewGenerator(),
		tags:    map[string]string{},
		problem: problemType,
		opIDs:   map[string]bool{},
	}
	b.Gen.Components = b.Spec.Components.Schemas
	b.Spec.Components.SecuritySchemes.Set("apiKey", &SecurityScheme{Type: "apiKey", In: "header", Name: "X-API-Key", Description: "API key configured in security.apiKeys. The header name is configurable."})
	b.Spec.Components.SecuritySchemes.Set("bearer", &SecurityScheme{Type: "http", Scheme: "bearer", Description: "API key sent as a Bearer token."})
	b.Spec.Components.SecuritySchemes.Set("adminKey", &SecurityScheme{Type: "apiKey", In: "header", Name: "X-API-Key", Description: "Admin key configured in security.adminKeys."})
	b.Spec.Security = []SecurityRequirement{{"apiKey": {}}, {"bearer": {}}}
	b.Spec.Components.Headers.Set("X-Request-ID", &Header{Description: "Unique id of the request, echoed from the request when supplied.", Schema: StringSchema("")})
	b.Spec.Components.Headers.Set("X-Surfmonkey-Duration", &Header{Description: "Server side processing time in milliseconds.", Schema: IntSchema("")})
	b.errStatus = []int{400, 401, 403, 404, 409, 413, 422, 429, 500, 501, 502, 503, 504}
	if problemType != nil {
		problemRef := b.Gen.SchemaOf(problemType)
		for _, st := range b.errStatus {
			b.Spec.Components.Responses.Set(fmt.Sprint(st), &Response{
				Description: http.StatusText(st) + ". " + errorDescription(st),
				Content:     content("application/problem+json", problemRef, nil),
			})
		}
	}
	return b
}

func errorDescription(status int) string {
	switch status {
	case 400:
		return "The request body or parameters are invalid."
	case 401:
		return "No valid API key was supplied."
	case 403:
		return "The URL is denied by the URL policy or the key lacks admin rights."
	case 404:
		return "The session, page, job or element does not exist."
	case 409:
		return "The resource is in a conflicting state (for example a closed page)."
	case 413:
		return "The request body is too large."
	case 422:
		return "Client supplied JavaScript threw an exception."
	case 429:
		return "A rate limit or capacity limit was exceeded."
	case 500:
		return "Unexpected server error."
	case 501:
		return "The feature is disabled or unsupported by the browser."
	case 502:
		return "The browser could not load the page or the page returned an HTTP error."
	case 503:
		return "No browser is available."
	case 504:
		return "The operation did not finish within the timeout."
	}
	return ""
}

func content(mediaType string, schema *Schema, example any) *OrderedMap[*MediaType] {
	m := NewOrderedMap[*MediaType]()
	m.Set(mediaType, &MediaType{Schema: schema, Example: example})
	return m
}

// Tag registers a tag with a description. Tags appear in registration order.
func (b *Builder) Tag(name, description string) {
	if _, ok := b.tags[name]; !ok {
		b.tagOrder = append(b.tagOrder, name)
	}
	b.tags[name] = description
}

// Add registers an operation.
func (b *Builder) Add(method, path string, op Op) error {
	method = strings.ToUpper(method)
	if op.ID == "" {
		return fmt.Errorf("operation %s %s has no id", method, path)
	}
	if b.opIDs[op.ID] {
		return fmt.Errorf("duplicate operation id %q", op.ID)
	}
	b.opIDs[op.ID] = true
	if op.Internal {
		return nil
	}
	item, ok := b.Spec.Paths.Get(path)
	if !ok {
		item = &PathItem{}
		b.Spec.Paths.Set(path, item)
	}
	o := &Operation{
		OperationID: op.ID,
		Summary:     op.Summary,
		Description: op.Description,
		Tags:        op.Tags,
		Deprecated:  op.Deprecated,
		Responses:   NewOrderedMap[*Response](),
		Extensions:  map[string]any{},
	}
	for k, v := range op.Extensions {
		o.Extensions[k] = v
	}
	for _, t := range op.Tags {
		if _, ok := b.tags[t]; !ok {
			b.Tag(t, "")
		}
	}
	// Path parameters are derived from the route pattern.
	seen := map[string]bool{}
	for _, seg := range strings.Split(path, "/") {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			name := strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}")
			name = strings.TrimSuffix(name, "...")
			seen[name] = true
			p := &Parameter{Name: name, In: "path", Required: true, Schema: StringSchema("")}
			for _, pp := range op.Params {
				if pp.In == "path" && pp.Name == name {
					p.Description = pp.Description
					p.Example = pp.Example
				}
			}
			if p.Description == "" {
				p.Description = defaultPathParamDoc(name)
			}
			o.Parameters = append(o.Parameters, p)
		}
	}
	for _, pp := range op.Params {
		if pp.In == "path" && seen[pp.Name] {
			continue
		}
		schema := &Schema{Type: pp.Type}
		if pp.Type == "" {
			schema.Type = "string"
		}
		for _, e := range pp.Enum {
			schema.Enum = append(schema.Enum, e)
		}
		if pp.Default != nil {
			schema.Default = pp.Default
		}
		in := pp.In
		if in == "" {
			in = "query"
		}
		o.Parameters = append(o.Parameters, &Parameter{Name: pp.Name, In: in, Description: pp.Description, Required: pp.Required, Schema: schema, Example: pp.Example})
	}
	if op.Request != nil {
		o.RequestBody = &RequestBody{Description: op.RequestDesc, Required: !op.RequestOptional, Content: content("application/json", b.Gen.SchemaOf(op.Request), op.RequestExample)}
	}
	if len(op.Responses) == 0 {
		op.Responses = []Resp{{Status: 200, Description: "Success."}}
	}
	for _, r := range op.Responses {
		resp := &Response{Description: r.Description, Headers: NewOrderedMap[*Header]()}
		resp.Headers.Set("X-Request-ID", &Header{Description: "Unique id of the request."})
		if r.Status >= 200 && r.Status < 300 {
			resp.Headers.Set("X-Surfmonkey-Duration", &Header{Description: "Server side processing time in milliseconds.", Schema: IntSchema("")})
		}
		headerNames := make([]string, 0, len(r.Headers))
		for k := range r.Headers {
			headerNames = append(headerNames, k)
		}
		sort.Strings(headerNames)
		for _, k := range headerNames {
			resp.Headers.Set(k, &Header{Description: r.Headers[k], Schema: StringSchema("")})
		}
		switch {
		case op.SSE:
			resp.Content = content("text/event-stream", &Schema{Type: "string", Description: "Server-Sent Events stream. Each event has an `event:` type and a JSON `data:` payload."}, nil)
		case r.Binary:
			resp.Content = NewOrderedMap[*MediaType]()
			types := r.BinaryTypes
			if len(types) == 0 {
				types = []string{"application/octet-stream"}
			}
			for _, ct := range types {
				resp.Content.Set(ct, &MediaType{Schema: &Schema{Type: "string", Format: "binary"}})
			}
			resp.Content.Set("text/plain", &MediaType{Schema: &Schema{Type: "string", ContentEncoding: "base64", Description: "Base64 encoded data when encoding=base64 is requested."}})
			if r.Body != nil {
				resp.Content.Set("application/json", &MediaType{Schema: b.Gen.SchemaOf(r.Body)})
			}
		case r.Body != nil:
			ct := r.ContentType
			if ct == "" {
				ct = "application/json"
			}
			resp.Content = content(ct, b.Gen.SchemaOf(r.Body), nil)
		case r.ContentType != "":
			resp.Content = content(r.ContentType, &Schema{Type: "string"}, nil)
		}
		o.Responses.Set(fmt.Sprint(r.Status), resp)
	}
	// Standard error responses.
	if b.problem != nil {
		statuses := []int{400, 401, 429, 500}
		if op.Admin {
			statuses = append(statuses, 403)
		}
		if op.Heavy {
			statuses = append(statuses, 403, 404, 409, 422, 502, 503, 504)
		}
		if strings.Contains(path, "{") {
			statuses = append(statuses, 404, 409)
		}
		if op.Request != nil {
			statuses = append(statuses, 413)
		}
		sort.Ints(statuses)
		last := 0
		for _, st := range statuses {
			if st == last {
				continue
			}
			last = st
			key := fmt.Sprint(st)
			if _, exists := o.Responses.Get(key); exists {
				continue
			}
			o.Responses.Set(key, &Response{Ref: "#/components/responses/" + key})
		}
	}
	switch {
	case op.NoAuth:
		o.Security = []SecurityRequirement{{}}
	case op.Admin:
		o.Security = []SecurityRequirement{{"adminKey": {}}}
	}
	if op.Heavy {
		o.Extensions["x-surfmonkey-browser-slot"] = true
	}
	if op.SSE {
		o.Extensions["x-surfmonkey-sse"] = true
	}
	if op.Deprecated {
		o.Deprecated = true
		if !op.Sunset.IsZero() {
			o.Extensions["x-sunset"] = op.Sunset.UTC().Format(time.RFC3339)
		}
		if op.Replacement != "" {
			o.Extensions["x-surfmonkey-replacement"] = op.Replacement
		}
	}
	if op.Idempotent {
		o.Extensions["x-surfmonkey-idempotent"] = true
		o.Parameters = append(o.Parameters, &Parameter{Name: "Idempotency-Key", In: "header", Description: "Client chosen key (at most 255 characters). Repeating a request with the same key within the retention window returns the stored response with Idempotency-Replayed: true instead of running it again; reusing a key with a different body is rejected with 422.", Schema: &Schema{Type: "string"}})
		if b.problem != nil {
			for _, st := range []int{409, 422} {
				key := fmt.Sprint(st)
				if _, exists := o.Responses.Get(key); !exists {
					o.Responses.Set(key, &Response{Ref: "#/components/responses/" + key})
				}
			}
		}
	}
	if len(op.CodeSamples) > 0 {
		o.Extensions["x-codeSamples"] = op.CodeSamples
	}
	if len(o.Extensions) == 0 {
		o.Extensions = nil
	}
	item.Set(method, o)
	return nil
}

func defaultPathParamDoc(name string) string {
	switch name {
	case "sessionId", "id":
		return "Identifier returned when the resource was created."
	case "pageId":
		return "Page identifier returned when the page was created."
	case "jobId":
		return "Job identifier."
	case "requestId":
		return "Browser request id from the network log."
	case "ruleId":
		return "Interception rule id."
	case "scriptId":
		return "Init script id."
	case "guid":
		return "Download id."
	case "name":
		return "Resource name."
	}
	return "Path parameter."
}

// Finish assembles tags and returns the spec.
func (b *Builder) Finish() *Spec {
	b.Spec.Tags = nil
	for _, name := range b.tagOrder {
		b.Spec.Tags = append(b.Spec.Tags, Tag{Name: name, Description: b.tags[name]})
	}
	return b.Spec
}

// JSON renders the spec as indented JSON.
func (s *Spec) JSON() ([]byte, error) {
	return s.MarshalIndent()
}

// YAML renders the spec as YAML while keeping key order.
func (s *Spec) YAML() ([]byte, error) {
	js, err := s.MarshalIndent()
	if err != nil {
		return nil, err
	}
	var node yaml.Node
	if err := yaml.Unmarshal(js, &node); err != nil {
		return nil, err
	}
	blockStyle(&node)
	return yaml.Marshal(&node)
}

// blockStyle converts the flow style of a node tree parsed from JSON into
// readable block style YAML.
func blockStyle(n *yaml.Node) {
	if n == nil {
		return
	}
	switch n.Kind {
	case yaml.MappingNode, yaml.SequenceNode, yaml.DocumentNode:
		n.Style = 0
	case yaml.ScalarNode:
		if n.Tag == "!!str" {
			n.Style = 0
			if n.Value == "" || strings.ContainsAny(n.Value, "\n") {
				n.Style = yaml.DoubleQuotedStyle
				if strings.Contains(n.Value, "\n") {
					n.Style = yaml.LiteralStyle
				}
			}
		} else {
			n.Style = 0
		}
	}
	for _, c := range n.Content {
		blockStyle(c)
	}
}

// Stats summarises the document.
type Stats struct {
	Paths      int `json:"paths"`
	Operations int `json:"operations"`
	Schemas    int `json:"schemas"`
	Tags       int `json:"tags"`
}

// Stats counts paths, operations and schemas.
func (s *Spec) Stats() Stats {
	st := Stats{Paths: s.Paths.Len(), Tags: len(s.Tags)}
	for _, k := range s.Paths.Keys() {
		item, _ := s.Paths.Get(k)
		st.Operations += len(item.Operations())
	}
	if s.Components != nil && s.Components.Schemas != nil {
		st.Schemas = s.Components.Schemas.Len()
	}
	return st
}
