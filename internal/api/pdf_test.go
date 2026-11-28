package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/pdfx"
)

func TestAPIPDFFeatures(t *testing.T) {
	h := startAPI(t)
	// Metadata, page breaks and info on a one-shot print.
	resp, data := h.do("POST", "/api/v1/pdf", map[string]any{
		"html":             `<h1>One</h1><p>first</p><h1>Two</h1><p>second</p><h1>Three</h1><table><tr><td>x</td></tr></table>`,
		"format":           "A4",
		"pageBreakBefore":  []string{"h1"},
		"avoidBreakInside": []string{"table"},
		"metadata":         map[string]any{"title": "Chapters", "author": "Nathanne", "keywords": []string{"k1", "k2"}, "custom": map[string]string{"Dept": "R&D"}},
		"info":             true,
	})
	if resp.StatusCode != 200 || !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatalf("pdf %d %s", resp.StatusCode, data[:min(len(data), 200)])
	}
	if resp.Header.Get("X-Surfmonkey-Pages") != "3" {
		t.Fatalf("pages header %q", resp.Header.Get("X-Surfmonkey-Pages"))
	}
	info, err := pdfx.Describe(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	if info.Pages != 3 || info.Title != "Chapters" || info.Author != "Nathanne" || len(info.Keywords) != 2 || info.Properties["Dept"] != "R&D" || info.Producer != "Surfmonkey" {
		t.Fatalf("metadata: %+v", info)
	}
	// JSON envelope carries info.
	env := h.json("POST", "/api/v1/pdf", map[string]any{"html": "<p>hi</p>", "encoding": "json", "info": true, "metadata": map[string]any{"subject": "s"}}, 200)
	if env["pages"] != float64(1) || env["info"].(map[string]any)["subject"] != "s" {
		t.Fatalf("envelope: %v", env)
	}
	// Title defaults to the document title when metadata is requested.
	resp, data = h.do("POST", "/api/v1/pdf", map[string]any{"url": h.site + "/", "metadata": map[string]any{"author": "a"}})
	if resp.StatusCode != 200 {
		t.Fatalf("pdf url %d %s", resp.StatusCode, data)
	}
	if info, _ := pdfx.Describe(context.Background(), data); info == nil || info.Title != "API Test" {
		t.Fatalf("default title: %+v", info)
	}
	// Header template from a URL.
	resp, data = h.do("POST", "/api/v1/pdf", map[string]any{"html": "<p>body</p>", "headerTemplateUrl": h.site + "/other", "margin": "25mm"})
	if resp.StatusCode != 200 || !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatalf("header url %d %s", resp.StatusCode, data)
	}
	// Merge: two rendered documents plus one uploaded PDF.
	resp, merged := h.do("POST", "/api/v1/pdf/merge", map[string]any{
		"documents": []map[string]any{
			{"html": "<h1>A</h1>", "format": "A5"},
			{"url": h.site + "/other", "format": "A4", "landscape": true},
			{"pdfBase64": base64.StdEncoding.EncodeToString(data)},
		},
		"metadata": map[string]any{"title": "Merged doc", "author": "Nathanne"},
	})
	if resp.StatusCode != 200 || !bytes.HasPrefix(merged, []byte("%PDF")) {
		t.Fatalf("merge %d %s", resp.StatusCode, merged[:min(len(merged), 300)])
	}
	minfo, err := pdfx.Describe(context.Background(), merged)
	if err != nil {
		t.Fatal(err)
	}
	if minfo.Pages != 3 || minfo.Title != "Merged doc" || len(minfo.PageSizes) < 2 {
		t.Fatalf("merged info: %+v", minfo)
	}
	// Info endpoint with JSON and raw bodies.
	got := h.json("POST", "/api/v1/pdf/info", map[string]any{"pdfBase64": base64.StdEncoding.EncodeToString(merged)}, 200)
	if got["pages"] != float64(3) || got["title"] != "Merged doc" {
		t.Fatalf("info endpoint: %v", got)
	}
	req, _ := newRawRequest(h, "/api/v1/pdf/info", "application/pdf", merged)
	raw, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Body.Close()
	if raw.StatusCode != 200 {
		t.Fatalf("raw info %d", raw.StatusCode)
	}
	// Errors.
	resp, data = h.do("POST", "/api/v1/pdf/info", map[string]any{"pdfBase64": base64.StdEncoding.EncodeToString([]byte("nope"))})
	if resp.StatusCode != 400 || !strings.Contains(string(data), "not a PDF") {
		t.Fatalf("junk info %d %s", resp.StatusCode, data)
	}
	resp, data = h.do("POST", "/api/v1/pdf/merge", map[string]any{"documents": []map[string]any{}})
	if resp.StatusCode != 400 {
		t.Fatalf("empty merge %d %s", resp.StatusCode, data)
	}
	resp, data = h.do("POST", "/api/v1/pdf", map[string]any{"html": "<p>x</p>", "pageBreakBefore": []string{"h1 { color: red }"}})
	if resp.StatusCode != 400 {
		t.Fatalf("bad selector %d %s", resp.StatusCode, data)
	}
	// A custom entry that cannot be a key of the document is the mistake of the caller, answered before anything is
	// printed, for one page and for a merge alike.
	resp, data = h.do("POST", "/api/v1/pdf", map[string]any{"html": "<p>x</p>", "metadata": map[string]any{"custom": map[string]string{"": "no key"}}})
	if resp.StatusCode != 400 || !strings.Contains(string(data), "custom key") {
		t.Fatalf("empty metadata key %d %s", resp.StatusCode, data)
	}
	resp, data = h.do("POST", "/api/v1/pdf/merge", map[string]any{
		"documents": []map[string]any{{"html": "<p>x</p>"}, {"html": "<p>y</p>"}},
		"metadata":  map[string]any{"custom": map[string]string{"two words": "v"}},
	})
	if resp.StatusCode != 400 || !strings.Contains(string(data), "two words") {
		t.Fatalf("merge with a metadata key that has a space %d %s", resp.StatusCode, data)
	}
	resp, data = h.do("POST", "/api/v1/pdf/merge", map[string]any{
		"documents": []map[string]any{{"html": "<p>x</p>"}, {"html": "<p>y</p>", "metadata": map[string]any{"custom": map[string]string{"a/b": "v"}}}},
	})
	if resp.StatusCode != 400 || !strings.Contains(string(data), "a/b") {
		t.Fatalf("merge with a metadata key that has a slash in a document %d %s", resp.StatusCode, data)
	}
}

