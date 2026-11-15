package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/fxamacker/cbor/v2"
	"github.com/vmihailenco/msgpack/v5"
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

func TestAPIPagination(t *testing.T) {
	h := startAPI(t)
	// Sessions: create five, page by two.
	var ids []string
	for i := 0; i < 5; i++ {
		created := h.json("POST", "/api/v1/sessions", map[string]any{"name": "page-" + string(rune('a'+i)), "metadata": map[string]string{"tenant": map[bool]string{true: "acme", false: "other"}[i%2 == 0]}}, 201)
		ids = append(ids, created["session"].(map[string]any)["id"].(string))
	}
	var seen []string
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		path := "/api/v1/sessions?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		resp := h.json("GET", path, nil, 200)
		for _, s := range resp["sessions"].([]any) {
			seen = append(seen, s.(map[string]any)["id"].(string))
		}
		if resp["total"] != float64(5) {
			t.Fatalf("total %v", resp["total"])
		}
		if resp["hasMore"] != true {
			break
		}
		cursor = resp["nextCursor"].(string)
		if cursor == "" {
			t.Fatal("hasMore without cursor")
		}
	}
	if strings.Join(seen, ",") != strings.Join(ids, ",") {
		t.Fatalf("paged ids %v want %v", seen, ids)
	}
	// Filters.
	if resp := h.json("GET", "/api/v1/sessions?metadata.tenant=acme", nil, 200); resp["count"] != float64(3) {
		t.Fatalf("metadata filter: %v", resp["count"])
	}
	if resp := h.json("GET", "/api/v1/sessions?q=page-c", nil, 200); resp["count"] != float64(1) {
		t.Fatalf("q filter: %v", resp["count"])
	}
	if resp := h.json("GET", "/api/v1/sessions?createdBefore=2000-01-01T00:00:00Z", nil, 200); resp["count"] != float64(0) {
		t.Fatalf("createdBefore: %v", resp["count"])
	}
	r, data := h.do("GET", "/api/v1/sessions?cursor=!!!", nil)
	if r.StatusCode != 400 {
		t.Fatalf("bad cursor: %d %s", r.StatusCode, data)
	}
	// Console and network cursors on a page.
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := created["page"].(map[string]any)["id"].(string)
	P := "/api/v1/sessions/" + sid + "/pages/" + pid
	h.json("POST", P+"/evaluate", map[string]any{"expression": "for (let i = 0; i < 7; i++) console.log('msg ' + i); console.warn('careful'); true"}, 200)
	first := h.json("GET", P+"/console?after=0&limit=3", nil, 200)
	if first["count"] != float64(3) || first["hasMore"] != true {
		t.Fatalf("console page 1: %v", first)
	}
	second := h.json("GET", P+"/console?limit=3&cursor="+first["nextCursor"].(string), nil, 200)
	if second["count"] != float64(3) {
		t.Fatalf("console page 2: %v", second)
	}
	firstSeq := first["entries"].([]any)[2].(map[string]any)["seq"].(float64)
	secondSeq := second["entries"].([]any)[0].(map[string]any)["seq"].(float64)
	if secondSeq <= firstSeq {
		t.Fatalf("cursor did not advance: %v -> %v", firstSeq, secondSeq)
	}
	if warn := h.json("GET", P+"/console?type=warning&q=care", nil, 200); warn["count"] != float64(1) {
		t.Fatalf("console filters: %v", warn)
	}
	net := h.json("GET", P+"/network/requests?after=0&limit=1", nil, 200)
	if net["count"] != float64(1) || net["hasMore"] != true || net["nextCursor"] == nil {
		t.Fatalf("network page: %v", net)
	}
	if docs := h.json("GET", P+"/network/requests?type=Document,XHR&q=/", nil, 200); docs["count"].(float64) < 1 {
		t.Fatalf("network filters: %v", docs)
	}
	// Jobs newest first with cursor.
	for i := 0; i < 3; i++ {
		h.json("POST", "/api/v1/jobs", map[string]any{"type": "metadata", "request": map[string]any{"url": h.site + "/"}, "metadata": map[string]string{"n": string(rune('0' + i))}}, 202)
	}
	jobsPage := h.json("GET", "/api/v1/jobs?limit=2", nil, 200)
	if jobsPage["count"] != float64(2) || jobsPage["hasMore"] != true || jobsPage["total"] != float64(3) {
		t.Fatalf("jobs page 1: %v", jobsPage)
	}
	rest := h.json("GET", "/api/v1/jobs?limit=2&cursor="+jobsPage["nextCursor"].(string), nil, 200)
	if rest["count"] != float64(1) || rest["hasMore"] != false {
		t.Fatalf("jobs page 2: %v", rest)
	}
	if byMeta := h.json("GET", "/api/v1/jobs?q=metadata", nil, 200); byMeta["total"] != float64(3) {
		t.Fatalf("jobs q: %v", byMeta["total"])
	}
}

