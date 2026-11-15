package api

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
)

// compressibleTypes lists media types worth compressing.
var compressibleTypes = []string{
	"application/json", "application/problem+json", "application/yaml", "application/xml", "application/javascript",
	"application/x-ndjson", "application/ld+json", "application/manifest+json", "application/schema+json",
	"text/", "image/svg+xml",
}

func compressible(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	if ct == "" || ct == "text/event-stream" {
		return false
	}
	for _, t := range compressibleTypes {
		if strings.HasPrefix(ct, t) {
			return true
		}
	}
	return false
}

// negotiateEncoding picks br or gzip from Accept-Encoding, or "" when the
// client does not accept either (q=0 is honoured).
func negotiateEncoding(accept string) string {
	best, bestQ := "", -1.0
	for _, part := range strings.Split(accept, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		name := strings.ToLower(strings.TrimSpace(fields[0]))
		q := 1.0
		for _, f := range fields[1:] {
			f = strings.TrimSpace(f)
			if strings.HasPrefix(f, "q=") {
				if v, err := strconv.ParseFloat(strings.TrimPrefix(f, "q="), 64); err == nil {
					q = v
				}
			}
		}
		if q <= 0 {
			continue
		}
		switch name {
		case "br":
			// Prefer brotli at equal quality.
			if q > bestQ || (q == bestQ && best == "gzip") {
				best, bestQ = "br", q
			}
		case "gzip", "x-gzip":
			if q > bestQ {
				best, bestQ = "gzip", q
			}
		case "*":
			if best == "" {
				best, bestQ = "gzip", q
			}
		}
	}
	return best
}

var gzipPools sync.Map // level -> *sync.Pool

func gzipWriter(level int, w io.Writer) *gzip.Writer {
	p, _ := gzipPools.LoadOrStore(level, &sync.Pool{New: func() any {
		gw, _ := gzip.NewWriterLevel(io.Discard, level)
		return gw
	}})
	gw := p.(*sync.Pool).Get().(*gzip.Writer)
	gw.Reset(w)
	return gw
}

func releaseGzip(level int, gw *gzip.Writer) {
	if p, ok := gzipPools.Load(level); ok {
		p.(*sync.Pool).Put(gw)
	}
}

// compressWriter buffers the start of a response until it knows whether the
// body is worth compressing, then streams through gzip or brotli.
type compressWriter struct {
	http.ResponseWriter
	encoding string
	level    int
	minBytes int

	status   int
	decided  bool
	compress bool
	buf      []byte
	enc      io.WriteCloser
	gz       *gzip.Writer
	closed   bool
}

func (w *compressWriter) WriteHeader(code int) {
	if w.decided {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.status = code
}

// decide settles whether the body is compressed. final is set when the
// response is complete (so a short body stays plain); streaming is set when
// the handler flushes before the threshold is reached.
func (w *compressWriter) decide(final, streaming bool) {
	if w.decided {
		return
	}
	h := w.Header()
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	w.compress = status != http.StatusNoContent && status != http.StatusNotModified && status >= 200 &&
		h.Get("Content-Encoding") == "" && compressible(h.Get("Content-Type"))
	if w.compress {
		if cl := h.Get("Content-Length"); cl != "" {
			if n, err := strconv.Atoi(cl); err == nil && n < w.minBytes {
				w.compress = false
			}
		} else if len(w.buf) < w.minBytes {
			if !final && !streaming {
				// Not enough data yet to know whether compression pays off.
				return
			}
			if final {
				w.compress = false
			}
		}
	}
	w.decided = true
	if w.compress {
		h.Del("Content-Length")
		h.Set("Content-Encoding", w.encoding)
		h.Add("Vary", "Accept-Encoding")
		switch w.encoding {
		case "br":
			level := w.level
			if level < 0 {
				level = 0
			}
			if level > 11 {
				level = 11
			}
			w.enc = brotli.NewWriterLevel(w.ResponseWriter, level)
		default:
			level := w.level
			if level < gzip.BestSpeed || level > gzip.BestCompression {
				level = gzip.DefaultCompression
			}
			w.gz = gzipWriter(level, w.ResponseWriter)
			w.enc = w.gz
		}
	}
	w.ResponseWriter.WriteHeader(status)
	if len(w.buf) > 0 {
		if w.compress {
			_, _ = w.enc.Write(w.buf)
		} else {
			_, _ = w.ResponseWriter.Write(w.buf)
		}
		w.buf = nil
	}
}

func (w *compressWriter) Write(b []byte) (int, error) {
	if !w.decided {
		w.buf = append(w.buf, b...)
		w.decide(false, false)
		return len(b), nil
	}
	if w.compress {
		return w.enc.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

// Flush forces a decision (streaming responses are sent as they are) and
// flushes the encoder.
func (w *compressWriter) Flush() {
	w.decide(false, true)
	if w.compress {
		if w.gz != nil {
			_ = w.gz.Flush()
		} else if f, ok := w.enc.(interface{ Flush() error }); ok {
			_ = f.Flush()
		}
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Close finishes the response.
func (w *compressWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	w.decide(true, false)
	if w.compress && w.enc != nil {
		err := w.enc.Close()
		if w.gz != nil {
			releaseGzip(w.levelOrDefault(), w.gz)
		}
		return err
	}
	return nil
}

func (w *compressWriter) levelOrDefault() int {
	if w.level < gzip.BestSpeed || w.level > gzip.BestCompression {
		return gzip.DefaultCompression
	}
	return w.level
}

func (w *compressWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijacking not supported")
}

func (w *compressWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// compression wraps a handler with negotiated response compression.
func (s *Server) compression(next http.Handler) http.Handler {
	cfg := s.cfg.Server.Compression
	if !cfg.Enabled {
		return next
	}
	minBytes := cfg.MinBytes
	if minBytes <= 0 {
		minBytes = 1024
	}
	level := cfg.Level
	if level <= 0 {
		level = 5
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r)
			return
		}
		enc := negotiateEncoding(r.Header.Get("Accept-Encoding"))
		if enc == "" {
			next.ServeHTTP(w, r)
			return
		}
		brLevel := level
		if enc == "br" {
			// Map 1-9 onto brotli's 0-11 while keeping the fast end fast.
			brLevel = level + 1
		}
		cw := &compressWriter{ResponseWriter: w, encoding: enc, level: brLevel, minBytes: minBytes}
		if enc == "gzip" {
			cw.level = level
		}
		defer func() { _ = cw.Close() }()
		next.ServeHTTP(cw, r)
	})
}
