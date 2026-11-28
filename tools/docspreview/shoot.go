package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"image"
	_ "image/png" // registers the decoder that image.DecodeConfig needs
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// A shot is one way of looking at a page: the request that Surfmonkey is given besides the address.
type shotSpec struct {
	Name    string
	Width   int // of the page, in CSS pixels, which is what a cut of a tall page is as wide as
	Request map[string]any
}

// maxHeight is how much of a page is shown when the page is taller than a screenshot can be: the top of it, which is what a
// reader meets first, and as much as the Chrome of the runners makes into an image without effort.
const maxHeight = 10000

// The site keeps the theme that a reader picked in the browser, and starts dark (docs/src/components/ThemeProvider.astro): a view
// of the light theme puts its choice where the reader's would be, before any script of the page runs, and emulates the
// preference of the system as well. The diagrams of the pages are drawn by a script after the page has loaded
// (docs/src/components/MarkdownContent.astro), and a view waits for them, as the accessibility check of the site does.
const (
	themeKey      = "starlight-theme"
	diagramsDrawn = `document.querySelectorAll('.sm-mermaid .mermaid:not([data-processed])').length === 0`
)

func themeScript(theme string) string {
	return "try{localStorage.setItem('" + themeKey + "','" + theme + "')}catch(e){}"
}

// view makes the request of a view: the viewport, the theme, and what every view has.
func view(name, theme string, width int, viewport map[string]any) shotSpec {
	return shotSpec{Name: name, Width: width, Request: map[string]any{
		"viewport":          viewport,
		"colorScheme":       theme,
		"injectScripts":     []string{themeScript(theme)},
		"waitForFunction":   diagramsDrawn,
		"hideScrollbars":    true,
		"disableAnimations": true,
	}}
}