func TestAPIFormatsProjectionStreamingAndCookies(t *testing.T) {
	h := startAPI(t)
	// fields= projection.
	meta := h.json("GET", "/api/v1/metadata?url="+h.site+"/&fields=data.title,data.description,missing", nil, 200)
	if data, ok := meta["data"].(map[string]any); !ok || len(meta) != 1 || len(data) != 2 || data["title"] != "API Test" {
		t.Fatalf("projection: %v", meta)
	}
	nested := h.json("POST", "/api/v1/sessions?fields=session.id,session.name", map[string]any{"name": "proj"}, 201)
	sess := nested["session"].(map[string]any)
	if len(nested) != 1 || len(sess) != 2 || sess["name"] != "proj" {
		t.Fatalf("nested projection: %v", nested)
	}
	// CBOR and MessagePack.
	req, _ := http.NewRequest("GET", h.base+"/api/v1/reference/paper-formats", nil)
	req.Header.Set("Accept", "application/cbor")
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Content-Type") != "application/cbor" {
		t.Fatalf("cbor content type %q", resp.Header.Get("Content-Type"))
	}
	var decoded map[string]any
	if err := cbor.Unmarshal(raw, &decoded); err != nil || decoded["formats"] == nil {
		t.Fatalf("cbor decode: %v %v", err, decoded)
	}
	resp2, mp := h.do("GET", "/api/v1/reference/paper-formats?response=msgpack", nil)
	if resp2.Header.Get("Content-Type") != "application/msgpack" {
		t.Fatalf("msgpack content type %q", resp2.Header.Get("Content-Type"))
	}
	var mpDecoded map[string]any
	if err := msgpack.Unmarshal(mp, &mpDecoded); err != nil || mpDecoded["formats"] == nil {
		t.Fatalf("msgpack decode: %v", err)
	}
	// Binary payloads become byte strings in CBOR envelopes.
	req, _ = http.NewRequest("POST", h.base+"/api/v1/screenshot", strings.NewReader(`{"url":"`+h.site+`/","encoding":"json","format":"png"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/cbor")
	resp, err = h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var env map[string]any
	if err := cbor.Unmarshal(raw, &env); err != nil {
		t.Fatalf("cbor envelope: %v", err)
	}
	if data, ok := env["data"].([]byte); !ok || len(data) < 8 || data[1] != 'P' || env["dataEncoding"] != "binary" {
		t.Fatalf("binary promotion: %T %v", env["data"], env["dataEncoding"])
	}
	// NDJSON batch streaming.
	resp3, body := h.do("POST", "/api/v1/batch?stream=true", map[string]any{"operations": []map[string]any{
		{"id": "a", "type": "metadata", "request": map[string]any{"url": h.site + "/"}},
		{"id": "b", "type": "text", "request": map[string]any{"url": h.site + "/other"}},
	}})
	if resp3.StatusCode != 200 || !strings.HasPrefix(resp3.Header.Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("stream: %d %s", resp3.StatusCode, resp3.Header.Get("Content-Type"))
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 ndjson lines, got %d: %s", len(lines), body)
	}
	var last map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &last); err != nil || last["kind"] != "summary" || last["summary"].(map[string]any)["succeeded"] != float64(2) {
		t.Fatalf("summary line: %s", lines[2])
	}
	var firstLine map[string]any
	json.Unmarshal([]byte(lines[0]), &firstLine)
	if firstLine["kind"] != "result" || firstLine["result"].(map[string]any)["ok"] != true {
		t.Fatalf("result line: %s", lines[0])
	}
	// Cookie import formats.
	created := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site + "/", "openPage": true}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	host := strings.TrimPrefix(h.site, "http://")
	host = host[:strings.IndexByte(host, ':')]
	netscape := "# Netscape HTTP Cookie File\n" + host + "\tFALSE\t/\tFALSE\t1893456000\tns_cookie\tfrom-netscape\n#HttpOnly_" + host + "\tFALSE\t/\tFALSE\t0\tns_http\tonly\n"
	list := h.json("PUT", "/api/v1/sessions/"+sid+"/cookies", map[string]any{
		"netscape":      netscape,
		"browserExport": []map[string]any{{"name": "ext_cookie", "value": "from-extension", "domain": host, "path": "/", "expirationDate": 1893456000, "sameSite": "lax"}},
		"header":        "hdr_a=1; hdr_b=2",
		"url":           h.site + "/",
	}, 200)
	names := map[string]map[string]any{}
	for _, ck := range list["cookies"].([]any) {
		m := ck.(map[string]any)
		names[m["name"].(string)] = m
	}
	for _, want := range []string{"ns_cookie", "ns_http", "ext_cookie", "hdr_a", "hdr_b"} {
		if _, ok := names[want]; !ok {
			t.Fatalf("cookie %s not imported: %v", want, names)
		}
	}
	if names["ns_http"]["httpOnly"] != true || names["ext_cookie"]["sameSite"] != "Lax" || names["ns_http"]["session"] != true {
		t.Fatalf("cookie attributes: %v %v", names["ns_http"], names["ext_cookie"])
	}
	resp4, data := h.do("PUT", "/api/v1/sessions/"+sid+"/cookies", map[string]any{"netscape": "bad\tline"})
	if resp4.StatusCode != 400 || !strings.Contains(string(data), "expected 7") {
		t.Fatalf("bad netscape: %d %s", resp4.StatusCode, data)
	}
	resp4, _ = h.do("PUT", "/api/v1/sessions/"+sid+"/cookies", map[string]any{"header": "a=1"})
	if resp4.StatusCode != 400 {
		t.Fatalf("header without url: %d", resp4.StatusCode)
	}
}
