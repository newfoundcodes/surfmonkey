package main

import (
	"fmt"
	"net/url"
	"strings"
)

// secKind says which credentials an operation takes.
type secKind int

const (
	secAPIKey secKind = iota // the API key every request carries
	secAdmin                 // an admin key
	secNone                  // no credentials: the health probes
)

// parameter is one query, path or header parameter of an operation.
type parameter struct {
	Name        string
	In          string // "path", "query" or "header"
	Description string
	Required    bool
	Type        string
	// Value is the example, default or first allowed value as text; "" when
	// the document gives none.
	Value string
	// UUID marks an Idempotency-Key: a fresh identifier per request.
	UUID bool
}

// capture copies a field of a response into a variable, so that the request
// after "create a session" already knows the session.
type capture struct {
	Variable string
	Path     string // dotted path in the JSON response, "session.id"
}

type operation struct {
	ID          string
	Method      string // upper case
	Path        string // with {name} placeholders
	Tag         string
	Summary     string
	Description string
	Params      []parameter
	Body        string // indented JSON, "" when the operation takes none
	Security    secKind
	Binary      bool // the success response is a file (image, PDF, video), not JSON
	Stream      bool // the success response is a server-sent event stream
	Encoding    bool // the request can ask for base64 or a JSON envelope instead of the file
	Captures    []capture
}

type tag struct {
	Name        string
	Description string
}

// variable is a name the requests refer to as {{name}}.
type variable struct {
	Name        string
	Value       string
	Secret      bool
	Description string
}

type document struct {
	Title       string
	Summary     string
	Description string
	Version     string
	Tags        []tag
	Ops         []operation
	Variables   []variable

	root *omap
}

// methods in the order the requests of one path appear.
var methods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

// captures lists the operations whose response holds an identifier that later
// requests need. The tests check every path against the response schema.
var captures = map[string][]capture{
	"createSession": {{Variable: "sessionId", Path: "session.id"}, {Variable: "pageId", Path: "page.id"}},
	"createPage":    {{Variable: "pageId", Path: "page.id"}},
	"createJob":     {{Variable: "jobId", Path: "id"}},
	"addInitScript": {{Variable: "scriptId", Path: "id"}},
}

// variableDefaults are the values of path variables that have a sensible one.
var variableDefaults = map[string]string{
	"area": "local",
	"host": "example.com",
}

