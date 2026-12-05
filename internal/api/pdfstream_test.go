package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/pdfx"
)

// noiseSite serves a page of n pictures of random pixels, which a document holds as they are: the document of one
// page of n of them is about n × 1.5 MB.
func noiseSite(t testing.TB, n int) *httptest.Server {
	t.Helper()
	rnd := rand.New(rand.NewSource(7))
	img := image.NewNRGBA(image.Rect(0, 0, 1000, 520))
	for i := range img.Pix {
		img.Pix[i] = uint8(rnd.Intn(256))
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var enc bytes.Buffer
	if err := png.Encode(&enc, img); err != nil {
		t.Fatal(err)
	}
	pic := enc.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/pic/") {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pic)
			return
		}
		var page strings.Builder
		page.WriteString(`<!doctype html><html><head><title>Pictures</title></head><body style="margin:0">`)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&page, `<img src="/pic/%d.png" style="width:100%%;display:block">`, i)
		}
		page.WriteString(`</body></html>`)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(page.String()))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fetch makes a request and reads the response to its end. A response that is cut off is an error of the read, and
// the status and the headers that came before it are still returned.
func (h *apiHarness) fetch(method, path string, body any) (*http.Response, []byte, error) {
	h.t.Helper()
	var rd io.Reader
	if s, ok := body.(string); ok {
		rd = strings.NewReader(s)
	} else if body != nil {
		rd = strings.NewReader(mustJSON(body))
	}
	req, err := http.NewRequest(method, h.base+path, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return resp, data, err
}

func problemOf(t testing.TB, data []byte) Problem {
	t.Helper()
	var p Problem
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("not a problem document: %v: %.200s", err, data)
	}
	return p
}

func isChunked(resp *http.Response) bool {
	return resp.ContentLength == -1 && len(resp.TransferEncoding) == 1 && resp.TransferEncoding[0] == "chunked"
}

// A document of several megabytes is sent as the browser delivers it: in pieces, with no length, and it is the
// whole document.
func TestIntegrationLargePDFIsStreamed(t *testing.T) {
	h := startAPI(t)
	site := noiseSite(t, 8)
	for _, tc := range []struct {
		name, method, path string
		body               any
	}{
		{"post", "POST", "/api/v1/pdf", map[string]any{"url": site.URL + "/", "format": "A4"}},
		// A GET response is read through the writer that tags it with an ETag, which holds what it can of it.
		{"get", "GET", "/api/v1/pdf?url=" + site.URL + "/", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, doc, err := h.fetch(tc.method, tc.path, tc.body)
			if err != nil {
				t.Fatalf("read of the response: %v", err)
			}
			if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/pdf" {
				t.Fatalf("status %d, type %q: %.200s", resp.StatusCode, resp.Header.Get("Content-Type"), doc)
			}
			if len(doc) < 8<<20 {
				t.Fatalf("the document is %d bytes, and the test needs one larger than what the ETag writer holds", len(doc))
			}
			if !isChunked(resp) {
				t.Errorf("a document of %d bytes was sent with a length of %d and encodings %v; it is read as it is sent", len(doc), resp.ContentLength, resp.TransferEncoding)
			}
			if !bytes.HasPrefix(doc, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimRight(doc, "\r\n"), []byte("%%EOF")) {
				t.Errorf("the document starts %q and ends %q", doc[:8], doc[len(doc)-8:])
			}
			info, err := pdfx.Describe(context.Background(), doc)
			if err != nil || info.Pages < 2 {
				t.Errorf("the document is not a document: %+v, %v", info, err)
			}
			if got := resp.Header.Get("Content-Disposition"); got != `inline; filename="document-127.0.0.1.pdf"` {
				t.Errorf("Content-Disposition %q", got)
			}
			if resp.Header.Get("X-Surfmonkey-Final-URL") != site.URL+"/" || resp.Header.Get("X-Surfmonkey-Status") != "200" {
				t.Errorf("the headers that describe the capture are missing: %v", resp.Header)
			}
		})
	}
}

