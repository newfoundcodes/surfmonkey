package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// These tests read the OpenAPI document of this repository, so a new endpoint
// that the exporter cannot turn into a request fails here rather than in a
// release.

var (
	reference = regexp.MustCompile(`\{\{\s*(?:_\.)?([$\w]+)\s*\}\}`)
	// A single-brace {name} left in a URL is a path parameter nobody replaced.
	strayBrace = regexp.MustCompile(`(^|[^{])\{[A-Za-z]`)
)

func loadReal(t *testing.T) (*document, []byte) {
	t.Helper()
	data, err := os.ReadFile(realSpec)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := loadDocument(data)
	if err != nil {
		t.Fatal(err)
	}
	return doc, data
}

// rawOperations lists the operations of the document by a reading that does
// not share code with the exporter.
func rawOperations(t *testing.T, data []byte) map[string]map[string]any {
	t.Helper()
	var root struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	ops := map[string]map[string]any{}
	for _, item := range root.Paths {
		for _, m := range methods {
			raw, ok := item[m]
			if !ok {
				continue
			}
			var op map[string]any
			if err := json.Unmarshal(raw, &op); err != nil {
				t.Fatal(err)
			}
			id, _ := op["operationId"].(string)
			ops[id] = op
		}
	}
	return ops
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func TestRealDocumentIsExported(t *testing.T) {
	doc, data := loadReal(t)
	raw := rawOperations(t, data)
	if len(doc.Ops) != len(raw) {
		t.Fatalf("%d requests for %d operations", len(doc.Ops), len(raw))
	}
	if len(raw) < 200 {
		t.Fatalf("only %d operations: is %s the document?", len(raw), realSpec)
	}
	for _, op := range doc.Ops {
		if _, ok := raw[op.ID]; !ok {
			t.Errorf("request %s is not an operation of the document", op.ID)
		}
	}
	// A folder per tag the operations use, in the order the document lists them.
	var order []string
	seen := map[string]bool{}
	for _, op := range doc.Ops {
		if !seen[op.Tag] {
			seen[op.Tag] = true
			order = append(order, op.Tag)
		}
	}
	var listed []string
	for _, tg := range doc.Tags {
		if seen[tg.Name] {
			listed = append(listed, tg.Name)
		}
	}
	if strings.Join(order, "|") != strings.Join(listed, "|") {
		t.Errorf("folders are not in the document's tag order:\n got: %v\nwant: %v", order, listed)
	}
	if len(order) != len(doc.Tags) {
		t.Errorf("%d folders for %d tags: a tag without operations, or an operation with a tag the document does not list", len(order), len(doc.Tags))
	}
}

func TestRealDocumentRequestsAreComplete(t *testing.T) {
	doc, data := loadReal(t)
	raw := rawOperations(t, data)
	known := map[string]bool{"$guid": true}
	for _, v := range doc.Variables {
		known[v.Name] = true
	}

	var withBody, admin, open int
	for _, op := range doc.Ops {
		if strings.ContainsAny(op.Method, "abcdefghijklmnopqrstuvwxyz") || op.Method == "" {
			t.Errorf("%s: method %q is not upper case", op.ID, op.Method)
		}
		if strayBrace.MatchString(op.pathText()) {
			t.Errorf("%s: %s still has a path parameter", op.ID, op.pathText())
		}
		for _, text := range []string{op.pathText(), op.Body} {
			for _, m := range reference.FindAllStringSubmatch(text, -1) {
				if !known[m[1]] {
					t.Errorf("%s: {{%s}} is not a variable of the collection", op.ID, m[1])
				}
			}
		}
		if op.Body != "" {
			withBody++
			if !json.Valid([]byte(op.Body)) {
				t.Errorf("%s: the example body is not JSON:\n%s", op.ID, op.Body)
			}
			if strings.Contains(op.Body, "\\"+"u003c") {
				t.Errorf("%s: the example body escapes markup", op.ID)
			}
		}
		switch op.Security {
		case secAdmin:
			admin++
		case secNone:
			open++
		}
		// What the document says about credentials, read independently.
		var wantAdmin, wantOpen bool
		if sec, ok := raw[op.ID]["security"].([]any); ok && len(sec) == 1 {
			req := asMap(sec[0])
			wantOpen = len(req) == 0
			_, wantAdmin = req["adminKey"]
			wantAdmin = wantAdmin && len(req) == 1
		}
		if (op.Security == secAdmin) != wantAdmin || (op.Security == secNone) != wantOpen {
			t.Errorf("%s: credentials %v, but the document's security is %v", op.ID, op.Security, raw[op.ID]["security"])
		}
	}
	if withBody < 100 || admin < 20 || open < 3 {
		t.Errorf("suspiciously few: %d bodies, %d admin requests, %d open ones", withBody, admin, open)
	}
}

// TestCapturesExist: every field a request stores for the next one is in the
// response the document describes, so a rename in the API breaks this test
// instead of leaving a collection that quietly stops chaining.
func TestCapturesExist(t *testing.T) {
	doc, _ := loadReal(t)
	for id := range captures {
		var found bool
		for _, op := range doc.Ops {
			if op.ID != id {
				continue
			}
			found = true
			if len(op.Captures) == 0 {
				t.Errorf("%s: captures not attached to the operation", id)
			}
			schema := successSchema(t, doc, id)
			for _, c := range op.Captures {
				cur := schema
				for _, seg := range strings.Split(c.Path, ".") {
					if cur = doc.property(cur, seg, 0); cur == nil {
						t.Errorf("%s: the response has no %s (stopped at %q)", id, c.Path, seg)
						break
					}
				}
			}
		}
		if !found {
			t.Errorf("captures name operation %s, which the document does not have", id)
		}
	}
}

// successSchema is the JSON schema of the first 2xx response of an operation.
func successSchema(t *testing.T, doc *document, id string) *omap {
	t.Helper()
	for _, p := range doc.root.obj("paths").keys {
		item := doc.root.obj("paths").obj(p)
		for _, m := range methods {
			o := item.obj(m)
			if o == nil || o.str("operationId") != id {
				continue
			}
			responses := o.obj("responses")
			for _, code := range responses.keys {
				if strings.HasPrefix(code, "2") {
					if s := responses.obj(code).obj("content").obj("application/json").obj("schema"); s != nil {
						return s
					}
				}
			}
			t.Fatalf("%s has no JSON success response", id)
		}
	}
	t.Fatalf("operation %s not found", id)
	return nil
}

func TestRealPostman(t *testing.T) {
	doc, _ := loadReal(t)
	col, env := postman(doc, testOptions)

	var flat []pmItem
	for _, f := range col.Item {
		flat = append(flat, f.Item...)
	}
	if len(flat) != len(doc.Ops) {
		t.Fatalf("%d items for %d operations", len(flat), len(doc.Ops))
	}
	for i, op := range doc.Ops {
		it := flat[i]
		r := it.Request
		if r.Method != op.Method {
			t.Errorf("%s: method %s, want %s", op.ID, r.Method, op.Method)
		}
		if !strings.HasPrefix(r.URL.Raw, "{{baseUrl}}/") {
			t.Errorf("%s: url %q", op.ID, r.URL.Raw)
		}
		if strings.Join(r.URL.Path, "/") != strings.TrimPrefix(strings.SplitN(strings.TrimPrefix(r.URL.Raw, "{{baseUrl}}"), "?", 2)[0], "/") {
			t.Errorf("%s: path %v does not make up %s", op.ID, r.URL.Path, r.URL.Raw)
		}
		switch op.Security {
		case secAdmin:
			if r.Auth == nil || r.Auth.Type != "apikey" || r.Auth.APIKey[1].Value != "{{adminKey}}" {
				t.Errorf("%s: an admin request without the admin key: %+v", op.ID, r.Auth)
			}
		case secNone:
			if r.Auth == nil || r.Auth.Type != "noauth" {
				t.Errorf("%s: a request that needs no credentials sends them", op.ID)
			}
		default:
			if r.Auth != nil {
				t.Errorf("%s: has its own auth, so it does not use the collection's key", op.ID)
			}
		}
		if (op.Body != "") != (r.Body != nil) {
			t.Errorf("%s: body mismatch", op.ID)
		}
		if (len(op.Captures) > 0) != (len(it.Event) > 0) {
			t.Errorf("%s: capture script mismatch", op.ID)
		}
		for _, q := range r.URL.Query {
			if q.Disabled && strings.Contains(r.URL.Raw, "?"+q.Key+"=") {
				t.Errorf("%s: a disabled parameter %s is in the url", op.ID, q.Key)
			}
		}
	}

	if col.Auth == nil || col.Auth.APIKey[1].Value != "{{apiKey}}" {
		t.Errorf("the collection does not send apiKey by default: %+v", col.Auth)
	}
	if len(env.Values) != 3 || env.Values[1].Type != "secret" || env.Values[2].Type != "secret" {
		t.Errorf("the environment should hold baseUrl and two secrets: %+v", env.Values)
	}
	for _, v := range col.Variable {
		if v.Type != "string" {
			t.Errorf("variable %s is %q: the collection schema allows string, boolean, any and number", v.Key, v.Type)
		}
	}
}

func TestRealInsomnia(t *testing.T) {
	doc, _ := loadReal(t)
	exp := insomnia(doc, testOptions)

	ids := map[string]bool{}
	var reqs []inRequest
	var groups, envs, workspaces int
	for _, r := range exp.Resources {
		switch v := r.(type) {
		case inRequest:
			reqs = append(reqs, v)
			if ids[v.ID] {
				t.Errorf("request id %s is used twice", v.ID)
			}
			ids[v.ID] = true
		case inGroup:
			groups++
		case inEnvironment:
			envs++
			for _, name := range []string{"sessionId", "pageId", "jobId", "scriptId"} {
				val := v.Data[name]
				m := regexp.MustCompile(`^\{% response 'body', '(req_[0-9a-f]{32})', 'b64::[A-Za-z0-9+/=]+::46b', 'never', 60 %\}$`).FindStringSubmatch(val)
				if m == nil {
					t.Errorf("%s should read the response of the request that creates it: %q", name, val)
				} else if !ids[m[1]] && !hasRequest(doc, m[1]) {
					t.Errorf("%s reads from %s, which is no request", name, m[1])
				}
			}
		case inWorkspace:
			workspaces++
		}
	}
	if len(reqs) != len(doc.Ops) || envs != 1 || workspaces != 1 || groups != len(doc.Tags) {
		t.Fatalf("%d requests, %d groups, %d environments, %d workspaces for %d operations and %d tags", len(reqs), groups, envs, workspaces, len(doc.Ops), len(doc.Tags))
	}
	for i, r := range reqs {
		op := doc.Ops[i]
		if r.Method != op.Method || !strings.HasPrefix(r.URL, "{{ _.baseUrl }}/") {
			t.Errorf("%s: %s %s", op.ID, r.Method, r.URL)
		}
		if strayBrace.MatchString(strings.ReplaceAll(r.URL, "{{ _.", "")) {
			t.Errorf("%s: %s has a path parameter left", op.ID, r.URL)
		}
		var key string
		for _, h := range r.Headers {
			if h.Name == "X-API-Key" {
				key = h.Value
			}
		}
		switch op.Security {
		case secAdmin:
			if key != "{{ _.adminKey }}" {
				t.Errorf("%s: X-API-Key is %q", op.ID, key)
			}
		case secNone:
			if key != "" {
				t.Errorf("%s: sends a key to an endpoint that needs none", op.ID)
			}
		default:
			if key != "{{ _.apiKey }}" {
				t.Errorf("%s: X-API-Key is %q", op.ID, key)
			}
		}
		if strings.Contains(r.URL+r.Body.Text, "{{$") {
			t.Errorf("%s: a Postman dynamic variable in an Insomnia export", op.ID)
		}
	}
}

func hasRequest(doc *document, id string) bool {
	for _, op := range doc.Ops {
		if requestID(op.ID) == id {
			return true
		}
	}
	return false
}

func TestRealBruno(t *testing.T) {
	doc, _ := loadReal(t)
	files := bruno(doc, testOptions)

	requests := 0
	for name, text := range files {
		if name == "bruno.json" {
			if !json.Valid([]byte(text)) {
				t.Errorf("bruno.json is not JSON:\n%s", text)
			}
			continue
		}
		checkBru(t, name, text)
		if strings.HasSuffix(name, ".bru") && !strings.HasSuffix(name, "folder.bru") && name != "collection.bru" && !strings.HasPrefix(name, "environments/") {
			requests++
		}
	}
	if requests != len(doc.Ops) {
		t.Errorf("%d request files for %d operations", requests, len(doc.Ops))
	}
	for _, op := range doc.Ops {
		text, ok := files[slug(op.Tag)+"/"+op.ID+".bru"]
		if !ok {
			t.Errorf("no file for %s", op.ID)
			continue
		}
		if !strings.Contains(text, "\n"+strings.ToLower(op.Method)+" {\n") {
			t.Errorf("%s: no %s block", op.ID, strings.ToLower(op.Method))
		}
		if hasAdmin := strings.Contains(text, "X-API-Key: {{adminKey}}"); hasAdmin != (op.Security == secAdmin) {
			t.Errorf("%s: admin key %v, security %v", op.ID, hasAdmin, op.Security)
		}
		if hasScript := strings.Contains(text, "script:post-response"); hasScript != (len(op.Captures) > 0) {
			t.Errorf("%s: script %v, captures %d", op.ID, hasScript, len(op.Captures))
		}
	}
	// Folder names must be unique directories.
	dirs := map[string]string{}
	for _, tg := range doc.Tags {
		if other, dup := dirs[slug(tg.Name)]; dup {
			t.Errorf("tags %q and %q share the directory %q", other, tg.Name, slug(tg.Name))
		}
		dirs[slug(tg.Name)] = tg.Name
	}
}

// checkBru is a small reader for the shape of a .bru file: blocks that open
// at the left margin with "name {" or "name [", hold lines indented by two
// spaces, and close at the left margin. It is not Bruno's parser; the
// maintainer's check against the real thing is `bru run`, described in the
// docs.
func checkBru(t *testing.T, file, text string) {
	t.Helper()
	blocks := map[string]bool{
		"meta": true, "get": true, "post": true, "put": true, "patch": true, "delete": true, "head": true, "options": true,
		"params:query": true, "headers": true, "body:json": true, "script:post-response": true,
		"docs": true, "vars": true, "vars:secret": true,
	}
	var closer string
	lines := strings.Split(text, "\n")
	if lines[len(lines)-1] != "" {
		t.Errorf("%s: no newline at the end", file)
	}
	for i, line := range lines {
		where := func() string { return file + ":" + strconv.Itoa(i+1) }
		if line != strings.TrimRight(line, " \t") {
			t.Errorf("%s: trailing whitespace", where())
		}
		switch {
		case closer == "":
			if line == "" {
				continue
			}
			name, tail, ok := strings.Cut(line, " ")
			if !ok || (tail != "{" && tail != "[") || !blocks[name] {
				t.Errorf("%s: %q does not open a block", where(), line)
				continue
			}
			closer = map[string]string{"{": "}", "[": "]"}[tail]
		case line == closer:
			closer = ""
		case line != "" && !strings.HasPrefix(line, "  "):
			t.Errorf("%s: %q is inside a block but not indented", where(), line)
		}
	}
	if closer != "" {
		t.Errorf("%s: a block is not closed", file)
	}
}

func TestExampleOutputNames(t *testing.T) {
	// The file names are fixed: the docs, the workflow and the release refer to them.
	want := map[string]string{
		postmanFile:    "surfmonkey.postman_collection.json",
		postmanEnvFile: "surfmonkey.postman_environment.json",
		insomniaFile:   "surfmonkey.insomnia.json",
		brunoZip:       "surfmonkey-bruno.zip",
	}
	for got, name := range want {
		if got != name {
			t.Errorf("file name %q changed to %q", name, got)
		}
	}
	if filepath.Base(realSpec) != "openapi.json" {
		t.Errorf("the real document is %s", realSpec)
	}
}