// loadDocument reads an OpenAPI 3 document and turns it into operations
// grouped by tag, in the order the document lists them.
func loadDocument(data []byte) (*document, error) {
	v, err := decodeOrdered(data)
	if err != nil {
		return nil, fmt.Errorf("read the document: %w", err)
	}
	root, ok := v.(*omap)
	if !ok {
		return nil, fmt.Errorf("the document is not a JSON object")
	}
	if !strings.HasPrefix(root.str("openapi"), "3.") {
		return nil, fmt.Errorf("not an OpenAPI 3 document (openapi: %q)", root.str("openapi"))
	}
	info := root.obj("info")
	doc := &document{
		Title:       info.str("title"),
		Summary:     info.str("summary"),
		Description: info.str("description"),
		Version:     info.str("version"),
		root:        root,
	}
	if doc.Title == "" {
		return nil, fmt.Errorf("the document has no info.title")
	}
	for _, t := range root.arr("tags") {
		if m, ok := t.(*omap); ok {
			doc.Tags = append(doc.Tags, tag{Name: m.str("name"), Description: m.str("description")})
		}
	}

	paths := root.obj("paths")
	if paths == nil {
		return nil, fmt.Errorf("the document has no paths")
	}
	byTag := map[string][]operation{}
	seen := map[string]string{}
	for _, p := range paths.keys {
		item, _ := paths.vals[p].(*omap)
		for _, m := range methods {
			o := item.obj(m)
			if o == nil {
				continue
			}
			op, err := doc.operation(p, m, o)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", strings.ToUpper(m), p, err)
			}
			if prev, dup := seen[op.ID]; dup {
				return nil, fmt.Errorf("operationId %q is used by %s and by %s %s", op.ID, prev, op.Method, p)
			}
			seen[op.ID] = op.Method + " " + p
			byTag[op.Tag] = append(byTag[op.Tag], op)
		}
	}
	known := map[string]bool{}
	for _, t := range doc.Tags {
		known[t.Name] = true
	}
	// A tag the document does not describe still gets its folder, after the rest.
	var extra []string
	for t := range byTag {
		if !known[t] {
			extra = append(extra, t)
		}
	}
	sortStrings(extra)
	for _, t := range extra {
		doc.Tags = append(doc.Tags, tag{Name: t})
	}
	for _, t := range doc.Tags {
		doc.Ops = append(doc.Ops, byTag[t.Name]...)
	}
	doc.Variables = doc.variables()
	return doc, nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func (d *document) operation(path, method string, o *omap) (operation, error) {
	op := operation{
		ID:          o.str("operationId"),
		Method:      strings.ToUpper(method),
		Path:        path,
		Summary:     o.str("summary"),
		Description: o.str("description"),
		Captures:    captures[o.str("operationId")],
	}
	if op.ID == "" {
		return op, fmt.Errorf("no operationId")
	}
	if op.Summary == "" {
		op.Summary = op.ID
	}
	if tags := o.arr("tags"); len(tags) > 0 {
		op.Tag, _ = tags[0].(string)
	}
	if op.Tag == "" {
		op.Tag = "Other"
	}

	switch sec, present := o.get("security"); {
	case !present:
		op.Security = secAPIKey
	default:
		list, _ := sec.([]any)
		op.Security = secAPIKey
		if len(list) == 1 {
			if req, ok := list[0].(*omap); ok {
				switch {
				case len(req.keys) == 0:
					op.Security = secNone
				case len(req.keys) == 1 && req.keys[0] == "adminKey":
					op.Security = secAdmin
				}
			}
		}
	}

	for _, pv := range o.arr("parameters") {
		pm, _ := pv.(*omap)
		if pm == nil {
			continue
		}
		if ref := pm.str("$ref"); ref != "" {
			r, err := d.resolve(ref)
			if err != nil {
				return op, err
			}
			pm = r
		}
		op.Params = append(op.Params, d.parameter(pm))
	}

	op.Binary, op.Stream = responseKind(o.obj("responses"))
	for _, p := range op.Params {
		if p.In == "query" && p.Name == "encoding" {
			op.Encoding = true
		}
	}

	if rb := o.obj("requestBody"); rb != nil {
		if media := rb.obj("content").obj("application/json"); media != nil {
			body, err := d.exampleBody(media)
			if err != nil {
				return op, fmt.Errorf("request body: %w", err)
			}
			op.Body = body
			if d.hasProperty(media.obj("schema"), "encoding", 0) {
				op.Encoding = true
			}
		}
	}
	op.Encoding = op.Encoding && op.Binary
	return op, nil
}

// hasProperty reports whether an object schema, or one it extends with allOf,
// declares the property.
func (d *document) hasProperty(s *omap, name string, depth int) bool {
	return d.property(s, name, depth) != nil
}

// property returns the schema of a property of an object schema, or of one it
// extends with allOf; nil when there is none.
func (d *document) property(s *omap, name string, depth int) *omap {
	s = d.deref(s)
	if depth > 8 {
		return nil
	}
	if p := s.obj("properties").obj(name); p != nil {
		return p
	}
	for _, part := range s.arr("allOf") {
		if m, ok := part.(*omap); ok {
			if p := d.property(m, name, depth+1); p != nil {
				return p
			}
		}
	}
	return nil
}

func (d *document) parameter(pm *omap) parameter {
	p := parameter{
		Name:        pm.str("name"),
		In:          pm.str("in"),
		Description: pm.str("description"),
		Required:    pm.boolean("required") || pm.str("in") == "path",
	}
	schema := d.deref(pm.obj("schema"))
	p.Type = schema.str("type")
	p.UUID = p.In == "header" && strings.EqualFold(p.Name, "Idempotency-Key")
	switch {
	case has(pm, "example"):
		p.Value = scalarText(pm.vals["example"])
	case has(schema, "example"):
		p.Value = scalarText(schema.vals["example"])
	case has(schema, "default"):
		p.Value = scalarText(schema.vals["default"])
	case len(schema.arr("enum")) > 0:
		p.Value = scalarText(schema.arr("enum")[0])
	}
	return p
}