// A document of a few kilobytes is sent as it always was, with its length.
func TestIntegrationSmallPDFKeepsItsLength(t *testing.T) {
	h := startAPI(t)
	for _, tc := range []struct {
		name, path, disposition string
		body                    any
	}{
		{"url", "/api/v1/pdf", "inline", map[string]any{"url": h.site}},
		{"html", "/api/v1/pdf?download=true", "attachment", map[string]any{"html": "<p>hello</p>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, doc, err := h.fetch("POST", tc.path, tc.body)
			if err != nil || resp.StatusCode != 200 || !bytes.HasPrefix(doc, []byte("%PDF-")) {
				t.Fatalf("status %v, %d bytes, %v", resp, len(doc), err)
			}
			if resp.ContentLength != int64(len(doc)) || isChunked(resp) {
				t.Errorf("a document of %d bytes has a length of %d and encodings %v", len(doc), resp.ContentLength, resp.TransferEncoding)
			}
			if got := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(got, tc.disposition+`; filename="document-`) || !strings.HasSuffix(got, `.pdf"`) {
				t.Errorf("Content-Disposition %q", got)
			}
		})
	}
}

// A document that has to be held in memory is bounded by limits.maxResponseBodyBytes, and the error says what
// to do. A document that is sent as it is read is not bounded by it, and neither is anything that comes out small.
func TestIntegrationPDFHeldInMemoryIsBounded(t *testing.T) {
	const limit = 1 << 20
	h := startAPIWith(t, func(c *config.Config) { c.Limits.MaxResponseBodyBytes = limit })
	site := noiseSite(t, 4)
	url := site.URL + "/"

	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"base64", map[string]any{"url": url, "encoding": "base64"}},
		{"json", map[string]any{"url": url, "encoding": "json"}},
		{"metadata", map[string]any{"url": url, "metadata": map[string]any{"title": "t"}}},
		{"info", map[string]any{"url": url, "info": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, data, err := h.fetch("POST", "/api/v1/pdf", tc.body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusRequestEntityTooLarge || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/problem+json") {
				t.Fatalf("status %d, type %q: %.300s", resp.StatusCode, resp.Header.Get("Content-Type"), data)
			}
			p := problemOf(t, data)
			if p.Code != browser.CodeCaptureTooLarge || !strings.Contains(p.Detail, "limits.maxResponseBodyBytes") || !strings.Contains(p.Detail, "binary output") {
				t.Errorf("problem %+v", p)
			}
			if d, _ := p.Details.(map[string]any); d["limit"] != float64(limit) || d["limitName"] != "limits.maxResponseBodyBytes" {
				t.Errorf("details %v", p.Details)
			}
			if !strings.HasSuffix(p.Runbook, "/configuration/limits/#large-documents") {
				t.Errorf("runbook %q", p.Runbook)
			}
		})
	}

	// The same document as the bytes it is: sent as it is read, and larger than the limit.
	resp, doc, err := h.fetch("POST", "/api/v1/pdf", map[string]any{"url": url})
	if err != nil || resp.StatusCode != 200 || len(doc) <= limit || !isChunked(resp) {
		t.Fatalf("the document as bytes: status %v, %d bytes, %v", resp, len(doc), err)
	}

	// What is small is under the limit, whatever is asked of it.
	for _, body := range []map[string]any{
		{"html": "<p>hello</p>", "encoding": "base64"},
		{"html": "<p>hello</p>", "encoding": "json", "info": true, "metadata": map[string]any{"title": "t"}},
	} {
		if resp, data, err := h.fetch("POST", "/api/v1/pdf", body); err != nil || resp.StatusCode != 200 {
			t.Errorf("%v: status %v, %.200s, %v", body, resp, data, err)
		}
	}

	// A batch holds the documents of its operations, so its documents are held to the limit.
	out := h.json("POST", "/api/v1/batch", map[string]any{"operations": []map[string]any{
		{"id": "big", "type": "pdf", "request": map[string]any{"url": url}},
		{"id": "small", "type": "pdf", "request": map[string]any{"html": "<p>hello</p>"}},
	}}, 200)
	results, _ := out["results"].([]any)
	if len(results) != 2 {
		t.Fatalf("batch %v", out)
	}
	for _, r := range results {
		r := r.(map[string]any)
		switch r["id"] {
		case "big":
			if e, _ := r["error"].(map[string]any); r["ok"] != false || e == nil || e["code"] != browser.CodeCaptureTooLarge || r["status"] != float64(413) {
				t.Errorf("the large document in a batch: %v", r)
			}
		case "small":
			if r["ok"] != true || r["status"] != float64(200) {
				t.Errorf("the small document in a batch: %v", r)
			}
		}
	}
}

