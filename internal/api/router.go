package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// Route describes a registered route.
type Route struct {
	Method string   `json:"method" doc:"HTTP method."`
	Path   string   `json:"path" doc:"Route pattern."`
	ID     string   `json:"operationId" doc:"OpenAPI operation id."`
	Tags   []string `json:"tags,omitempty" doc:"Tags."`
	Heavy  bool     `json:"usesBrowserSlot" doc:"Uses a browser slot."`
	NoAuth bool     `json:"public" doc:"No API key required."`
	Admin  bool     `json:"admin" doc:"Requires the admin key."`
}

// Router registers handlers on a ServeMux and documents them.
type Router struct {
	s      *Server
	mux    *http.ServeMux
	spec   *openapi.Builder
	routes []Route
}

func newRouter(s *Server) *Router {
	info := openapi.Info{
		Title:       s.cfg.Docs.Title,
		Version:     version.Version,
		Summary:     "Drive headless Chromium over HTTP.",
		Description: s.cfg.Docs.Description + "\n\n" + specDescription,
		Contact:     &openapi.Contact{Name: s.cfg.Docs.ContactName, URL: s.cfg.Docs.ContactURL},
		License:     &openapi.License{Name: s.cfg.Docs.LicenseName, URL: s.cfg.Docs.LicenseURL},
	}
	b := openapi.NewBuilder(info, Problem{})
	b.Spec.Servers = []openapi.Server{{URL: s.PublicURL(), Description: "This server"}}
	if s.cfg.Docs.ExternalURL != "" {
		b.Spec.ExternalDocs = &openapi.ExternalDocs{Description: "Full documentation", URL: s.cfg.Docs.ExternalURL}
	}
	for _, t := range tagOrder {
		b.Tag(t.name, t.description)
	}
	return &Router{s: s, mux: http.NewServeMux(), spec: b}
}

const specDescription = `## Conventions

* Every endpoint accepts and returns JSON unless documented otherwise. Binary endpoints (screenshots, PDFs, MHTML, recordings) return raw bytes by default; add ` + "`encoding=base64`" + ` or ` + "`encoding=json`" + ` (body field or query parameter) to receive text or a JSON envelope instead.
* Errors use RFC 9457 problem details with a stable ` + "`code`" + ` field.
* One-shot endpoints under ` + "`/api/v1/*`" + ` open an isolated browser context, perform the operation and dispose everything. Stateful work uses ` + "`/api/v1/sessions`" + ` and pages.
* Most endpoints that drive a browser occupy a browser slot (see ` + "`security.maxConcurrentRequests`" + `) and are marked with ` + "`x-surfmonkey-browser-slot`" + `.
* Durations in request bodies are milliseconds unless the field name says otherwise.
* GET variants of the common one-shot endpoints accept the same fields as query parameters, using dots for nested objects (` + "`viewport.width=800`" + `).`

type tagDef struct{ name, description string }

var tagOrder = []tagDef{
	{"System", "Health, readiness, version, metrics and the OpenAPI document."},
	{"Capture", "One-shot screenshots, PDFs, MHTML archives and recordings of a URL or HTML snippet."},
	{"Extract", "One-shot content, text, metadata, links, structured data, SEO and scraping operations."},
	{"Analyze", "One-shot performance, accessibility, network (HAR), console and visual comparison operations."},
	{"Automate", "Run multi-step scripts and batches against fresh pages."},
	{"Sessions", "Create and manage long-lived isolated browser contexts."},
	{"Pages", "Create and manage tabs inside a session."},
	{"Navigation", "Load URLs, move through history and wait for conditions on a page."},
	{"Page Capture", "Screenshots, PDFs and archives of an existing page."},
	{"DOM", "Query, extract and inspect the document of a page."},
	{"Input", "Mouse, keyboard, touch, forms and file uploads."},
	{"Emulation", "Devices, viewport, user agent, locale, timezone, geolocation, media, network and CPU conditions."},
	{"Network", "Request log, response bodies, interception rules, HAR export and cache."},
	{"Cookies & Storage", "Cookies, localStorage and sessionStorage."},
	{"Console & Dialogs", "Console messages, exceptions and JavaScript dialogs."},
	{"Downloads", "Files downloaded by pages."},
	{"Scripting", "Evaluate JavaScript, inject init scripts and styles, raw DevTools protocol access."},
	{"Events", "Server-Sent Events stream of page activity."},
	{"Diagnostics", "Performance metrics, tracing, accessibility tree and screen recording of a page."},
	{"Jobs", "Asynchronous execution with polling and webhooks."},
	{"Reference", "Device presets, network presets, key names and other catalogues."},
	{"Admin", "Operational endpoints protected by the admin key."},
}

// Handle registers a documented route.
func (r *Router) Handle(method, path string, h HandlerFunc, op openapi.Op) {
	method = strings.ToUpper(method)
	// The document says a key can be refused for lacking a scope only where the server asks for one.
	op.NeedsScope = scopeFor(op, path) != ""
	if err := r.spec.Add(method, path, op); err != nil {
		panic(fmt.Sprintf("register %s %s: %v", method, path, err))
	}
	r.routes = append(r.routes, Route{Method: method, Path: path, ID: op.ID, Tags: op.Tags, Heavy: op.Heavy, NoAuth: op.NoAuth, Admin: op.Admin})
	final := r.s.routeHandler(h, op)
	muxPath := path
	if muxPath == "/" {
		muxPath = "/{$}"
	}
	// GET patterns also serve HEAD requests.
	r.mux.Handle(method+" "+muxPath, final)
}

// Routes returns the registered routes sorted by path.
func (r *Router) Routes() []Route {
	out := append([]Route{}, r.routes...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// Handler returns the mux without global middleware.
func (r *Router) Handler() http.Handler { return r.mux }