func has(o *omap, k string) bool {
	_, ok := o.get(k)
	return ok
}

// scalarText is how a value appears in a URL or a header.
func scalarText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case nil:
		return ""
	case []any, *omap:
		s, _ := pretty(x, "")
		return s
	default:
		return fmt.Sprint(x)
	}
}

// fileTypes are the media types of a response that is a file: what the
// screenshot, PDF, recording and download endpoints return by default.
var fileTypes = []string{"image/", "video/", "audio/", "application/pdf", "application/octet-stream", "multipart/related"}

// responseKind says what the first 2xx response is besides JSON: a file, which
// is worth a word in the request's description because a client has to save
// it, or a server-sent event stream, which stays open.
func responseKind(responses *omap) (file, stream bool) {
	if responses == nil {
		return false, false
	}
	for _, code := range responses.keys {
		if !strings.HasPrefix(code, "2") {
			continue
		}
		content := responses.obj(code).obj("content")
		if content == nil {
			return false, false
		}
		for _, ct := range content.keys {
			for _, prefix := range fileTypes {
				if strings.HasPrefix(ct, prefix) {
					file = true
				}
			}
			if strings.HasPrefix(ct, "text/event-stream") {
				stream = true
			}
		}
		return file, stream
	}
	return false, false
}

// resolve follows a local $ref such as #/components/schemas/Name.
func (d *document) resolve(ref string) (*omap, error) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("reference %q is not local", ref)
	}
	cur := d.root
	for _, part := range strings.Split(ref[2:], "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		next := cur.obj(part)
		if next == nil {
			return nil, fmt.Errorf("reference %q does not resolve", ref)
		}
		cur = next
	}
	return cur, nil
}

// deref returns the object a schema points at when it is a $ref, and the
// schema itself otherwise. It never returns nil.
func (d *document) deref(s *omap) *omap {
	for i := 0; s != nil && i < 16; i++ {
		ref := s.str("$ref")
		if ref == "" {
			return s
		}
		r, err := d.resolve(ref)
		if err != nil {
			return newOmap()
		}
		s = r
	}
	if s == nil {
		return newOmap()
	}
	return s
}

// variables lists every variable the requests use, in a stable order: the
// connection first, then the identifiers in the order the requests need them.
func (d *document) variables() []variable {
	vars := []variable{
		{Name: "baseUrl", Description: "Where the Surfmonkey server listens."},
		{Name: "apiKey", Secret: true, Description: "An API key (security.apiKeys). Sent as X-API-Key."},
		{Name: "adminKey", Secret: true, Description: "An admin key (security.adminKeys), for the requests in Admin and the admin-only ones elsewhere."},
	}
	have := map[string]bool{"baseUrl": true, "apiKey": true, "adminKey": true}
	order := []string{"sessionId", "pageId", "jobId", "scriptId", "ruleId", "requestId", "guid", "cacheName", "area", "key", "keyName", "host", "subject"}
	used := map[string]string{}
	for _, op := range d.Ops {
		for _, p := range op.Params {
			if p.In != "path" || p.Value != "" {
				continue
			}
			used[pathVariable(op.Path, p.Name)] = p.Description
		}
	}
	add := func(name, desc string) {
		if have[name] {
			return
		}
		have[name] = true
		vars = append(vars, variable{Name: name, Value: variableDefaults[name], Description: desc})
	}
	for _, n := range order {
		if desc, ok := used[n]; ok {
			add(n, variableDescription(n, desc))
		}
	}
	var rest []string
	for n := range used {
		if !have[n] {
			rest = append(rest, n)
		}
	}
	sortStrings(rest)
	for _, n := range rest {
		add(n, variableDescription(n, used[n]))
	}
	return vars
}