// The documents of a merge are held together until they are merged, and it is that sum that the limit bounds.
func TestIntegrationPDFMergeIsBounded(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Limits.MaxResponseBodyBytes = 2 << 20 })
	url := noiseSite(t, 1).URL + "/" // a document of about 1.5 MB
	resp, data, err := h.fetch("POST", "/api/v1/pdf/merge", map[string]any{"documents": []map[string]any{{"url": url}}})
	if err != nil || resp.StatusCode != 200 || !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatalf("one document under the limit: status %v, %.200s, %v", resp, data, err)
	}
	resp, data, err = h.fetch("POST", "/api/v1/pdf/merge", map[string]any{"documents": []map[string]any{{"url": url}, {"url": url}}})
	if err != nil || resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("two documents that are larger together than the limit: status %v, %.200s, %v", resp, data, err)
	}
	p := problemOf(t, data)
	if d, _ := p.Details.(map[string]any); p.Code != browser.CodeCaptureTooLarge || !strings.Contains(p.Detail, "together") || d["limit"] != float64(2<<20) || d["document"] != float64(1) {
		t.Errorf("problem %+v", p)
	}
}

// The PDF of a page of a session is sent the same way, and takes the same options to be held.
func TestIntegrationPagePDFIsStreamed(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Limits.MaxResponseBodyBytes = 1 << 20 })
	site := noiseSite(t, 4)
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": site.URL + "/"}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	base := "/api/v1/sessions/" + sid + "/pages/" + pid

	resp, doc, err := h.fetch("POST", base+"/pdf", map[string]any{})
	if err != nil || resp.StatusCode != 200 || len(doc) <= 1<<20 || !isChunked(resp) || !bytes.HasPrefix(doc, []byte("%PDF-")) {
		t.Fatalf("the document of the page: status %v, %d bytes, %v", resp, len(doc), err)
	}
	if info, err := pdfx.Describe(context.Background(), doc); err != nil || info.Pages < 2 {
		t.Errorf("the document is not a document: %+v, %v", info, err)
	}
	resp, data, err := h.fetch("POST", base+"/pdf", map[string]any{"encoding": "base64"})
	if err != nil || resp.StatusCode != http.StatusRequestEntityTooLarge || problemOf(t, data).Code != browser.CodeCaptureTooLarge {
		t.Errorf("the document of the page as base64: status %v, %.300s, %v", resp, data, err)
	}
	// The page is as it was: the stream of the browser was released and the page answers.
	h.json("POST", base+"/evaluate", map[string]any{"expression": "document.title"}, 200)
}

