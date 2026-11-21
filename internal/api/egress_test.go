package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestAPIEgressControls covers limits.maxRedirects, limits.maxResourceBytes
// and security.egress.thirdPartyCredentials. The first-party site listens on
// 127.0.0.1 and the third party on localhost: different registrable names,
// same machine.
func TestAPIEgressControls(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]http.Header{}
	record := func(r *http.Request) {
		mu.Lock()
		seen[r.Host+r.URL.Path] = r.Header.Clone()
		mu.Unlock()
	}
	third := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		switch r.URL.Path {
		case "/auth":
			if r.Header.Get("Authorization") == "" {
				w.Header().Set("WWW-Authenticate", `Basic realm="third"`)
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, "let in")
		case "/landing":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<title>landing</title><p>third party landing</p>")
		default:
			w.Header().Set("Content-Type", "image/svg+xml")
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`)
		}
	}))
	third.Start()
	defer third.Close()
	thirdURL := strings.Replace(third.URL, "127.0.0.1", "localhost", 1)

	var first *httptest.Server
	first = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		switch {
		case strings.HasPrefix(r.URL.Path, "/loop/"):
			n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/loop/"))
			if n >= 12 {
				fmt.Fprint(w, "<title>end</title>done")
				return
			}
			http.Redirect(w, r, fmt.Sprintf("/loop/%d", n+1), http.StatusFound)
		case r.URL.Path == "/big":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Length", "50000000")
			w.WriteHeader(200)
			_, _ = w.Write([]byte("<title>big</title>"))
		case r.URL.Path == "/bigimg":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<title>bigimg</title><img src="/blob"><p id="ok">page</p>`)
		case r.URL.Path == "/blob":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", "50000000")
			w.WriteHeader(200)
		case r.URL.Path == "/stream":
			w.Header().Set("Content-Type", "text/html")
			fl, _ := w.(http.Flusher)
			fmt.Fprint(w, "<title>stream</title><body>")
			chunk := strings.Repeat("<p>stream chunk padding text</p>\n", 2048) // ~64 KiB
			for i := 0; i < 200; i++ {
				if _, err := fmt.Fprint(w, chunk); err != nil {
					return
				}
				if fl != nil {
					fl.Flush()
				}
				time.Sleep(5 * time.Millisecond)
			}
		case r.URL.Path == "/mixed":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<title>mixed</title><img src="/own.svg"><img src="%s/pixel.svg"><img src="%s/auth">`, thirdURL, thirdURL)
		case r.URL.Path == "/own.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`)
		case r.URL.Path == "/bounce":
			http.Redirect(w, r, thirdURL+"/landing", http.StatusFound)
		default:
			fmt.Fprint(w, "<title>first</title>ok")
		}
	}))
	defer first.Close()

	h := startAPIWith(t, func(c *config.Config) {
		c.Limits.MaxRedirects = 5
		c.Limits.MaxResourceBytes = 1 << 20
		c.Security.Egress.ThirdPartyCredentials = false
	})
	lookup := func(hostPath string) http.Header {
		mu.Lock()
		defer mu.Unlock()
		return seen[hostPath]
	}
	firstHost := strings.TrimPrefix(first.URL, "http://")
	thirdHost := strings.TrimPrefix(thirdURL, "http://")

	// Redirect limit: a chain of 12 hops fails after 5 with its own code.
	resp, data := h.do("POST", "/api/v1/content", map[string]any{"url": first.URL + "/loop/0", "timeout": 15000})
	if resp.StatusCode != 502 || !strings.Contains(string(data), `"code":"too_many_redirects"`) || !strings.Contains(string(data), `"redirects":6`) {
		t.Fatalf("redirect loop: %d %s", resp.StatusCode, data)
	}
	// Within the limit, redirects work as before.
	out := h.json("POST", "/api/v1/content", map[string]any{"url": first.URL + "/loop/8", "timeout": 15000}, 200)
	if !strings.Contains(fmt.Sprint(out["content"]), "done") {
		t.Fatalf("short chain: %v", out)
	}

	// Size limit: a document declaring 50 MB is refused before the body.
	resp, data = h.do("POST", "/api/v1/content", map[string]any{"url": first.URL + "/big", "timeout": 15000})
	if resp.StatusCode != 502 || !strings.Contains(string(data), `"code":"resource_too_large"`) || !strings.Contains(string(data), `"bytes":50000000`) {
		t.Fatalf("big document: %d %s", resp.StatusCode, data)
	}
	// An oversized sub-resource is dropped; the page still renders.
	out = h.json("POST", "/api/v1/content", map[string]any{"url": first.URL + "/bigimg", "waitUntil": "networkidle", "timeout": 15000}, 200)
	if !strings.Contains(fmt.Sprint(out["content"]), `id="ok"`) {
		t.Fatalf("page with oversized image: %v", out)
	}
	// A document streamed past the limit without a length stops the page.
	resp, data = h.do("POST", "/api/v1/content", map[string]any{"url": first.URL + "/stream", "timeout": 20000})
	if resp.StatusCode != 502 || !strings.Contains(string(data), `"code":"resource_too_large"`) || !strings.Contains(string(data), "streamed") {
		t.Fatalf("streamed document: %d %s", resp.StatusCode, data)
	}

	// Credentials stay with the first party: the client's Authorization and
	// Cookie headers reach 127.0.0.1 but not localhost, and the third party's
	// authentication challenge is not answered with the page credentials.
	out = h.json("POST", "/api/v1/content", map[string]any{
		"url": first.URL + "/mixed", "waitUntil": "networkidle", "timeout": 15000,
		"headers":     map[string]string{"Authorization": "Bearer first-party-secret", "Cookie": "sid=42", "X-Trace": "keep"},
		"credentials": map[string]string{"username": "u", "password": "p"},
	}, 200)
	if own := lookup(firstHost + "/own.svg"); own == nil || own.Get("Authorization") != "Bearer first-party-secret" || own.Get("Cookie") != "sid=42" {
		t.Fatalf("first-party sub-resource lost its credentials: %v", own)
	}
	if px := lookup(thirdHost + "/pixel.svg"); px == nil || px.Get("Authorization") != "" || px.Get("Cookie") != "" || px.Get("X-Trace") != "keep" {
		t.Fatalf("third-party sub-resource: %v", px)
	}
	if au := lookup(thirdHost + "/auth"); au == nil || au.Get("Authorization") != "" {
		t.Fatalf("third-party challenge answered with page credentials: %v", au)
	}
	// A redirect to another site drops them too.
	out = h.json("POST", "/api/v1/content", map[string]any{"url": first.URL + "/bounce", "timeout": 15000, "headers": map[string]string{"Authorization": "Bearer first-party-secret"}}, 200)
	if !strings.Contains(fmt.Sprint(out["content"]), "third party landing") {
		t.Fatalf("bounce: %v", out)
	}
	if ld := lookup(thirdHost + "/landing"); ld == nil || ld.Get("Authorization") != "" {
		t.Fatalf("redirected request carried credentials: %v", ld)
	}
	if b := lookup(firstHost + "/bounce"); b == nil || b.Get("Authorization") != "Bearer first-party-secret" {
		t.Fatalf("first-party document lost its credentials: %v", b)
	}
}

func TestSiteOf(t *testing.T) {
	cases := map[string]string{
		"https://www.example.co.uk/x": "example.co.uk",
		"https://a.b.example.com":     "example.com",
		"http://127.0.0.1:8080/":      "127.0.0.1",
		"http://localhost:1234/":      "localhost",
		"http://[::1]:9/":             "::1",
		"not a url":                   "",
		"https://EXAMPLE.com.":        "example.com",
	}
	for in, want := range cases {
		if got := browser.SiteOf(in); got != want {
			t.Errorf("siteOf(%q) = %q, want %q", in, got, want)
		}
	}
}