func variableDescription(name, fromSpec string) string {
	switch name {
	case "sessionId":
		return "The session the requests act on. Set by Create a session."
	case "pageId":
		return "The page the requests act on. Set by Create a session and Open a page."
	case "jobId":
		return "A job. Set by Create a job."
	case "scriptId":
		return "An init script. Set by Add an init script."
	}
	return fromSpec
}

// pathVariable names the variable that stands for a path parameter. Most are
// called what the document calls them; a bare "name" says nothing, so it takes
// the singular of the segment before it: keys/{name} is keyName.
func pathVariable(path, name string) string {
	if name != "name" {
		return name
	}
	segs := strings.Split(strings.Trim(path, "/"), "/")
	for i, s := range segs {
		if s == "{name}" && i > 0 {
			return strings.TrimSuffix(segs[i-1], "s") + "Name"
		}
	}
	return name
}

// urlSegments splits a path into its segments, replacing each {parameter} by
// the variable that stands for it, or by its example when it has one.
func (op operation) urlSegments() []string {
	var out []string
	for _, seg := range strings.Split(strings.Trim(op.Path, "/"), "/") {
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			name := seg[1 : len(seg)-1]
			val := ""
			for _, p := range op.Params {
				if p.In == "path" && p.Name == name {
					val = p.Value
				}
			}
			if val != "" {
				out = append(out, url.PathEscape(val))
			} else {
				out = append(out, "{{"+pathVariable(op.Path, name)+"}}")
			}
			continue
		}
		out = append(out, seg)
	}
	return out
}

// pathText is the path as it appears in a URL, variables and all; "/" stays "/".
func (op operation) pathText() string {
	segs := op.urlSegments()
	if len(segs) == 0 {
		return "/"
	}
	return "/" + strings.Join(segs, "/")
}

// queryParams are the query parameters of the operation.
func (op operation) queryParams() []parameter {
	var q []parameter
	for _, p := range op.Params {
		if p.In == "query" {
			q = append(q, p)
		}
	}
	return q
}

// headerParams are the header parameters of the operation.
func (op operation) headerParams() []parameter {
	var h []parameter
	for _, p := range op.Params {
		if p.In == "header" {
			h = append(h, p)
		}
	}
	return h
}

// queryValue is what a query parameter holds in a request: its example. A
// required one without any gets a value of its type to start from; an optional
// one is left empty for whoever switches it on.
func (p parameter) queryValue() string {
	if p.Value != "" {
		return p.Value
	}
	if !p.Required {
		return ""
	}
	switch p.Type {
	case "integer", "number":
		return "1"
	case "boolean":
		return "true"
	}
	return "example"
}

// enabled says whether the request sends the parameter as it stands: only the
// ones the operation needs. The others are listed, switched off.
func (p parameter) enabled() bool { return p.Required }

// note describes what a request returns when that is not plain JSON.
func (op operation) note() string {
	switch {
	case op.Binary && op.Encoding:
		return "The response is the file itself, not JSON: save it with the download option of your client (Send and Download in Postman and Insomnia), or set `encoding` to `base64` or `json` to get text instead."
	case op.Binary:
		return "The response is the file itself, not JSON: save it with the download option of your client (Send and Download in Postman and Insomnia)."
	case op.Stream:
		return "The response is a server-sent event stream: it stays open until you cancel the request."
	}
	return ""
}

// text is the description of a request: what the document says, then what the
// collection adds.
func (op operation) text() string {
	parts := []string{}
	if op.Description != "" {
		parts = append(parts, op.Description)
	}
	if n := op.note(); n != "" {
		parts = append(parts, n)
	}
	switch op.Security {
	case secAdmin:
		parts = append(parts, "Needs an admin key: set `adminKey` in the environment.")
	case secNone:
		parts = append(parts, "Needs no credentials.")
	}
	if len(op.Captures) > 0 {
		names := make([]string, 0, len(op.Captures))
		for _, c := range op.Captures {
			names = append(names, "`"+c.Variable+"`")
		}
		parts = append(parts, "A successful response sets "+strings.Join(names, " and ")+" for the requests that follow.")
	}
	parts = append(parts, "Operation `"+op.ID+"`.")
	return strings.Join(parts, "\n\n")
}