// A job holds its result in memory, whatever the size of the document, and is not refused for it.
func TestIntegrationJobPDFOfALargeDocument(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Limits.MaxResponseBodyBytes = 1 << 20 })
	site := noiseSite(t, 4)
	job := h.json("POST", "/api/v1/jobs", map[string]any{"type": "pdf", "request": map[string]any{"url": site.URL + "/"}}, 202)
	id := job["id"].(string)
	var done map[string]any
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if done = h.json("GET", "/api/v1/jobs/"+id, nil, 200); done["status"] == "succeeded" || done["status"] == "failed" {
			break
		}
	}
	if done["status"] != "succeeded" {
		t.Fatalf("job: %v", done)
	}
	resp, doc, err := h.fetch("GET", "/api/v1/jobs/"+id+"/result", nil)
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/pdf" || len(doc) <= 1<<20 {
		t.Fatalf("result: status %v, %d bytes, %v", resp, len(doc), err)
	}
	if info, err := pdfx.Describe(context.Background(), doc); err != nil || info.Pages < 2 {
		t.Errorf("the result is not a document: %+v, %v", info, err)
	}
}

// failingDocument is a document that goes wrong after it has started to be sent.
type failingDocument struct {
	pieces, size int
	err          error
}

func (failingDocument) Whole() ([]byte, bool) { return nil, false }

func (f failingDocument) Copy(ctx context.Context, w io.Writer) (int64, error) {
	var n int64
	piece := bytes.Repeat([]byte("x"), f.size)
	for i := 0; i < f.pieces; i++ {
		m, err := w.Write(piece)
		n += int64(m)
		if err != nil {
			return n, err
		}
	}
	return n, f.err
}

// cutRoute registers a route that sends a document of the kind that fails. It is run by the same chain as the
// routes of the server: the middleware that compresses, the one that tags the response, the one that logs it.
func cutRoute(h *apiHarness, method, name string, doc documentStream) {
	h.srv.router.mux.Handle(method+" /test/"+name, h.srv.routeHandler(func(c *Ctx) error {
		return c.CaptureStream(browser.Capture{ContentType: "application/pdf", Extension: "pdf"}, doc, nil, "document")
	}, openapi.Op{ID: name, NoAuth: true}))
}

