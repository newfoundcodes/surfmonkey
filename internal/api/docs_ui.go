package api

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// The interactive API reference at /docs is a single HTML page that loads
// Scalar's standalone bundle. The bundle is pinned to one version and one
// file on the CDN and checked with Subresource Integrity, the page carries a
// strict Content Security Policy (no inline or eval'd script, no third-party
// fonts, no request proxy), and the configuration keeps Scalar from talking
// to anything but this server.

const (
	// scalarVersion is the pinned @scalar/api-reference release. Bump it
	// together with scalarIntegrity (sha384 of dist/browser/standalone.js in
	// the npm tarball, base64; the CDN serves that file byte for byte).
	scalarVersion   = "1.82.1"
	scalarURL       = "https://cdn.jsdelivr.net/npm/@scalar/api-reference@" + scalarVersion + "/dist/browser/standalone.js"
	scalarIntegrity = "sha384-3llXraiLKrfG/eL4517CCzYH4wdaQ+bXhZeTcZKnEyJUu2vwIdsFBOVMa3m5lD4h"
)

// docsIconPNG is the icon of Surfmonkey at 64 by 64 pixels: the favicon of the page. docs/scripts/icons.mjs makes it from
// docs/src/assets/icon.png, and docs/scripts/icons.test.mjs holds it to that picture. It goes into the page as a data: URI
// (the policy's img-src allows data:), so the page needs no request for it and the server no route of its own.
//
//go:embed docs_icon.png
var docsIconPNG []byte

// docsIconURL is docsIconPNG as the data: URI that the page names.
var docsIconURL = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(docsIconPNG)) //nolint:gosec // the icon embedded in the binary, not input

var docsTemplate = template.Must(template.New("docs").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>{{.Title}} – API reference</title>
<meta name="description" content="Interactive API reference for {{.Title}}.">
<link rel="icon" type="image/png" sizes="64x64" href="{{.Icon}}">
<style>body{margin:0;background:#0b0c10;color:#e6e6e6;font-family:system-ui,sans-serif}</style>
</head>
<body>
<script id="api-reference" data-url="{{.Spec}}" data-configuration="{{.Config}}"></script>
<script src="{{.Script}}"{{.IntegrityAttr}}></script>
<noscript>JavaScript is required to render the API reference. The raw document is available at <a href="{{.Spec}}">{{.Spec}}</a>.</noscript>
</body>
</html>
`))

// integrityRe is the shape of a Subresource Integrity value; anything else
// configured under docs.scriptIntegrity is dropped rather than emitted.
var integrityRe = regexp.MustCompile(`^sha(256|384|512)-[A-Za-z0-9+/]+=*$`)

// docsScript returns the script URL and integrity value of the reference
// UI: the pinned CDN bundle, or a self-hosted copy from docs.scriptUrl.
func (s *Server) docsScript() (src, integrity string) {
	if u := strings.TrimSpace(s.cfg.Docs.ScriptURL); u != "" {
		integrity = strings.TrimSpace(s.cfg.Docs.ScriptIntegrity)
		if !integrityRe.MatchString(integrity) {
			integrity = ""
		}
		return u, integrity
	}
	return scalarURL, scalarIntegrity
}

// integrityAttr renders the integrity attributes for a value that passed
// integrityRe (so it needs no escaping; html/template would turn the base64
// '+' into an entity, which browsers accept but humans misread).
func integrityAttr(integrity string) template.HTMLAttr {
	if integrity == "" {
		return ""
	}
	return template.HTMLAttr(` integrity="` + integrity + `" crossorigin="anonymous"`) //nolint:gosec // validated by integrityRe
}

// docsCSP builds the page's Content Security Policy: scripts only from the
// pinned bundle, styles inline (Scalar injects them) from this origin,
// connections to this server only.
func (s *Server) docsCSP(script string) string {
	self := strings.TrimRight(s.PublicURL(), "/")
	scriptSrc := script
	if u, err := url.Parse(script); err == nil && u.Scheme != "" && u.Host != "" {
		// CSP matches on the full URL when a path is given; keep the exact file.
		scriptSrc = u.Scheme + "://" + u.Host + u.Path
	}
	return strings.Join([]string{
		"default-src 'none'",
		"script-src " + scriptSrc,
		"style-src 'self' 'unsafe-inline'",
		"font-src 'self' data:",
		"img-src 'self' data: blob:",
		"connect-src 'self' " + self,
		"worker-src blob:",
		"frame-ancestors 'none'",
		"base-uri 'none'",
		"form-action 'none'",
		"object-src 'none'",
	}, "; ")
}

func (s *Server) handleDocs(c *Ctx) error {
	base := strings.TrimRight(s.PublicURL(), "/")
	script, integrity := s.docsScript()
	h := c.W.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", s.docsCSP(script))
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	// Scalar's configuration: dark theme, no request proxy (requests go
	// straight to this server), no third-party fonts, no download of
	// anything beyond the bundle and the document.
	config, _ := json.Marshal(map[string]any{
		"theme": "deepSpace", "layout": "modern", "darkMode": true, "searchHotKey": "k",
		"proxyUrl": "", "withDefaultFonts": false,
		"metaData": map[string]any{"title": s.cfg.Docs.Title},
	})
	var buf bytes.Buffer
	if err := docsTemplate.Execute(&buf, map[string]any{
		"Title":         s.cfg.Docs.Title,
		"Spec":          base + "/openapi.json",
		"Config":        string(config),
		"Script":        script,
		"IntegrityAttr": integrityAttr(integrity),
		"Icon":          docsIconURL,
	}); err != nil {
		return err
	}
	c.W.WriteHeader(http.StatusOK)
	_, err := c.W.Write(buf.Bytes())
	return err
}
