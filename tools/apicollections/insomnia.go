package main

import (
	"encoding/base64"
	"net/url"
	"regexp"
	"strings"
)

// Insomnia export format 4, which Insomnia 2023 and later import (and, in
// the newer YAML formats, still read):
// https://docs.insomnia.rest/insomnia/import-export-data

type inExport struct {
	Type      string `json:"_type"`
	Format    int    `json:"__export_format"`
	Date      string `json:"__export_date"`
	Source    string `json:"__export_source"`
	Resources []any  `json:"resources"`
}

type inWorkspace struct {
	ID          string  `json:"_id"`
	ParentID    *string `json:"parentId"`
	Modified    int64   `json:"modified"`
	Created     int64   `json:"created"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Scope       string  `json:"scope"`
	Type        string  `json:"_type"`
}

type inEnvironment struct {
	ID                string              `json:"_id"`
	ParentID          string              `json:"parentId"`
	Modified          int64               `json:"modified"`
	Created           int64               `json:"created"`
	Name              string              `json:"name"`
	Data              map[string]string   `json:"data"`
	DataPropertyOrder map[string][]string `json:"dataPropertyOrder"`
	Color             *string             `json:"color"`
	IsPrivate         bool                `json:"isPrivate"`
	MetaSortKey       int                 `json:"metaSortKey"`
	Type              string              `json:"_type"`
}

type inGroup struct {
	ID                       string `json:"_id"`
	ParentID                 string `json:"parentId"`
	Modified                 int64  `json:"modified"`
	Created                  int64  `json:"created"`
	Name                     string `json:"name"`
	Description              string `json:"description"`
	Environment              any    `json:"environment"`
	EnvironmentPropertyOrder any    `json:"environmentPropertyOrder"`
	MetaSortKey              int    `json:"metaSortKey"`
	Type                     string `json:"_type"`
}

type inPair struct {
	Name        string `json:"name"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
	Disabled    bool   `json:"disabled"`
}

type inBody struct {
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
}

type inRequest struct {
	ID                              string         `json:"_id"`
	ParentID                        string         `json:"parentId"`
	Modified                        int64          `json:"modified"`
	Created                         int64          `json:"created"`
	URL                             string         `json:"url"`
	Name                            string         `json:"name"`
	Description                     string         `json:"description"`
	Method                          string         `json:"method"`
	Body                            inBody         `json:"body"`
	Parameters                      []inPair       `json:"parameters"`
	Headers                         []inPair       `json:"headers"`
	Authentication                  map[string]any `json:"authentication"`
	MetaSortKey                     int            `json:"metaSortKey"`
	IsPrivate                       bool           `json:"isPrivate"`
	SettingStoreCookies             bool           `json:"settingStoreCookies"`
	SettingSendCookies              bool           `json:"settingSendCookies"`
	SettingDisableRenderRequestBody bool           `json:"settingDisableRenderRequestBody"`
	SettingEncodeURL                bool           `json:"settingEncodeUrl"`
	SettingRebuildPath              bool           `json:"settingRebuildPath"`
	SettingFollowRedirects          string         `json:"settingFollowRedirects"`
	Type                            string         `json:"_type"`
}

var variablePattern = regexp.MustCompile(`\{\{(\w+)\}\}`)

// insomniaText turns the {{variable}} references of the other formats into
// Insomnia's {{ _.variable }}, and the dynamic identifier into its tag.
func insomniaText(s string) string {
	s = strings.ReplaceAll(s, "{{$guid}}", "{% uuid 'v4' %}")
	return variablePattern.ReplaceAllString(s, "{{ _.$1 }}")
}

