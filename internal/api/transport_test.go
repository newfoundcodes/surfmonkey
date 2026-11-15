package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
)

func TestAPICompressionAndConditional(t *testing.T) {
	h := startAPI(t)
	get := func(path string, hdr map[string]string) (*http.Response, []byte) {
		req, _ := http.NewRequest("GET", h.base+path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := h.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, data
	}
	// Plain request: no encoding, weak ETag, public caching for reference docs.
	resp, plain := get("/openapi.json", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Encoding") != "" || !bytes.HasPrefix(plain, []byte("{")) {
		t.Fatalf("plain: %d %q", resp.StatusCode, resp.Header.Get("Content-Encoding"))
	}
	etag := resp.Header.Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) || !strings.HasPrefix(resp.Header.Get("Cache-Control"), "public") {
		t.Fatalf("etag %q cache %q", etag, resp.Header.Get("Cache-Control"))
	}
	// Conditional request.
	resp, body := get("/openapi.json", map[string]string{"If-None-Match": etag})
	if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Fatalf("conditional: %d %d bytes", resp.StatusCode, len(body))
	}
	resp, _ = get("/openapi.json", map[string]string{"If-None-Match": `"nope"`})
	if resp.StatusCode != 200 {
		t.Fatalf("mismatch: %d", resp.StatusCode)
	}
	// gzip.
	resp, gz := get("/openapi.json", map[string]string{"Accept-Encoding": "gzip"})
	if resp.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(resp.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatalf("gzip headers: %v", resp.Header)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	inflated, _ := io.ReadAll(zr)
	if !bytes.Equal(inflated, plain) {
		t.Fatalf("gzip body differs (%d vs %d)", len(inflated), len(plain))
	}
	if len(gz) >= len(plain) {
		t.Fatalf("gzip did not shrink: %d >= %d", len(gz), len(plain))
	}
	// brotli preferred when offered.
	resp, br := get("/openapi.json", map[string]string{"Accept-Encoding": "gzip, br"})
	if resp.Header.Get("Content-Encoding") != "br" {
		t.Fatalf("expected br, got %q", resp.Header.Get("Content-Encoding"))
	}
	unbr, _ := io.ReadAll(brotli.NewReader(bytes.NewReader(br)))
	if !bytes.Equal(unbr, plain) {
		t.Fatal("brotli body differs")
	}
	// Small bodies stay uncompressed; q=0 disables.
	resp, _ = get("/api/v1/reference/paper-formats", map[string]string{"Accept-Encoding": "gzip"})
	if resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("small body compressed: %v", resp.Header)
	}
	resp, _ = get("/openapi.json", map[string]string{"Accept-Encoding": "gzip;q=0, br;q=0"})
	if resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("q=0 ignored: %v", resp.Header)
	}
	// Binary captures are left alone but still get an ETag on GET.
	resp, png := get("/api/v1/screenshot?url="+h.site+"/&format=png", map[string]string{"Accept-Encoding": "gzip, br"})
	if resp.StatusCode != 200 || resp.Header.Get("Content-Encoding") != "" || !bytes.HasPrefix(png, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("png: %d %q", resp.StatusCode, resp.Header.Get("Content-Encoding"))
	}
	// security.secureHeaders sets no-store, which disables tagging outside the
	// public reference endpoints.
	if cc := resp.Header.Get("Cache-Control"); cc == "no-store" && resp.Header.Get("ETag") != "" {
		t.Fatalf("no-store response tagged: %v", resp.Header)
	}
	resp, _ = get("/api/v1/reference/paper-formats", nil)
	if resp.Header.Get("ETag") == "" || !strings.HasPrefix(resp.Header.Get("Cache-Control"), "public") {
		t.Fatalf("reference endpoint headers: %v", resp.Header)
	}
	// Streams are passed through untouched.
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	req, _ := http.NewRequest("GET", h.base+"/api/v1/sessions/"+sid+"/pages/"+pid+"/screencast?maxFrames=1&durationMs=3000", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	sresp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, sresp.Body)
	sresp.Body.Close()
	if sresp.Header.Get("Content-Encoding") != "" || !strings.HasPrefix(sresp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream headers: %v", sresp.Header)
	}
}