// shotSpecs are a desktop in the light theme and a phone in the dark one: the two widths that a layout breaks at, and both
// themes. The phone is a pixel to a pixel, so that a page of it is as light as a page of the desktop.
var shotSpecs = []shotSpec{
	view("desktop", "light", 1280, map[string]any{"width": 1280, "height": 800}),
	view("mobile", "dark", 390, map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": true, "hasTouch": true}),
}

// Shot is what became of one view of a page.
type Shot struct {
	Name   string `json:"name"`
	File   string `json:"file,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Bytes  int    `json:"bytes,omitempty"`
	Cut    int    `json:"cut,omitempty"` // the page is taller, and this is the height of it that is shown
	Error  string `json:"error,omitempty"`
}

// Page is a page of the site and its views.
type Page struct {
	Path  string `json:"path"`
	Shots []Shot `json:"shots"`
}

// Manifest is what the run of the screenshots wrote down, for the gallery and for the comment.
type Manifest struct {
	Version int    `json:"version"`
	Pages   []Page `json:"pages"`
	More    int    `json:"more,omitempty"` // pages that changed and were not rendered
}

const manifestVersion = 1

// renderer takes the screenshots from a Surfmonkey server of the site that another server serves.
type renderer struct {
	client  *http.Client
	server  string // the Surfmonkey server: http://127.0.0.1:9876
	siteURL string // the built site: http://127.0.0.1:4321
}

const maxImageBytes = 48 << 20

// serverError is the answer of the server when it refuses.
type serverError struct {
	Status int
	Body   string
}

func (e *serverError) Error() string {
	return fmt.Sprintf("the server answered %d: %s", e.Status, oneLine(e.Body, 300))
}

// tooTall reports whether the server refused the page for being taller than an image can be.
func tooTall(err error) bool {
	var se *serverError
	return errors.As(err, &se) && se.Status == http.StatusBadRequest && strings.Contains(se.Body, "would exceed")
}

// shoot asks the server for one view of a page and returns the PNG: the whole page, or the top of it, cut high, when cut is more
// than 0.
func (r renderer) shoot(page string, spec shotSpec, cut int) ([]byte, error) {
	body := map[string]any{
		"url":       r.siteURL + page,
		"fullPage":  true,
		"format":    "png",
		"waitUntil": "networkidle",
	}
	for k, v := range spec.Request {
		body[k] = v
	}
	if cut > 0 {
		body["fullPage"] = false
		body["clip"] = map[string]any{"x": 0, "y": 0, "width": spec.Width, "height": cut}
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Post(r.server+"/api/v1/screenshot", "application/json", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &serverError{Status: resp.StatusCode, Body: string(got)}
	}
	if len(got) > maxImageBytes {
		return nil, fmt.Errorf("the image is more than %d bytes", maxImageBytes)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		return nil, fmt.Errorf("the server answered with %q, not a PNG", ct)
	}
	return got, nil
}

// oneLine cuts a message from a server down to a line that can be shown: no control characters, no more than n.
func oneLine(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsControl(r) || unicode.IsSpace(r):
			if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
				b.WriteByte(' ')
			}
		default:
			b.WriteRune(r)
		}
		if b.Len() >= n {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

var notFileName = regexp.MustCompile(`[^a-z0-9]+`)

// fileFor names the file of a view of a page: the path with dashes, and the name of the view.
func fileFor(page, view string) string {
	slug := strings.Trim(notFileName.ReplaceAllString(strings.ToLower(page), "-"), "-")
	if slug == "" {
		slug = "home"
	}
	return slug + "-" + view + ".png"
}

// render takes every view of every page into dir, and returns the manifest. A page that fails is in it with its error, and
// does not stop the others.
func (r renderer) render(pages []string, dir string, more int) (Manifest, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Manifest{}, err
	}
	m := Manifest{Version: manifestVersion, More: more}
	for _, page := range pages {
		p := Page{Path: page}
		for _, spec := range shotSpecs {
			s := Shot{Name: spec.Name}
			png, err := r.shoot(page, spec, 0)
			if tooTall(err) {
				s.Cut = maxHeight
				png, err = r.shoot(page, spec, maxHeight)
			}
			if err == nil {
				var cfg image.Config
				if cfg, _, err = image.DecodeConfig(bytes.NewReader(png)); err == nil {
					s.File, s.Width, s.Height, s.Bytes = fileFor(page, spec.Name), cfg.Width, cfg.Height, len(png)
					err = os.WriteFile(filepath.Join(dir, s.File), png, 0o644)
				}
			}
			if err != nil {
				s.File, s.Width, s.Height, s.Bytes, s.Cut, s.Error = "", 0, 0, 0, 0, oneLine(err.Error(), 300)
			}
			p.Shots = append(p.Shots, s)
		}
		m.Pages = append(m.Pages, p)
	}
	return m, nil
}

// cut reports whether a view of the manifest shows only the top of its page.
func (m Manifest) cut() bool {
	for _, p := range m.Pages {
		for _, s := range p.Shots {
			if s.Cut > 0 && s.File != "" {
				return true
			}
		}
	}
	return false
}

// rendered counts the views that were taken.
func (m Manifest) rendered() int {
	n := 0
	for _, p := range m.Pages {
		for _, s := range p.Shots {
			if s.File != "" {
				n++
			}
		}
	}
	return n
}

var galleryTemplate = template.Must(template.New("gallery").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Documentation preview</title>
<style>
body { font: 16px/1.5 system-ui, sans-serif; margin: 2rem auto; max-width: 96rem; padding: 0 1rem; color: #1b1b1f; background: #fff; }
h1 { font-size: 1.5rem; }
h2 { font-size: 1.1rem; margin: 2.5rem 0 .75rem; font-family: ui-monospace, monospace; }
.views { display: flex; gap: 1.5rem; align-items: flex-start; flex-wrap: wrap; }
figure { margin: 0; }
figcaption { font-size: .85rem; color: #555; margin-bottom: .25rem; }
img { max-width: 100%; height: auto; border: 1px solid #ccc; }
.desktop img { width: 56rem; }
.mobile img { width: 20rem; }
.failed { color: #a00; }
</style>
</head>
<body>
<h1>Documentation preview</h1>
<p>{{.Rendered}} views of {{len .Pages}} pages, rendered by Surfmonkey from the site that the pull request builds.{{if .More}} {{.More}} more pages changed and are not shown.{{end}}</p>
{{range .Pages}}<section>
<h2>{{.Path}}</h2>
<div class="views">
{{range .Shots}}{{if .File}}<figure class="{{.Name}}"><figcaption>{{.Name}}, {{.Width}} × {{.Height}}{{if .Cut}}, the top of a taller page{{end}}</figcaption><a href="{{.File}}"><img src="{{.File}}" alt="{{$.Alt .}}" loading="lazy"></a></figure>
{{else}}<figure class="{{.Name}}"><figcaption class="failed">{{.Name}}: {{.Error}}</figcaption></figure>
{{end}}{{end}}</div>
</section>
{{end}}</body>
</html>
`))

type gallery struct {
	Manifest
	Rendered int
}

func (g gallery) Alt(s Shot) string { return s.Name + " view of the page" }

// writeGallery writes index.html next to the screenshots: nothing in it needs a server or a script.
func writeGallery(dir string, m Manifest) error {
	var b bytes.Buffer
	if err := galleryTemplate.Execute(&b, gallery{Manifest: m, Rendered: m.rendered()}); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "index.html"), b.Bytes(), 0o644)
}