// insomnia builds the Insomnia export of the document.
func insomnia(doc *document, o options) inExport {
	wrk := "wrk_" + shortID("insomnia workspace "+doc.Title)
	exp := inExport{Type: "export", Format: 4, Date: o.Date, Source: "surfmonkey.apicollections"}

	exp.Resources = append(exp.Resources, inWorkspace{
		ID: wrk, Name: doc.Title, Description: collectionDescription(doc, o), Scope: "collection", Type: "workspace",
	})

	// Insomnia has no scripts to run after a response, but an environment
	// value can read a field of another request's latest response. That is how
	// sessionId and pageId follow Create a session.
	chained := map[string]string{}
	for _, op := range doc.Ops {
		for _, c := range op.Captures {
			if _, done := chained[c.Variable]; !done {
				chained[c.Variable] = responseTag(op.ID, c.Path)
			}
		}
	}
	data := map[string]string{}
	order := make([]string, 0, len(doc.Variables))
	for _, v := range doc.Variables {
		val := v.Value
		if v.Name == "baseUrl" {
			val = o.BaseURL
		}
		if tag, ok := chained[v.Name]; ok {
			val = tag
		}
		data[v.Name] = val
		order = append(order, v.Name)
	}
	exp.Resources = append(exp.Resources, inEnvironment{
		ID: "env_" + shortID("insomnia environment "+doc.Title), ParentID: wrk, Name: "Base Environment",
		Data: data, DataPropertyOrder: map[string][]string{"&": order}, MetaSortKey: 1, Type: "environment",
	})

	byTag := map[string][]operation{}
	for _, op := range doc.Ops {
		byTag[op.Tag] = append(byTag[op.Tag], op)
	}
	folder := 0
	for _, t := range doc.Tags {
		ops := byTag[t.Name]
		if len(ops) == 0 {
			continue
		}
		folder++
		grp := "fld_" + shortID("insomnia folder "+t.Name)
		exp.Resources = append(exp.Resources, inGroup{
			ID: grp, ParentID: wrk, Name: t.Name, Description: t.Description,
			Environment: map[string]any{}, MetaSortKey: -1000000 + folder, Type: "request_group",
		})
		for i, op := range ops {
			exp.Resources = append(exp.Resources, insomniaRequest(op, grp, i+1))
		}
	}
	return exp
}

func insomniaRequest(op operation, parent string, seq int) inRequest {
	r := inRequest{
		ID:                     requestID(op.ID),
		ParentID:               parent,
		URL:                    insomniaText("{{baseUrl}}" + op.pathText()),
		Name:                   op.Summary,
		Description:            op.text(),
		Method:                 op.Method,
		Parameters:             []inPair{},
		Headers:                []inPair{},
		Authentication:         map[string]any{},
		MetaSortKey:            seq,
		SettingStoreCookies:    true,
		SettingSendCookies:     true,
		SettingEncodeURL:       true,
		SettingRebuildPath:     true,
		SettingFollowRedirects: "global",
		Type:                   "request",
	}
	for _, p := range op.queryParams() {
		r.Parameters = append(r.Parameters, inPair{Name: p.Name, Value: p.queryValue(), Description: p.Description, Disabled: !p.enabled()})
	}
	if op.Body != "" {
		r.Body = inBody{MimeType: "application/json", Text: op.Body}
		r.Headers = append(r.Headers, inPair{Name: "Content-Type", Value: "application/json"})
	}
	for _, h := range op.headerParams() {
		r.Headers = append(r.Headers, inPair{Name: h.Name, Value: insomniaText(headerValue(h)), Description: h.Description, Disabled: !h.enabled()})
	}
	switch op.Security {
	case secAPIKey:
		r.Headers = append(r.Headers, inPair{Name: "X-API-Key", Value: "{{ _.apiKey }}"})
	case secAdmin:
		r.Headers = append(r.Headers, inPair{Name: "X-API-Key", Value: "{{ _.adminKey }}"})
	}
	return r
}

func requestID(operationID string) string {
	return "req_" + shortID("insomnia request "+operationID)
}

// responseTag is Insomnia's template tag for a field of the latest response to
// a request: {% response 'body', request, filter, trigger, maxAge %}. The
// filter is a JSONPath, and Insomnia stores it base64 encoded between b64::
// and ::46b. "never" reads the response that is there and fails with a clear
// message when the request has not been sent yet, instead of sending it.
func responseTag(operationID, path string) string {
	filter := base64.StdEncoding.EncodeToString([]byte("$." + path))
	return "{% response 'body', '" + requestID(operationID) + "', 'b64::" + filter + "::46b', 'never', 60 %}"
}

// headerValue is what a header parameter holds: its example, or a fresh
// identifier for an Idempotency-Key.
func headerValue(h parameter) string {
	if h.UUID {
		return "{{$guid}}"
	}
	return h.Value
}

// queryString renders the enabled query parameters of an operation as they
// appear after the "?" in a URL.
func queryString(op operation) string {
	var qs []string
	for _, p := range op.queryParams() {
		if p.enabled() {
			qs = append(qs, url.QueryEscape(p.Name)+"="+url.QueryEscape(p.queryValue()))
		}
	}
	return strings.Join(qs, "&")
}
