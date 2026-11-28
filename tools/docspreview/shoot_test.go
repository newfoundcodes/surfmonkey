package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func pngOf(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.White)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// fakeSurfmonkey answers the screenshot endpoint: a PNG as large as the view asks for, or what the test says is wrong with the page.
type fakeSurfmonkey struct {
	mu       sync.Mutex
	requests []map[string]any
	wrong    map[string]string // page -> "500", "text", "empty" ...
}

func (f *fakeSurfmonkey) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/v1/screenshot" || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.requests = append(f.requests, body)
	f.mu.Unlock()
	url, _ := body["url"].(string)
	vp, _ := body["viewport"].(map[string]any)
	if strings.HasSuffix(url, "/tall/") && body["clip"] == nil {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":400,"detail":"resulting image would exceed 16384 pixels in one dimension; reduce scale or viewport"}`))
		return
	}
	if clip, ok := body["clip"].(map[string]any); ok {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngOf(int(clip["width"].(float64)), int(clip["height"].(float64))))
		return
	}
	for page, wrong := range f.wrong {
		if !strings.HasSuffix(url, page) {
			continue
		}
		switch wrong {
		case "500":
			http.Error(w, "the page\ndid not load:\tnavigation timeout", http.StatusInternalServerError)
		case "text":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>not an image</html>"))
		case "garbage":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("not a png"))
		}
		return
	}
	w.Header().Set("Content-Type", "image/png")
	if vp["mobile"] == true {
		_, _ = w.Write(pngOf(390, 5000))
		return
	}
	_, _ = w.Write(pngOf(1280, 3000))
}

func TestTakesTheTwoViewsOfEveryPage(t *testing.T) {
	fake := &fakeSurfmonkey{wrong: map[string]string{"/broken/": "500", "/html/": "text", "/garbage/": "garbage"}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	out := filepath.Join(t.TempDir(), "preview")
	r := renderer{client: srv.Client(), server: srv.URL, siteURL: "http://127.0.0.1:4321"}

	m, err := r.render([]string{"/", "/guides/sessions/", "/broken/", "/html/", "/garbage/"}, out, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Pages) != 5 || m.More != 4 || m.rendered() != 4 {
		t.Fatalf("%d pages, %d more, %d views: %+v", len(m.Pages), m.More, m.rendered(), m)
	}
	home := m.Pages[0]
	if home.Shots[0] != (Shot{Name: "desktop", File: "home-desktop.png", Width: 1280, Height: 3000, Bytes: len(pngOf(1280, 3000))}) {
		t.Errorf("the desktop view of the front page: %+v", home.Shots[0])
	}
	if s := m.Pages[1].Shots[1]; s.File != "guides-sessions-mobile.png" || s.Width != 390 || s.Height != 5000 {
		t.Errorf("the phone view of a guide: %+v", s)
	}
	for _, name := range []string{"home-desktop.png", "home-mobile.png", "guides-sessions-desktop.png", "guides-sessions-mobile.png"} {
		if data, err := os.ReadFile(filepath.Join(out, name)); err != nil || len(data) == 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
	for i, want := range []string{"the server answered 500: the page did not load: navigation timeout", `the server answered with "text/html"`, "image: unknown format"} {
		s := m.Pages[2+i].Shots[0]
		if s.File != "" || !strings.Contains(s.Error, want) {
			t.Errorf("page %s: %+v, want the error to say %q", m.Pages[2+i].Path, s, want)
		}
	}

	// What was asked of the server.
	if len(fake.requests) != 10 {
		t.Fatalf("%d requests for 5 pages and 2 views", len(fake.requests))
	}
	desktop, phone := fake.requests[0], fake.requests[1]
	if desktop["url"] != "http://127.0.0.1:4321/" || desktop["fullPage"] != true || desktop["format"] != "png" || desktop["waitUntil"] != "networkidle" || desktop["colorScheme"] != "light" {
		t.Errorf("the desktop request: %v", desktop)
	}
	if vp, _ := desktop["viewport"].(map[string]any); vp["width"] != float64(1280) || vp["height"] != float64(800) {
		t.Errorf("the desktop viewport: %v", desktop["viewport"])
	}
	if vp, _ := phone["viewport"].(map[string]any); vp["width"] != float64(390) || vp["mobile"] != true || vp["deviceScaleFactor"] != float64(1) || phone["colorScheme"] != "dark" || phone["device"] != nil || phone["hideScrollbars"] != true {
		t.Errorf("the phone request: %v", phone)
	}
	if desktop["hideScrollbars"] != true || desktop["disableAnimations"] != true || desktop["clip"] != nil {
		t.Errorf("the desktop request: %v", desktop)
	}
}

// What a view says about the site is what the site says about itself; when one of them changes, a view of the light theme
// that is dark, or a diagram that is half drawn, is what a pull request would be shown.
func TestTheViewsAgreeWithTheSite(t *testing.T) {
	theme, err := os.ReadFile("../../docs/src/components/ThemeProvider.astro")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(theme), "localStorage.getItem('"+themeKey+"')") {
		t.Errorf("the site does not keep its theme in %q any more", themeKey)
	}
	diagrams, err := os.ReadFile("../../docs/src/components/MarkdownContent.astro")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".sm-mermaid .mermaid", "data-processed"} {
		if !strings.Contains(string(diagrams), want) {
			t.Errorf("the page script of the diagrams no longer has %q, which the views wait for", want)
		}
	}

	for _, spec := range shotSpecs {
		scheme, _ := spec.Request["colorScheme"].(string)
		scripts, _ := spec.Request["injectScripts"].([]string)
		if len(scripts) != 1 || !strings.Contains(scripts[0], "'"+scheme+"'") || !strings.Contains(scripts[0], themeKey) {
			t.Errorf("%s: the script that picks the theme %q is %v", spec.Name, scheme, scripts)
		}
		if spec.Request["waitForFunction"] != diagramsDrawn {
			t.Errorf("%s does not wait for the diagrams", spec.Name)
		}
	}
	if got := themeScript("light"); got != "try{localStorage.setItem('starlight-theme','light')}catch(e){}" {
		t.Errorf("themeScript = %q", got)
	}
}

