package api

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
)

// etagMaxBody bounds the response size for which an ETag is computed;
// larger bodies stream through untouched.
const etagMaxBody = 8 << 20

// etagWriter buffers a GET response, tags it with a weak ETag derived from
// the body, and answers If-None-Match with 304 when it matches.
type etagWriter struct {
	http.ResponseWriter
	req      *http.Request
	status   int
	buf      []byte
	passthru bool
}

func (w *etagWriter) WriteHeader(code int) {
	if w.passthru {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.status = code
	if code != http.StatusOK || !w.taggable() {
		w.passthru = true
		w.ResponseWriter.WriteHeader(code)
	}
}

// taggable reports whether the response type is worth tagging.
func (w *etagWriter) taggable() bool {
	h := w.Header()
	if h.Get("ETag") != "" || h.Get("Content-Encoding") != "" {
		return false
	}
	ct := strings.ToLower(h.Get("Content-Type"))
	return !strings.HasPrefix(ct, "text/event-stream") && !strings.HasPrefix(ct, "multipart/")
}

// passthrough stops buffering: the recorded status and any buffered bytes
// are sent and later writes go straight through.
func (w *etagWriter) passthrough() {
	if w.passthru {
		return
	}
	w.passthru = true
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	w.ResponseWriter.WriteHeader(status)
	if len(w.buf) > 0 {
		_, _ = w.ResponseWriter.Write(w.buf)
		w.buf = nil
	}
}

func (w *etagWriter) Write(b []byte) (int, error) {
	if w.passthru {
		return w.ResponseWriter.Write(b)
	}
	if w.status == 0 {
		w.status = http.StatusOK
		if !w.taggable() {
			w.passthrough()
			return w.ResponseWriter.Write(b)
		}
	}
	if len(w.buf)+len(b) > etagMaxBody {
		w.passthrough()
		return w.ResponseWriter.Write(b)
	}
	w.buf = append(w.buf, b...)
	return len(b), nil
}

// Flush switches to streaming mode.
func (w *etagWriter) Flush() {
	w.passthrough()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// finish sends the buffered body, or a 304 when the client already has it.
func (w *etagWriter) finish() {
	if w.passthru {
		return
	}
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if !w.taggable() {
		w.passthrough()
		return
	}
	h := w.Header()
	public := strings.HasPrefix(w.req.URL.Path, "/api/v1/reference/") || strings.HasPrefix(w.req.URL.Path, "/openapi.")
	if h.Get("Cache-Control") == "no-store" && !public {
		// security.secureHeaders asked for no caching at all.
		w.passthrough()
		return
	}
	sum := sha256.Sum256(w.buf)
	tag := `W/"` + hex.EncodeToString(sum[:16]) + `"`
	h.Set("ETag", tag)
	switch {
	case public:
		if cc := h.Get("Cache-Control"); cc == "" || cc == "no-store" {
			h.Set("Cache-Control", "public, max-age=3600")
		}
	case h.Get("Cache-Control") == "":
		h.Set("Cache-Control", "private, no-cache")
	}
	if etagMatches(w.req.Header.Get("If-None-Match"), tag) {
		h.Del("Content-Length")
		h.Del("Content-Type")
		w.passthru = true
		w.ResponseWriter.WriteHeader(http.StatusNotModified)
		return
	}
	w.passthru = true
	w.ResponseWriter.WriteHeader(w.status)
	if len(w.buf) > 0 {
		_, _ = w.ResponseWriter.Write(w.buf)
	}
}

// etagMatches compares If-None-Match against a tag, ignoring weakness.
func etagMatches(header, tag string) bool {
	if header == "" {
		return false
	}
	if strings.TrimSpace(header) == "*" {
		return true
	}
	norm := func(s string) string { return strings.TrimPrefix(strings.TrimSpace(s), "W/") }
	want := norm(tag)
	for _, part := range strings.Split(header, ",") {
		if norm(part) == want {
			return true
		}
	}
	return false
}

func (w *etagWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijacking not supported")
}

func (w *etagWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// conditional adds ETag / If-None-Match handling to GET responses.
func (s *Server) conditional(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		ew := &etagWriter{ResponseWriter: w, req: r}
		next.ServeHTTP(ew, r)
		ew.finish()
	})
}
