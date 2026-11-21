package api

import (
	"bytes"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Request sampling (logging.sampling): when a request turns out slow or
// fails with a 5xx, log what it asked for. The first maxBodyBytes of the
// body are kept while the request runs; secrets are redacted before the
// line is written, and the body is only ever logged at a sampled rate.

// bodySampler keeps the head of a request body as it is read.
type bodySampler struct {
	io.ReadCloser
	buf       bytes.Buffer
	limit     int
	truncated bool
	total     int64
}

func (b *bodySampler) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.total += int64(n)
		if room := b.limit - b.buf.Len(); room > 0 {
			if n > room {
				b.buf.Write(p[:room])
				b.truncated = true
			} else {
				b.buf.Write(p[:n])
			}
		} else {
			b.truncated = true
		}
	}
	return n, err
}

// sampleBody wraps the body when sampling is on and the method carries one.
func (s *Server) sampleBody(r *http.Request) *bodySampler {
	cfg := s.cfg.Logging.Sampling
	if !cfg.Enabled || r.Body == nil || r.Body == http.NoBody || r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil
	}
	limit := cfg.MaxBodyBytes
	if limit <= 0 {
		limit = 4096
	}
	bs := &bodySampler{ReadCloser: r.Body, limit: limit}
	r.Body = bs
	return bs
}

// maybeSample logs the request when it qualifies and the dice say so.
func (s *Server) maybeSample(r *http.Request, bs *bodySampler, status int, took time.Duration, reqID string) {
	cfg := s.cfg.Logging.Sampling
	if !cfg.Enabled {
		return
	}
	reason := ""
	switch {
	case status >= 500 && rand.Float64() < cfg.FailureRate: //nolint:gosec // sampling, not security
		reason = "failure"
	case cfg.SlowThreshold > 0 && took > cfg.SlowThreshold.Std() && rand.Float64() < cfg.SlowRate: //nolint:gosec // sampling, not security
		reason = "slow"
	}
	if reason == "" {
		return
	}
	s.mSamples.Inc(reason)
	attrs := []any{"reason", reason, "method", r.Method, "path", r.URL.Path, "operation", r.Pattern, "status", status, "durationMs", took.Milliseconds(), "requestId", reqID, "ip", s.clientIP(r)}
	if tid := traceIDOf(r); tid != "" {
		attrs = append(attrs, "traceId", tid)
	}
	if q := r.URL.RawQuery; q != "" {
		attrs = append(attrs, "query", redactQuery(q))
	}
	if bs != nil && bs.buf.Len() > 0 {
		attrs = append(attrs, "body", redactBody(bs.buf.Bytes()), "bodyBytes", bs.total, "bodyTruncated", bs.truncated)
	}
	s.log.Warn("request sample", attrs...)
}

// sensitiveKeys are JSON keys whose values are masked wherever they appear.
var sensitiveKeys = []string{"authorization", "proxy-authorization", "cookie", "set-cookie", "password", "secret", "token", "apikey", "api_key", "api-key", "x-api-key", "credentials", "callbacksecret", "callback_secret", "webhooksecret", "accesskey", "secretkey", "privatekey", "passphrase"}

func sensitiveKey(k string) bool {
	k = strings.ToLower(k)
	for _, s := range sensitiveKeys {
		if k == s || strings.HasSuffix(k, s) {
			return true
		}
	}
	return false
}

// redactBody returns a loggable rendering of a request body: JSON with
// secret-bearing values masked, URL userinfo removed and long strings
// shortened; anything else as truncated text.
func redactBody(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	var v any
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Unmarshal(trimmed, &v) == nil {
		out, err := json.Marshal(redactValue(v, ""))
		if err == nil {
			return string(out)
		}
	}
	// A body cut mid-way is no longer valid JSON; redact what we can see.
	s := string(raw)
	if !utf8.ValidString(s) {
		return "<binary>"
	}
	s = redactText(s)
	if len(s) > 4096 {
		s = s[:4096] + "…"
	}
	return s
}

func redactValue(v any, key string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if sensitiveKey(k) {
				out[k] = "***"
				continue
			}
			out[k] = redactValue(val, k)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = redactValue(val, key)
		}
		return out
	case string:
		if sensitiveKey(key) {
			return "***"
		}
		if strings.Contains(t, "://") && strings.Contains(t, "@") {
			if u, err := url.Parse(t); err == nil && u.User != nil {
				return u.Scheme + "://***:***@" + u.Host + u.RequestURI()
			}
		}
		if len(t) > 512 {
			return t[:512] + "…(" + itoa(len(t)) + " bytes)"
		}
		return t
	default:
		return v
	}
}

// redactText masks "key": "value" pairs for sensitive keys in text that is
// not parseable JSON.
func redactText(s string) string {
	lower := strings.ToLower(s)
	var b strings.Builder
	i := 0
	for i < len(s) {
		next := -1
		var matched string
		for _, k := range sensitiveKeys {
			if j := strings.Index(lower[i:], `"`+k+`"`); j >= 0 && (next < 0 || j < next) {
				next, matched = j, k
			}
		}
		if next < 0 {
			b.WriteString(s[i:])
			break
		}
		start := i + next
		keyEnd := start + len(matched) + 2
		b.WriteString(s[i:keyEnd])
		rest := s[keyEnd:]
		// Skip `: "` and the value up to the closing quote.
		colon := strings.Index(rest, `"`)
		if colon < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:colon+1])
		b.WriteString("***")
		close := strings.Index(rest[colon+1:], `"`)
		if close < 0 {
			break
		}
		i = keyEnd + colon + 1 + close
	}
	return b.String()
}

// redactQuery masks token-like query parameters.
func redactQuery(raw string) string {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return "<unparseable>"
	}
	for k := range q {
		if sensitiveKey(k) {
			q[k] = []string{"***"}
		}
	}
	return q.Encode()
}

func itoa(n int) string { return strconv.Itoa(n) }
