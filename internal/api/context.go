package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/pdfx"
)

// Ctx carries request scoped state into handlers.
type Ctx struct {
	W         http.ResponseWriter
	R         *http.Request
	Server    *Server
	Start     time.Time
	RequestID string
	Key       string // credential presented, when any (never log it)
	Admin     bool
	Tenant    *config.TenantConfig // tenant owning the key, when configured
	Ident     *Identity            // who is calling, after authentication
	aud       *auditInfo           // facts collected for the audit log
	problem   string               // error code of the response, when any
	op        string
	timings   *timings                // Server-Timing phases
	live      bool                    // answers a request of the HTTP server, and not a batch item or a job that is recorded
	nav       *browser.NavigateResult // how the page of a one-shot request loaded, for the render cache
}

// callerID is the stable, non-secret id of the caller for limits and
// idempotency: the identity id, else the client address.
func (c *Ctx) callerID() string {
	if c.Ident != nil && c.Ident.ID != "" {
		return c.Ident.ID
	}
	return "ip:" + c.Server.clientIP(c.R)
}

// HandlerFunc is a route handler. Returned errors become problem responses.
type HandlerFunc func(c *Ctx) error

// Context returns the request context.
func (c *Ctx) Context() interface {
	Done() <-chan struct{}
	Err() error
	Deadline() (time.Time, bool)
	Value(key any) any
} {
	return c.R.Context()
}

// Param returns a path parameter.
func (c *Ctx) Param(name string) string { return c.R.PathValue(name) }

// Query returns a query parameter.
func (c *Ctx) Query(name string) string { return c.R.URL.Query().Get(name) }

// QueryInt returns an integer query parameter.
func (c *Ctx) QueryInt(name string, def int) (int, error) {
	v := c.Query(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, BadRequest("query parameter %q must be an integer", name)
	}
	return n, nil
}

// QueryInt64 returns an int64 query parameter.
func (c *Ctx) QueryInt64(name string, def int64) (int64, error) {
	v := c.Query(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, BadRequest("query parameter %q must be an integer", name)
	}
	return n, nil
}

// QueryBool returns a boolean query parameter.
func (c *Ctx) QueryBool(name string, def bool) (bool, error) {
	v := c.Query(name)
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, BadRequest("query parameter %q must be a boolean", name)
	}
	return b, nil
}

