package main

import (
	"net/url"
	"strings"
)

// Postman Collection format v2.1.0:
// https://schema.getpostman.com/json/collection/v2.1.0/collection.json

const postmanSchema = "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"

type pmCollection struct {
	Info     pmInfo       `json:"info"`
	Item     []pmFolder   `json:"item"`
	Auth     *pmAuth      `json:"auth,omitempty"`
	Variable []pmVariable `json:"variable"`
}

type pmInfo struct {
	PostmanID   string `json:"_postman_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version,omitempty"`
	Schema      string `json:"schema"`
}

type pmFolder struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Item        []pmItem `json:"item"`
}

type pmItem struct {
	Name     string    `json:"name"`
	Event    []pmEvent `json:"event,omitempty"`
	Request  pmRequest `json:"request"`
	Response []any     `json:"response"`
}

type pmRequest struct {
	Auth        *pmAuth    `json:"auth,omitempty"`
	Method      string     `json:"method"`
	Header      []pmHeader `json:"header"`
	Body        *pmBody    `json:"body,omitempty"`
	URL         pmURL      `json:"url"`
	Description string     `json:"description,omitempty"`
}

type pmAuth struct {
	Type   string       `json:"type"`
	APIKey []pmAuthPair `json:"apikey,omitempty"`
}

type pmAuthPair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Type  string `json:"type"`
}

type pmHeader struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
	Type        string `json:"type,omitempty"`
}

type pmBody struct {
	Mode    string         `json:"mode"`
	Raw     string         `json:"raw"`
	Options map[string]any `json:"options"`
}

type pmURL struct {
	Raw   string    `json:"raw"`
	Host  []string  `json:"host"`
	Path  []string  `json:"path"`
	Query []pmQuery `json:"query,omitempty"`
}

type pmQuery struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
}

type pmEvent struct {
	Listen string   `json:"listen"`
	Script pmScript `json:"script"`
}

type pmScript struct {
	Type string   `json:"type"`
	Exec []string `json:"exec"`
}

type pmVariable struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

type pmEnvironment struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Values        []pmEnvValue `json:"values"`
	Scope         string       `json:"_postman_variable_scope"`
	ExportedAt    string       `json:"_postman_exported_at"`
	ExportedUsing string       `json:"_postman_exported_using"`
}

type pmEnvValue struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
}

func apiKeyAuth(variable string) *pmAuth {
	return &pmAuth{Type: "apikey", APIKey: []pmAuthPair{
		{Key: "key", Value: "X-API-Key", Type: "string"},
		{Key: "value", Value: "{{" + variable + "}}", Type: "string"},
		{Key: "in", Value: "header", Type: "string"},
	}}
}

// postman builds the Postman collection and the environment that goes with it.
func postman(doc *document, o options) (pmCollection, pmEnvironment) {
	col := pmCollection{
		Info: pmInfo{
			PostmanID:   uuidFor("postman collection " + doc.Title),
			Name:        doc.Title,
			Description: collectionDescription(doc, o),
			Version:     doc.Version,
			Schema:      postmanSchema,
		},
		Auth: apiKeyAuth("apiKey"),
	}
	for _, v := range doc.Variables {
		// Collection variables are strings; only an environment can mark one secret.
		pv := pmVariable{Key: v.Name, Value: v.Value, Type: "string", Description: v.Description}
		if v.Name == "baseUrl" {
			pv.Value = o.BaseURL
		}
		col.Variable = append(col.Variable, pv)
	}

	byTag := map[string][]operation{}
	for _, op := range doc.Ops {
		byTag[op.Tag] = append(byTag[op.Tag], op)
	}
	for _, t := range doc.Tags {
		ops := byTag[t.Name]
		if len(ops) == 0 {
			continue
		}
		f := pmFolder{Name: t.Name, Description: t.Description, Item: []pmItem{}}
		for _, op := range ops {
			f.Item = append(f.Item, postmanItem(op))
		}
		col.Item = append(col.Item, f)
	}

	env := pmEnvironment{
		ID:            uuidFor("postman environment " + doc.Title),
		Name:          doc.Title + " (local)",
		Scope:         "environment",
		ExportedAt:    o.Date,
		ExportedUsing: "surfmonkey tools/apicollections",
		Values: []pmEnvValue{
			{Key: "baseUrl", Value: o.BaseURL, Type: "default", Enabled: true},
			{Key: "apiKey", Value: "", Type: "secret", Enabled: true},
			{Key: "adminKey", Value: "", Type: "secret", Enabled: true},
		},
	}
	return col, env
}