func newRawRequest(h *apiHarness, path, contentType string, body []byte) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodPost, h.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	return req, nil
}

func TestAPITemplatesAndFonts(t *testing.T) {
	h := startAPI(t)
	// Templating.
	env := h.json("POST", "/api/v1/text", map[string]any{
		"html":         `<h1>{{.title}}</h1><ul>{{range .items}}<li>{{.}}</li>{{end}}</ul><p>{{money "$" (mul .price 2)}} {{.missing}}</p>`,
		"templateData": map[string]any{"title": "<Hi>", "items": []string{"a", "b"}, "price": 1.25},
	}, 200)
	if txt := env["content"].(string); !strings.Contains(txt, "<Hi>") || !strings.Contains(txt, "$2.50") || !strings.Contains(txt, "a\nb") {
		t.Fatalf("templated text: %q", txt)
	}
	resp, data := h.do("POST", "/api/v1/text", map[string]any{"html": `{{.missing}}`, "templateData": map[string]any{}, "templateStrict": true})
	if resp.StatusCode != 400 {
		t.Fatalf("strict template %d %s", resp.StatusCode, data)
	}
	resp, data = h.do("POST", "/api/v1/text", map[string]any{"url": h.site, "templateData": map[string]any{}})
	if resp.StatusCode != 400 {
		t.Fatalf("templateData without html %d %s", resp.StatusCode, data)
	}
	// setContent on a session page renders templates too.
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	P := "/api/v1/sessions/" + sid + "/pages/" + pid
	h.json("PUT", P+"/content", map[string]any{"html": `<h1 id="h">{{.title | upper}}</h1>`, "templateData": map[string]any{"title": "hello"}}, 200)
	env = h.json("GET", P+"/text?selector=%23h", nil, 200)
	if env["content"] != "HELLO" {
		t.Fatalf("templated setContent: %v", env)
	}
	resp, data = h.do("PUT", P+"/content", map[string]any{"html": `{{.missing}}`, "templateData": map[string]any{}, "templateStrict": true})
	if resp.StatusCode != 400 {
		t.Fatalf("strict setContent template %d %s", resp.StatusCode, data)
	}
	h.json("DELETE", "/api/v1/sessions/"+sid, nil, 200)
	// Fonts: upload DejaVu Sans Bold under a custom family and check it is used.
	fontData, err := os.ReadFile("/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf")
	if err != nil {
		t.Skip("no test font available")
	}
	env = h.json("POST", "/api/v1/evaluate", map[string]any{
		"html":       `<p id="t" style="font-family: 'Brand Sans', serif; font-size: 40px">Hello fonts</p>`,
		"fonts":      []map[string]any{{"family": "Brand Sans", "contentBase64": base64.StdEncoding.EncodeToString(fontData), "weight": "400"}},
		"expression": `document.fonts.ready.then(() => document.fonts.check("40px 'Brand Sans'"))`,
	}, 200)
	if env["result"] != true {
		t.Fatalf("font not loaded: %v", env)
	}
	// Invalid font definitions are rejected.
	resp, data = h.do("POST", "/api/v1/text", map[string]any{"html": "<p>x</p>", "fonts": []map[string]any{{"family": "X", "contentBase64": base64.StdEncoding.EncodeToString([]byte("not a font"))}}})
	if resp.StatusCode != 400 || !strings.Contains(string(data), "unrecognised font data") {
		t.Fatalf("bad font %d %s", resp.StatusCode, data)
	}
	resp, data = h.do("POST", "/api/v1/text", map[string]any{"html": "<p>x</p>", "fonts": []map[string]any{{"family": "X", "url": h.site + "/font.woff2", "weight": "heavy"}}})
	if resp.StatusCode != 400 || !strings.Contains(string(data), "weight") {
		t.Fatalf("bad weight %d %s", resp.StatusCode, data)
	}
}