// A response that fails after it has started is cut off: the client sees a transfer that did not finish, and not a
// document that is short and looks complete.
func TestResponseThatFailsAfterItStartedIsCutOff(t *testing.T) {
	h := startAPIWith(t, nil)
	cause := errors.New("the browser went away")
	cutRoute(h, "POST", "cutPost", failingDocument{pieces: 40, size: 64 << 10, err: cause})
	cutRoute(h, "GET", "cutGet", failingDocument{pieces: 400, size: 64 << 10, err: cause})
	cutRoute(h, "GET", "cutGetSmall", failingDocument{pieces: 20, size: 64 << 10, err: cause})
	cutRoute(h, "POST", "whole", failingDocument{pieces: 40, size: 64 << 10})

	// The document that is read to its end is a complete response, to show that the routes work.
	resp, data, err := h.fetch("POST", "/test/whole", nil)
	if err != nil || resp.StatusCode != 200 || len(data) != 40*64<<10 || !isChunked(resp) {
		t.Fatalf("a document that does not fail: status %v, %d bytes, %v", resp, len(data), err)
	}

	for _, tc := range []struct{ name, method, path string }{
		{"post", "POST", "/test/cutPost"},
		// The GET goes through the writer that tags the response with an ETag: it holds what it is sent up to a
		// limit, and what it holds is not sent when the response is cut, so that it never looks complete.
		{"get", "GET", "/test/cutGet"},
		// A response that is small enough to be held entirely by that writer was not started at all when it failed:
		// there is no response, and that is no document either.
		{"get held by the tagging writer", "GET", "/test/cutGetSmall"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, data, err := h.fetch(tc.method, tc.path, nil)
			if err == nil {
				t.Fatalf("the response was read to its end without an error: status %d, %d bytes", resp.StatusCode, len(data))
			}
			if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) && !strings.Contains(err.Error(), "reset") {
				t.Errorf("error %v", err)
			}
			if resp != nil && resp.StatusCode != 200 {
				t.Errorf("status %d", resp.StatusCode)
			}
			if resp == nil && !strings.Contains(tc.name, "held") {
				t.Errorf("no response arrived, and the status of this one was sent before it failed")
			}
		})
	}

	// It is counted, so that an operator can see it, and by the operation that sent it.
	_, metrics := h.do("GET", "/metrics", nil)
	for _, want := range []string{
		`surfmonkey_responses_aborted_total{operation="cutPost"} 1`,
		`surfmonkey_responses_aborted_total{operation="cutGet"} 1`,
		`surfmonkey_responses_aborted_total{operation="cutGetSmall"} 1`,
	} {
		if !strings.Contains(string(metrics), want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	if strings.Contains(string(metrics), `surfmonkey_responses_aborted_total{operation="whole"}`) {
		t.Error("a response that was complete is counted as cut off")
	}
	// And the server goes on.
	if resp, _ := h.do("GET", "/health", nil); resp.StatusCode != 200 {
		t.Errorf("health after the cut responses: %d", resp.StatusCode)
	}
}

// Outside the HTTP server (in a job, a batch, a tool of the MCP server) a response that failed has no connection to
// cut: the caller gets the error, which says what went wrong.
func TestResponseThatFailsAfterItStartedOutsideTheServer(t *testing.T) {
	h := startAPIWith(t, nil)
	cause := browser.NewError(browser.CodeProtocol, "the stream is gone")
	rec := newRecorder()
	req := httptest.NewRequest("POST", "/api/v1/pdf", nil)
	c := &Ctx{W: rec, R: req, Server: h.srv, Start: time.Now(), op: "job.pdf", timings: &timings{}}
	err := c.CaptureStream(browser.Capture{ContentType: "application/pdf", Extension: "pdf"}, failingDocument{pieces: 2, size: 1000, err: cause}, nil, "document")
	var aborted *abortedResponse
	if !errors.As(err, &aborted) || aborted.written != 2000 || !errors.Is(err, cause) {
		t.Fatalf("error %v", err)
	}
	if p := toProblem(err, "/api/v1/jobs/x", "x"); p.Code != browser.CodeProtocol || p.Status != http.StatusInternalServerError {
		t.Errorf("the problem of the error: %+v", p)
	}
	// Rendered by the server, it is counted and logged and does not panic, because the caller is not a request.
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("a response that is not of the HTTP server panicked: %v", r)
			}
		}()
		h.srv.writeError(c, err)
	}()
	if c.problem != "response_aborted" {
		t.Errorf("problem %q", c.problem)
	}
	if rec.body.Len() != 2000 {
		t.Errorf("what was written is %d bytes, and nothing is appended to it", rec.body.Len())
	}
}

// A document that is whole in its first piece does not get a second read of it.
func TestCaptureStreamOfAWholeDocument(t *testing.T) {
	h := startAPIWith(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/pdf", nil)
	c := &Ctx{W: rec, R: req, Server: h.srv, Start: time.Now(), op: "pdf", timings: &timings{}}
	doc := wholeDocument{data: "%PDF-1.4 a small document"}
	if err := c.CaptureStream(browser.Capture{ContentType: "application/pdf", Extension: "pdf", URL: "http://example.test/"}, &doc, nil, "report"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || rec.Body.String() != "%PDF-1.4 a small document" || rec.Header().Get("Content-Length") != "25" || rec.Header().Get("Content-Disposition") != `inline; filename="report.pdf"` || rec.Header().Get("X-Surfmonkey-Final-URL") != "http://example.test/" {
		t.Errorf("response %d %v %q", rec.Code, rec.Header(), rec.Body.String())
	}
	if doc.copied {
		t.Error("a document that was whole was copied")
	}
}

type wholeDocument struct {
	data   string
	copied bool
}

func (d *wholeDocument) Whole() ([]byte, bool) { return []byte(d.data), true }

func (d *wholeDocument) Copy(context.Context, io.Writer) (int64, error) {
	d.copied = true
	return 0, errors.New("a whole document is not copied")
}