func postmanItem(op operation) pmItem {
	segs := op.urlSegments()
	if len(segs) == 0 {
		segs = []string{""} // the root: {{baseUrl}}/
	}
	u := pmURL{Host: []string{"{{baseUrl}}"}, Path: segs}
	raw := "{{baseUrl}}" + op.pathText()
	var qs []string
	for _, p := range op.queryParams() {
		u.Query = append(u.Query, pmQuery{Key: p.Name, Value: p.queryValue(), Description: p.Description, Disabled: !p.enabled()})
		if p.enabled() {
			qs = append(qs, url.QueryEscape(p.Name)+"="+url.QueryEscape(p.queryValue()))
		}
	}
	if len(qs) > 0 {
		raw += "?" + strings.Join(qs, "&")
	}
	u.Raw = raw

	req := pmRequest{Method: op.Method, Header: []pmHeader{}, URL: u, Description: op.text()}
	switch op.Security {
	case secAdmin:
		req.Auth = apiKeyAuth("adminKey")
	case secNone:
		req.Auth = &pmAuth{Type: "noauth"}
	}
	if op.Body != "" {
		req.Header = append(req.Header, pmHeader{Key: "Content-Type", Value: "application/json", Type: "text"})
		req.Body = &pmBody{Mode: "raw", Raw: op.Body, Options: map[string]any{"raw": map[string]any{"language": "json"}}}
	}
	for _, h := range op.headerParams() {
		v := h.Value
		if h.UUID {
			v = "{{$guid}}"
		}
		req.Header = append(req.Header, pmHeader{Key: h.Name, Value: v, Description: h.Description, Disabled: !h.enabled(), Type: "text"})
	}

	item := pmItem{Name: op.Summary, Request: req, Response: []any{}}
	if len(op.Captures) > 0 {
		item.Event = []pmEvent{{Listen: "test", Script: pmScript{Type: "text/javascript", Exec: postmanCaptureScript(op.Captures)}}}
	}
	return item
}

// postmanCaptureScript stores identifiers from the response in collection
// variables, where the requests after it find them.
func postmanCaptureScript(cs []capture) []string {
	pairs := make([]string, 0, len(cs))
	for _, c := range cs {
		pairs = append(pairs, `["`+c.Variable+`", "`+c.Path+`"]`)
	}
	return []string{
		"// Keep the identifiers this response creates for the requests that follow.",
		"if (pm.response.code >= 200 && pm.response.code < 300) {",
		"    const body = pm.response.json();",
		"    const at = (path) => path.split(\".\").reduce((value, key) => (value == null ? value : value[key]), body);",
		"    [" + strings.Join(pairs, ", ") + "].forEach(([name, path]) => {",
		"        const value = at(path);",
		"        if (value != null) pm.collectionVariables.set(name, String(value));",
		"    });",
		"}",
	}
}

// collectionDescription is the text on the front of a collection.
func collectionDescription(doc *document, o options) string {
	var b strings.Builder
	b.WriteString(doc.Title)
	if doc.Version != "" {
		b.WriteString(" " + doc.Version)
	}
	b.WriteString(": ")
	if doc.Summary != "" {
		b.WriteString(strings.TrimSuffix(doc.Summary, ".") + ".")
	}
	b.WriteString("\n\nEvery request of the OpenAPI document, grouped like the reference. `baseUrl` is `" + o.BaseURL + "`: change it to where your server listens. Set `apiKey`; the requests that need an admin key use `adminKey`. Send Create a session first: its response fills in `sessionId` and `pageId` for the requests that follow.")
	return b.String()
}