func TestAPIIdempotency(t *testing.T) {
	h := startAPI(t)
	post := func(path, key string, body string) (*http.Response, []byte) {
		req, _ := http.NewRequest("POST", h.base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		resp, err := h.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, data
	}
	resp, first := post("/api/v1/sessions", "key-1", `{"name":"idem"}`)
	if resp.StatusCode != 201 || resp.Header.Get("Idempotency-Replayed") != "" || resp.Header.Get("Idempotency-Key") != "key-1" {
		t.Fatalf("first: %d %v", resp.StatusCode, resp.Header)
	}
	resp, replay := post("/api/v1/sessions", "key-1", `{"name":"idem"}`)
	if resp.StatusCode != 201 || resp.Header.Get("Idempotency-Replayed") != "true" || !bytes.Equal(first, replay) {
		t.Fatalf("replay: %d %q\n%s\n%s", resp.StatusCode, resp.Header.Get("Idempotency-Replayed"), first, replay)
	}
	if resp.Header.Get("Content-Type") == "" || resp.Header.Get("Location") == "" {
		t.Fatalf("replay headers: %v", resp.Header)
	}
	// Only one session was created.
	list := h.json("GET", "/api/v1/sessions", nil, 200)
	if list["count"] != float64(1) {
		t.Fatalf("sessions: %v", list["count"])
	}
	// Different body with the same key is rejected.
	resp, data := post("/api/v1/sessions", "key-1", `{"name":"other"}`)
	if resp.StatusCode != 422 || !strings.Contains(string(data), "idempotency_key_reused") {
		t.Fatalf("reuse: %d %s", resp.StatusCode, data)
	}
	// Errors are replayed as well (4xx).
	resp, _ = post("/api/v1/jobs", "key-2", `{"type":"nope","request":{}}`)
	if resp.StatusCode != 400 {
		t.Fatalf("bad job: %d", resp.StatusCode)
	}
	resp, _ = post("/api/v1/jobs", "key-2", `{"type":"nope","request":{}}`)
	if resp.StatusCode != 400 || resp.Header.Get("Idempotency-Replayed") != "true" {
		t.Fatalf("error replay: %d %v", resp.StatusCode, resp.Header)
	}
	// Keys are scoped per client, not per endpoint: reusing one elsewhere fails.
	resp, _ = post("/api/v1/batch", "key-1", `{"operations":[{"id":"a","type":"metadata","request":{"url":"`+h.site+`/"}}]}`)
	if resp.StatusCode != 422 {
		t.Fatalf("cross endpoint reuse: %d", resp.StatusCode)
	}
	resp, _ = post("/api/v1/batch", "key-3", `{"operations":[{"id":"a","type":"metadata","request":{"url":"`+h.site+`/"}}]}`)
	if resp.StatusCode != 200 || resp.Header.Get("Idempotency-Replayed") != "" {
		t.Fatalf("batch: %d %v", resp.StatusCode, resp.Header)
	}
	resp, _ = post("/api/v1/batch", "key-3", `{"operations":[{"id":"a","type":"metadata","request":{"url":"`+h.site+`/"}}]}`)
	if resp.StatusCode != 200 || resp.Header.Get("Idempotency-Replayed") != "true" {
		t.Fatalf("batch replay: %d %v", resp.StatusCode, resp.Header)
	}
	// Overlong keys are refused; requests without a key are unaffected.
	resp, _ = post("/api/v1/sessions", strings.Repeat("k", 300), `{}`)
	if resp.StatusCode != 400 {
		t.Fatalf("long key: %d", resp.StatusCode)
	}
	resp, _ = post("/api/v1/sessions", "", `{"name":"plain"}`)
	if resp.StatusCode != 201 || resp.Header.Get("Idempotency-Key") != "" {
		t.Fatalf("no key: %d", resp.StatusCode)
	}
}