func TestATallPageIsShownFromItsTop(t *testing.T) {
	fake := &fakeSurfmonkey{wrong: map[string]string{"/broken/": "500"}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	r := renderer{client: srv.Client(), server: srv.URL, siteURL: "http://127.0.0.1:4321"}

	m, err := r.render([]string{"/tall/", "/broken/"}, t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	desktop, phone := m.Pages[0].Shots[0], m.Pages[0].Shots[1]
	if desktop.Cut != maxHeight || desktop.Width != 1280 || desktop.Height != maxHeight || phone.Cut != maxHeight || phone.Width != 390 || phone.Height != maxHeight {
		t.Errorf("the views of a tall page: %+v, %+v", desktop, phone)
	}
	if !m.cut() {
		t.Error("the manifest does not know that a view was cut")
	}
	// Each view asked for the whole page, was refused, and asked for the top of it; a page that failed for another reason did not ask again.
	if len(fake.requests) != 6 {
		t.Fatalf("%d requests: two views of a tall page asking twice, and two of a broken page asking once", len(fake.requests))
	}
	whole, top := fake.requests[0], fake.requests[1]
	if whole["fullPage"] != true || whole["clip"] != nil {
		t.Errorf("the first request: %v", whole)
	}
	if clip, _ := top["clip"].(map[string]any); clip["x"] != float64(0) || clip["y"] != float64(0) || clip["width"] != float64(1280) || clip["height"] != float64(maxHeight) || top["fullPage"] != false {
		t.Errorf("the request for the top: %v", top)
	}
	if top := fake.requests[3]; top["clip"].(map[string]any)["width"] != float64(390) {
		t.Errorf("the phone is cut as wide as it is: %v", top["clip"])
	}
	if s := m.Pages[1].Shots[0]; s.Cut != 0 || s.Error == "" {
		t.Errorf("a failure keeps nothing of a cut: %+v", s)
	}
	if tooTall(nil) || tooTall(&serverError{Status: 500, Body: "would exceed"}) || tooTall(&serverError{Status: 400, Body: "no"}) || !tooTall(fmt.Errorf("wrapped: %w", &serverError{Status: 400, Body: "x would exceed y"})) {
		t.Error("tooTall does not tell a tall page from another refusal")
	}
}

func TestTheGalleryHasWhatWasTaken(t *testing.T) {
	m := Manifest{Version: 1, More: 2, Pages: []Page{
		{Path: "/a/", Shots: []Shot{{Name: "desktop", File: "a-desktop.png", Width: 1280, Height: 900}, {Name: "mobile", Error: "the <b>server</b> said no"}}},
		{Path: "/b/", Shots: []Shot{{Name: "desktop", File: "b-desktop.png", Width: 1280, Height: 10000, Cut: 10000}}},
	}}
	dir := t.TempDir()
	if err := writeGallery(dir, m); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	for _, want := range []string{
		"2 views of 2 pages",
		"desktop, 1280 × 10000, the top of a taller page",
		"2 more pages changed and are not shown.",
		"<h2>/a/</h2>",
		`<img src="a-desktop.png" alt="desktop view of the page" loading="lazy">`,
		"desktop, 1280 × 900",
		"mobile: the &lt;b&gt;server&lt;/b&gt; said no",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the gallery lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<script") || strings.Contains(html, "<b>server") {
		t.Errorf("the gallery runs something, or lets an error write markup:\n%s", html)
	}
}

func TestNamesOfFilesAndMessages(t *testing.T) {
	for page, want := range map[string]string{"/": "home-desktop.png", "/api/overview/": "api-overview-desktop.png", "/a/B_c.d/": "a-b-c-d-desktop.png"} {
		if got := fileFor(page, "desktop"); got != want {
			t.Errorf("fileFor(%q) = %q, want %q", page, got, want)
		}
	}
	if got := oneLine("a\n\n b\t\tc\x00d", 100); got != "a b c d" {
		t.Errorf("oneLine = %q", got)
	}
	if got := oneLine(strings.Repeat("x", 500), 40); len(got) != 40 {
		t.Errorf("oneLine kept %d characters", len(got))
	}
}

func TestTheShootCommand(t *testing.T) {
	fake := &fakeSurfmonkey{wrong: map[string]string{"/broken/": "500"}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	d := deps{client: srv.Client()}
	dir := t.TempDir()
	pages := filepath.Join(dir, "pages.json")
	write := func(content string) {
		if err := os.WriteFile(pages, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(`{"pages": ["/a/", "/broken/"], "more": 3}`)
	out := filepath.Join(dir, "out")
	var stdout, stderr bytes.Buffer
	if err := cmdShoot([]string{"-pages", pages, "-server", srv.URL, "-out", out}, d, &stdout, &stderr); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "2 pages, 2 views taken of 4") || !strings.Contains(stderr.String(), "/broken/ desktop: the server answered 500") {
		t.Errorf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
	var m Manifest
	data, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil || json.Unmarshal(data, &m) != nil || m.More != 3 || len(m.Pages) != 2 {
		t.Errorf("manifest.json: %v\n%s", err, data)
	}
	if _, err := os.Stat(filepath.Join(out, "index.html")); err != nil {
		t.Error(err)
	}

	// A page that fails is told on the pull request and does not fail the run, unless the run is strict.
	if err := cmdShoot([]string{"-pages", pages, "-server", srv.URL, "-out", filepath.Join(dir, "out-strict"), "-strict"}, d, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "2 of 4 views could not be taken") {
		t.Errorf("a strict run in which a page failed: %v", err)
	}

	// Nothing taken is a failure; nothing to take is not.
	write(`{"pages": ["/broken/"], "more": 0}`)
	if err := cmdShoot([]string{"-pages", pages, "-server", srv.URL, "-out", filepath.Join(dir, "out2")}, d, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "not one view") {
		t.Errorf("a run in which nothing was taken: %v", err)
	}
	write(`{"pages": [], "more": 0}`)
	if err := cmdShoot([]string{"-pages", pages, "-server", srv.URL, "-out", filepath.Join(dir, "out3")}, d, &stdout, &stderr); err != nil {
		t.Errorf("no pages: %v", err)
	}

	// What it will not do.
	write(`{"pages": ["/a/"]}`)
	for name, args := range map[string][]string{
		"no pages file":             {},
		"a server that is not here": {"-pages", pages, "-server", "https://example.com"},
		"a site that is not here":   {"-pages", pages, "-site-url", "http://10.0.0.5:4321"},
		"a file that is not there":  {"-pages", filepath.Join(dir, "none.json")},
	} {
		if err := cmdShoot(append(args, "-out", filepath.Join(dir, "out4")), d, &stdout, &stderr); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for name, body := range map[string]string{"an address that is not a page": `{"pages": ["/a/../../etc/"]}`, "not JSON": `pages`} {
		write(body)
		if err := cmdShoot([]string{"-pages", pages, "-out", filepath.Join(dir, "out5")}, d, &stdout, &stderr); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