// Bind decodes the JSON body into dst. Unknown fields are rejected. An empty
// body is allowed when optional is true.
func (c *Ctx) Bind(dst any, optional bool) error {
	if c.R.Body == nil {
		if optional {
			return nil
		}
		return BadRequest("request body is required")
	}
	body, err := io.ReadAll(c.R.Body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		if optional {
			return nil
		}
		return BadRequest("request body is required")
	}
	if ct := c.R.Header.Get("Content-Type"); ct != "" {
		mt, _, _ := mime.ParseMediaType(ct)
		if mt != "" && mt != "application/json" && !strings.HasSuffix(mt, "+json") && mt != "text/plain" {
			return Errorf(http.StatusUnsupportedMediaType, "unsupported_media_type", "content type %s is not supported; send application/json", mt)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	if dec.More() {
		return BadRequest("request body contains trailing data")
	}
	return nil
}

// decodeError classifies an error from decoding a request body. Malformed JSON and values of the
// wrong type are reported by toProblem; whatever else the decoder refuses is the caller's input as
// well, such as a time that does not parse, so it is a 400 and not an internal error.
func decodeError(err error) error {
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &typeErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	msg := err.Error()
	if !strings.Contains(msg, "unknown field") {
		msg = "invalid request body: " + msg
	}
	return BadRequest("%s", msg)
}

// BindQuery decodes query parameters into dst (for GET conveniences).
func (c *Ctx) BindQuery(dst any) error {
	return decodeQuery(c.R.URL.Query(), dst)
}

// BindAny decodes the body for POST requests and the query for GET requests.
func (c *Ctx) BindAny(dst any, optional bool) error {
	if c.R.Method == http.MethodGet || c.R.Method == http.MethodHead {
		return c.BindQuery(dst)
	}
	return c.Bind(dst, optional)
}

// JSON writes a JSON response.
func (c *Ctx) JSON(status int, v any) error {
	h := c.W.Header()
	c.durationHeaders(h)
	if v != nil {
		if fields := c.Query("fields"); fields != "" {
			projected, err := projectFields(v, fields)
			if err != nil {
				return err
			}
			v = projected
		}
	}
	switch format := c.responseFormat(); format {
	case "cbor":
		h.Set("Content-Type", "application/cbor")
		h.Add("Vary", "Accept")
		c.W.WriteHeader(status)
		if v == nil {
			return nil
		}
		return encodeCBOR(c.W, v)
	case "msgpack":
		h.Set("Content-Type", "application/msgpack")
		h.Add("Vary", "Accept")
		c.W.WriteHeader(status)
		if v == nil {
			return nil
		}
		return encodeMsgpack(c.W, v)
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	c.W.WriteHeader(status)
	if v == nil {
		return nil
	}
	enc := json.NewEncoder(c.W)
	enc.SetEscapeHTML(false)
	if pretty, _ := strconv.ParseBool(c.Query("pretty")); pretty {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}

// responseFormat picks json, cbor or msgpack from the response query
// parameter or the Accept header.
func (c *Ctx) responseFormat() string {
	switch strings.ToLower(c.Query("response")) {
	case "cbor":
		return "cbor"
	case "msgpack", "messagepack":
		return "msgpack"
	}
	accept := strings.ToLower(c.R.Header.Get("Accept"))
	switch {
	case strings.Contains(accept, "application/cbor"):
		return "cbor"
	case strings.Contains(accept, "application/msgpack"), strings.Contains(accept, "application/x-msgpack"), strings.Contains(accept, "application/vnd.msgpack"):
		return "msgpack"
	}
	return "json"
}

// OK writes a 200 JSON response.
func (c *Ctx) OK(v any) error { return c.JSON(http.StatusOK, v) }

// Created writes a 201 JSON response.
func (c *Ctx) Created(v any) error { return c.JSON(http.StatusCreated, v) }

// NoContent writes a 204 response.
func (c *Ctx) NoContent() error {
	c.durationHeaders(c.W.Header())
	c.W.WriteHeader(http.StatusNoContent)
	return nil
}

// Deleted writes the standard deletion acknowledgement.
func (c *Ctx) Deleted(kind, id string) error {
	return c.OK(DeleteResult{Deleted: true, Kind: kind, ID: id})
}

// DeleteResult acknowledges a deletion.
type DeleteResult struct {
	Deleted bool   `json:"deleted" doc:"Always true."`
	Kind    string `json:"kind" doc:"Kind of resource deleted."`
	ID      string `json:"id,omitempty" doc:"Identifier of the deleted resource."`
}

// CountResult reports an affected count.
type CountResult struct {
	Count int `json:"count" doc:"Number of affected items."`
}

// OKResult is a generic acknowledgement.
type OKResult struct {
	OK bool `json:"ok" doc:"Always true."`
}

// CaptureEnvelope is the JSON form of a binary capture.
type CaptureEnvelope struct {
	Data        string                  `json:"data" doc:"Base64 encoded content."`
	ContentType string                  `json:"contentType" doc:"MIME type of the content." example:"image/png"`
	Extension   string                  `json:"extension" doc:"Suggested file extension." example:"png"`
	Width       int                     `json:"width,omitempty" doc:"Image width."`
	Height      int                     `json:"height,omitempty" doc:"Image height."`
	Size        int                     `json:"size" doc:"Size in bytes."`
	DurationMs  int64                   `json:"durationMs" doc:"Capture time."`
	URL         string                  `json:"url,omitempty" doc:"Page URL at capture time."`
	Title       string                  `json:"title,omitempty" doc:"Page title at capture time."`
	Pages       int                     `json:"pages,omitempty" doc:"Page count (PDFs printed with info=true)."`
	Info        *pdfx.Info              `json:"info,omitempty" doc:"PDF document information (info=true)."`
	Navigation  *browser.NavigateResult `json:"navigation,omitempty" doc:"Navigation details for one-shot requests."`
}

// envelope converts a capture into its JSON form.
func envelope(cap *browser.Capture, nav *browser.NavigateResult) *CaptureEnvelope {
	return &CaptureEnvelope{Data: base64.StdEncoding.EncodeToString(cap.Data), ContentType: cap.ContentType, Extension: cap.Extension, Width: cap.Width, Height: cap.Height, Size: cap.Size, DurationMs: cap.DurationMs, URL: cap.URL, Title: cap.Title, Pages: cap.Pages, Info: cap.Info, Navigation: nav}
}

// captureEncoding resolves how a capture is returned: the encoding that the request asked for in its body or in its
// query, JSON for a client that accepts nothing else, and the bytes themselves otherwise.
func (c *Ctx) captureEncoding(encoding, contentType string) string {
	enc := strings.ToLower(encoding)
	if enc != "" {
		return enc
	}
	if q := c.Query("encoding"); q != "" {
		return strings.ToLower(q)
	}
	if accept := c.R.Header.Get("Accept"); strings.Contains(accept, "application/json") && !strings.Contains(accept, "*/*") && !strings.Contains(accept, contentType) {
		return "json"
	}
	return "binary"
}

// captureHeaders sets the headers that describe a capture, whatever the encoding it goes out in.
func (c *Ctx) captureHeaders(h http.Header, cap *browser.Capture, nav *browser.NavigateResult) {
	c.durationHeaders(h)
	if cap.URL != "" {
		h.Set("X-Surfmonkey-Final-URL", sanitizeHeader(cap.URL))
	}
	if nav != nil && nav.Status != 0 {
		h.Set("X-Surfmonkey-Status", strconv.Itoa(nav.Status))
	}
	if cap.Width > 0 {
		h.Set("X-Surfmonkey-Width", strconv.Itoa(cap.Width))
		h.Set("X-Surfmonkey-Height", strconv.Itoa(cap.Height))
	}
	if cap.Pages > 0 {
		h.Set("X-Surfmonkey-Pages", strconv.Itoa(cap.Pages))
	}
}

// binaryHeaders sets the headers of a capture that goes out as the bytes it is.
func (c *Ctx) binaryHeaders(h http.Header, cap *browser.Capture, filename string) {
	h.Set("Content-Type", cap.ContentType)
	if filename == "" {
		filename = "capture"
	}
	disposition := "inline"
	if d, _ := strconv.ParseBool(c.Query("download")); d {
		disposition = "attachment"
	}
	h.Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s.%s"`, disposition, filename, cap.Extension))
}

// Capture writes binary output honouring the requested encoding and the
// Accept header.
func (c *Ctx) Capture(cap *browser.Capture, encoding string, nav *browser.NavigateResult, filename string) error {
	enc := c.captureEncoding(encoding, cap.ContentType)
	h := c.W.Header()
	c.captureHeaders(h, cap, nav)
	switch enc {
	case "json":
		return c.OK(envelope(cap, nav))
	case "base64":
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("X-Surfmonkey-Content-Type", cap.ContentType)
		c.W.WriteHeader(http.StatusOK)
		_, err := io.WriteString(c.W, base64.StdEncoding.EncodeToString(cap.Data))
		return err
	default:
		c.binaryHeaders(h, cap, filename)
		h.Set("Content-Length", strconv.Itoa(len(cap.Data)))
		c.W.WriteHeader(http.StatusOK)
		_, err := c.W.Write(cap.Data)
		return err
	}
}

// wantsBytes reports whether a capture of this type goes out as the bytes it is, which is what a document needs
// to be for it to be sent as the browser delivers it.
func (c *Ctx) wantsBytes(encoding, contentType string) bool {
	switch c.captureEncoding(encoding, contentType) {
	case "json", "base64":
		return false
	}
	return true
}

// abortedResponse is the error of a response that failed after it had started: there is no status left to send. The
// connection is cut, so that the client sees a transfer that did not finish and not a document that is short.
type abortedResponse struct {
	err     error
	written int64
}

func (e *abortedResponse) Error() string {
	return fmt.Sprintf("response aborted after %d bytes: %v", e.written, e.err)
}

func (e *abortedResponse) Unwrap() error { return e.err }

// deadlineWriter gives every write to a response its own deadline (server.streamWriteTimeout), so that a client
// that stops reading is dropped and does not hold the browser page the document is read from.
type deadlineWriter struct {
	w   http.ResponseWriter
	arm func(http.ResponseWriter)
}

func (d deadlineWriter) Write(b []byte) (int, error) {
	d.arm(d.w)
	return d.w.Write(b)
}

// documentStream is a document that is read as it is sent: a *browser.PDFStream.
type documentStream interface {
	// Whole returns the document when all of it has been read already.
	Whole() ([]byte, bool)
	// Copy writes the document to w as it reads it.
	Copy(ctx context.Context, w io.Writer) (int64, error)
}

// CaptureStream sends a document that the browser printed and that is read as it is sent; meta describes it (the
// Meta of a *browser.PDFStream). Most documents are small and arrive in the first piece; those go out as any other
// capture does, with their length. The others go out in the order they are read, without a length, and what the
// server holds of one is a piece of it and not the whole. The status of such a response is sent before the end of
// the document is known, so a failure from then on cuts the connection (see abortedResponse).
func (c *Ctx) CaptureStream(meta browser.Capture, st documentStream, nav *browser.NavigateResult, filename string) error {
	if whole, ok := st.Whole(); ok {
		meta.Data, meta.Size = whole, len(whole)
		return c.Capture(&meta, "binary", nav, filename)
	}
	h := c.W.Header()
	c.captureHeaders(h, &meta, nav)
	c.binaryHeaders(h, &meta, filename)
	c.W.WriteHeader(http.StatusOK)
	n, err := st.Copy(c.R.Context(), deadlineWriter{w: c.W, arm: c.Server.armWrite})
	if err != nil {
		return &abortedResponse{err: err, written: n}
	}
	return nil
}

func sanitizeHeader(v string) string {
	v = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, v)
	if len(v) > 2048 {
		v = v[:2048]
	}
	// Header values must be ASCII; percent-encode anything else.
	var b strings.Builder
	for _, r := range v {
		if r > 0x7e {
			b.WriteString(url.QueryEscape(string(r)))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Timeout derives the operation timeout from the request (ms) within limits.
func (c *Ctx) Timeout(requested browser.Millis) (time.Duration, error) {
	cfg := c.Server.cfg
	d := cfg.Server.RequestTimeout.Std()
	if requested > 0 {
		d = requested.Duration()
	}
	if max := c.Server.limits().MaxOperationTimeout.Std(); max > 0 && d > max {
		return 0, BadRequest("timeout exceeds the maximum of %d ms", max.Milliseconds())
	}
	return d, nil
}

// errIs reports whether err matches target.
func errIs(err, target error) bool { return errors.Is(err, target) }