func TestAPIScreencast(t *testing.T) {
	h := startAPI(t)
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	P := "/api/v1/sessions/" + sid + "/pages/" + pid

	// Repaints keep the compositor producing frames while a stream runs.
	stopPoking := make(chan struct{})
	pokeDone := make(chan struct{})
	poke := func() {
		defer close(pokeDone)
		client := &http.Client{Timeout: 5 * time.Second}
		for i := 0; ; i++ {
			select {
			case <-stopPoking:
				return
			case <-time.After(150 * time.Millisecond):
			}
			body, _ := json.Marshal(map[string]any{"expression": "document.body.style.background = ['red','green','blue','yellow','white'][" + strconv.Itoa(i%5) + "]; window.scrollBy(0, 50)"})
			req, _ := http.NewRequest("POST", h.base+P+"/evaluate", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			if resp, err := client.Do(req); err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}
	}
	go poke()
	defer func() { close(stopPoking); <-pokeDone }()
	req, _ := http.NewRequest("GET", h.base+P+"/screencast?maxFrames=3&maxWidth=320&durationMs=15000", nil)
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("sse status %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	frames := strings.Count(string(body), "event: frame\n")
	if frames != 3 || !strings.Contains(string(body), `"reason":"maxFrames"`) {
		t.Fatalf("expected 3 frames, got %d: %.300s", frames, body)
	}
	var first struct {
		Seq    int64  `json:"seq"`
		Data   string `json:"data"`
		Format string `json:"format"`
		Width  int    `json:"width"`
	}
	line := body[strings.Index(string(body), "data: ")+6:]
	if err := json.Unmarshal(line[:strings.IndexByte(string(line), '\n')], &first); err != nil || first.Seq == 0 || first.Data == "" || first.Format != "jpeg" || first.Width == 0 {
		t.Fatalf("frame payload: %+v %v", first, err)
	}
	if img, err := base64.StdEncoding.DecodeString(first.Data); err != nil || len(img) < 100 || img[0] != 0xFF || img[1] != 0xD8 {
		t.Fatalf("frame is not a jpeg: %v", err)
	}
	// MJPEG stream.
	req, _ = http.NewRequest("GET", h.base+P+"/screencast?mode=mjpeg&maxFrames=2&durationMs=15000", nil)
	resp, err = h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "multipart/x-mixed-replace") || strings.Count(string(body), "--surfmonkeyframe\r\nContent-Type: image/jpeg") != 2 {
		t.Fatalf("mjpeg: %s %d", resp.Header.Get("Content-Type"), len(body))
	}
	// After the stream ended a new one can start.
	req, _ = http.NewRequest("GET", h.base+P+"/screencast?maxFrames=1&durationMs=2000&format=png", nil)
	resp, err = h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("restart %d", resp.StatusCode)
	}
}
