package openapi

import (
	"fmt"
	"net/http"
	"reflect"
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
	// OneOf lists the Go values or reflect.Types of a body that has one of several shapes; it is
	// used when Body is not set.
	OneOf []any
	// ContentType overrides application/json; when set and Body is nil the
	// response is documented as binary.
	ContentType string
	// Binary marks a response that may be binary, base64 text or a JSON envelope.
	Binary bool
	// BinaryTypes lists the possible binary media types.
	BinaryTypes []string
	// Also lists other media types the same status can carry, such as application/x-ndjson for a result
	// that can be streamed or application/problem+json for a failure that came before the work started.
	Also    []Alt
	Headers map[string]string
}

// Alt is another media type of a response.
type Alt struct {
	ContentType string
	// Body is a Go value or reflect.Type of the body. Without one the media type is documented as text.
	Body any
	// Description describes the text of a media type that has no Body.
	Description string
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
	// NoLookup marks an operation whose path names a subject, a host, a key of a map: nothing has to exist
	// under a name for it to be asked about, so an unknown one is no 404.
	NoLookup bool
	// NeedsScope marks an operation that asks for a key with a scope; a key without it is refused with 403.
	// The server fills it in from the scope it enforces for the operation.
	NeedsScope bool
	// Upstream marks a page operation that makes the browser load a URL without taking it from the request
	// (go back, reload), or that fetches one which the request names in a field of another name (the header
	// and footer templates of a PDF): the load can fail, which is a 502. Operations outside a session are
	// taken to load the page they are given, and so is any operation whose request has a url field.
	Upstream bool
	// Browser marks an operation of a session that asks the browser for something (its cookies, its storage)
	// through a page of the session, and opens one of its own when the session has none. A browser that has
	// died leaves the session with pages that are closed, which is a 409, or with no page to ask through and
	// none to open, which is a 503. The operations on a page say as much with their path.
	Browser bool
	// Idempotent documents that the operation honours an Idempotency-Key
	// header: a repeated key returns the first response.
	Idempotent bool
	// Cacheable names the operation as cache.operations does when the server can keep its results (the render
	// cache): the operation says that a Cache-Control request header is honoured and which response headers
	// tell a stored answer from a fresh one. Empty means the operation is never cached.
	Cacheable string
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
	b.errStatus = []int{400, 401, 403, 404, 409, 413, 415, 422, 429, 500, 501, 502, 503, 504}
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
	case 415:
		return "The request body is not JSON: send Content-Type: application/json."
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

// isProblem reports whether a response body is the problem type of the document, which is sent as
// application/problem+json.
func (b *Builder) isProblem(body any) bool {
	if b.problem == nil || body == nil {
		return false
	}
	return valueType(body) == valueType(b.problem)
}

// valueType returns the type described by a Go value or a reflect.Type.
func valueType(v any) reflect.Type {
	if t, ok := v.(reflect.Type); ok {
		return t
	}
	return reflect.TypeOf(v)
}

// isStructuredType reports whether a media type carries a JSON or YAML document, which a client
// reads as an object whatever its serialisation.
func isStructuredType(mediaType string) bool {
	switch mediaType {
	case "application/json", "application/yaml", "application/x-yaml", "text/yaml":
		return true
	}
	return strings.HasSuffix(mediaType, "+json") || strings.HasSuffix(mediaType, "+yaml")
}

// documentSchema is the schema of a response that is a whole document: an object of any shape.
func documentSchema() *Schema {
	return &Schema{Type: "object", AdditionalProperties: true, Description: "A JSON or YAML document."}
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
		resp.Headers.Set("X-Request-ID", &Header{Description: "Unique id of the request.", Schema: StringSchema("")})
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
		case op.SSE && r.Body == nil:
			// What the stream sends, not what a refusal of it does (a problem document, which has a body of its own).
			resp.Content = content("text/event-stream", &Schema{Type: "string", Description: "Server-Sent Events stream. Each event has an `event:` type and a JSON `data:` payload."}, nil)
		case r.Binary:
			resp.Content = NewOrderedMap[*MediaType]()
			types := r.BinaryTypes
			if len(types) == 0 {
				types = []string{"application/octet-stream"}
			}
			for _, ct := range types {
				if isStructuredType(ct) {
					resp.Content.Set(ct, &MediaType{Schema: documentSchema()})
					continue
				}
				resp.Content.Set(ct, &MediaType{Schema: &Schema{Type: "string", Format: "binary"}})
			}
			resp.Content.Set("text/plain", &MediaType{Schema: &Schema{Type: "string", ContentEncoding: "base64", Description: "Base64 encoded data when encoding=base64 is requested."}})
			if r.Body != nil {
				resp.Content.Set("application/json", &MediaType{Schema: b.Gen.SchemaOf(r.Body)})
			}
		case len(r.OneOf) > 0 && r.Body == nil:
			alt := &Schema{}
			for _, o := range r.OneOf {
				alt.OneOf = append(alt.OneOf, b.Gen.SchemaOf(o))
			}
			ct := r.ContentType
			if ct == "" {
				ct = "application/json"
			}
			resp.Content = content(ct, alt, nil)
		case r.Body != nil:
			ct := r.ContentType
			if ct == "" {
				ct = "application/json"
				if b.isProblem(r.Body) {
					ct = "application/problem+json"
				}
			}
			resp.Content = content(ct, b.Gen.SchemaOf(r.Body), nil)
		case r.ContentType != "" && isStructuredType(r.ContentType):
			resp.Content = content(r.ContentType, documentSchema(), nil)
		case r.ContentType != "":
			resp.Content = content(r.ContentType, &Schema{Type: "string"}, nil)
		}
		for _, a := range r.Also {
			if resp.Content == nil {
				resp.Content = NewOrderedMap[*MediaType]()
			}
			if a.Body != nil {
				resp.Content.Set(a.ContentType, &MediaType{Schema: b.Gen.SchemaOf(a.Body)})
				continue
			}
			resp.Content.Set(a.ContentType, &MediaType{Schema: &Schema{Type: "string", Description: a.Description}})
		}
		o.Responses.Set(fmt.Sprint(r.Status), resp)
	}
	// Standard error responses.
	if b.problem != nil {
		statuses := []int{500}
		if takesInput(op) {
			// An operation that takes no input has nothing to refuse. An identifier in the path that is
			// not known is a 404; the ones that are checked for their form say so in their own responses.
			statuses = append(statuses, 400)
		}
		if !op.NoAuth {
			// A key is asked for, and the rate limit counts the requests that carry one. A key that may
			// do less than the operation needs is refused, where the operation needs a scope at all.
			statuses = append(statuses, 401, 429)
			if op.NeedsScope {
				statuses = append(statuses, 403)
			}
		}
		if op.Heavy {
			statuses = append(statuses, 403, 404, 503, 504)
			if loadsURL(op, path) {
				statuses = append(statuses, 502)
			}
			if runsScript(op) {
				// The page's JavaScript threw. Only a request that carries a script of the caller's can make it.
				statuses = append(statuses, 422)
			}
		}
		if strings.Contains(path, "{") && !op.NoLookup {
			// What the path names is not there: a session, a page, a job, a request.
			statuses = append(statuses, 404)
		}
		if strings.Contains(path, "{sessionId}") {
			// Whatever is asked of a page waits for the page, and the page can stay busy for longer than
			// the request can wait (504). A request that needs a browser slot (503) says so with Heavy.
			statuses = append(statuses, 504)
			switch {
			case strings.Contains(path, "{pageId}"):
				// A page that closed, or crashed, and has not been forgotten yet answers every operation
				// on it with a conflict.
				statuses = append(statuses, 409)
			case op.Browser:
				statuses = append(statuses, 409, 503)
			}
		}
		if op.Request != nil {
			// The body is read, and it is JSON.
			statuses = append(statuses, 413, 415)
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
	if op.Cacheable != "" {
		o.Extensions["x-surfmonkey-cacheable"] = op.Cacheable
		o.Parameters = append(o.Parameters, &Parameter{Name: "Cache-Control", In: "header", Description: "Only has an effect when the server keeps results (cache.enabled). `no-store`: neither look for a stored result nor keep this one. `no-cache` or `max-age=0`: do not use a stored result; render a fresh one and keep it. `max-age=N`: use a stored result only when it is at most N seconds old.", Schema: &Schema{Type: "string"}})
		if resp, ok := o.Responses.Get("200"); ok && resp.Headers != nil {
			resp.Headers.Set("Surfmonkey-Cache", &Header{Description: "Present when the server keeps results: `hit` (a stored result, as it was rendered), `miss` (rendered for this request and kept), `refresh` (rendered because the request asked for a fresh result, and kept) or `bypass` (rendered and not kept: the request is not one that can be kept).", Schema: StringSchema("")})
			resp.Headers.Set("Age", &Header{Description: "On a `hit`: seconds since the stored result was rendered.", Schema: IntSchema("")})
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

// takesInput reports whether an operation reads anything from the caller besides the identifiers in its path.
func takesInput(op Op) bool {
	if op.Request != nil {
		return true
	}
	for _, p := range op.Params {
		if p.In != "path" {
			return true
		}
	}
	return false
}

// scriptFields are the request fields that hold JavaScript of the caller's. A list of steps can as well (a
// sequence of actions has an evaluate step), which is what a field of that name is when it is a list: the
// number of steps a mouse move is cut into is not.
var scriptFields = map[string]bool{"waitForFunction": true, "expression": true, "function": true, "steps": true}

// runsScript reports whether the request of an operation can carry JavaScript of the caller's: the only way for
// the page's script to throw into the answer (422). A click that finds no element is a 404 and a navigation that
// fails a 502; neither runs a script that can throw.
func runsScript(op Op) bool {
	return op.Request != nil && hasJSONField(valueType(op.Request), scriptFields, 0)
}

// hasJSONField reports whether the struct has a field, or embeds a struct that has one, with one of the names.
func hasJSONField(t reflect.Type, names map[string]bool, depth int) bool {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct || depth > 4 {
		return false
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && name == "" {
			if hasJSONField(f.Type, names, depth+1) {
				return true
			}
			continue
		}
		if names[name] && (name != "steps" || f.Type.Kind() == reflect.Slice) {
			return true
		}
	}
	return false
}

// loadsURL reports whether an operation can fail because a page could not be loaded. A click or a typed key
// cannot, so the 502 of a failed load is not listed for them.
func loadsURL(op Op, path string) bool {
	if op.Upstream {
		return true
	}
	// Under a session a url field can as well filter cookies or name what to wait for, so the page
	// operations that load say so with Upstream. A one-shot operation loads the page it is given, in
	// whatever way it names it (a url, the two sides of a comparison, the documents of a merge).
	return !strings.HasPrefix(path, "/api/v1/sessions")
}
