package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func TestDocsPageHeaders(t *testing.T) {
	h := newTestServer(t, func(c *config.Config) { c.Server.PublicURL = "https://render.example.com" }).Handler()
	rec := do(t, h, "GET", "/docs", "", nil)
	if rec.Code != 200 {
		t.Fatalf("docs: %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `src="`+scalarURL+`" integrity="`+scalarIntegrity+`" crossorigin="anonymous"`) {
		t.Fatalf("bundle not pinned with integrity: %s", body)
	}
	if strings.Contains(body, "hideDownloadButton") || !strings.Contains(body, `&#34;proxyUrl&#34;:&#34;&#34;`) || !strings.Contains(body, `&#34;withDefaultFonts&#34;:false`) {
		t.Fatalf("scalar configuration: %s", body)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src " + scalarURL, "connect-src 'self' https://render.example.com", "frame-ancestors 'none'", "object-src 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("csp lacks %q: %s", want, csp)
		}
	}
	for _, bad := range []string{"unsafe-eval", "fonts.googleapis.com", "script-src 'self' 'unsafe-inline'"} {
		if strings.Contains(csp, bad) {
			t.Errorf("csp carries %q: %s", bad, csp)
		}
	}
	if rec.Header().Get("Cross-Origin-Opener-Policy") != "same-origin" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("docs headers: %v", rec.Header())
	}
	// API responses carry the strict policy and the permissions policy.
	rec = do(t, h, "GET", "/api/v1/capabilities", "", nil)
	if pp := rec.Header().Get("Permissions-Policy"); !strings.Contains(pp, "camera=()") || !strings.Contains(pp, "usb=()") || !strings.Contains(pp, "payment=()") {
		t.Fatalf("permissions policy: %q", pp)
	} else if strings.Contains(pp, "browsing-topics") || strings.Contains(pp, "interest-cohort") {
		// Chromium 159 removed both and logs every unknown name as an error.
		t.Fatalf("permissions policy names features Chromium no longer knows: %q", pp)
	}
	if rec.Header().Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'; sandbox" {
		t.Fatalf("api csp: %q", rec.Header().Get("Content-Security-Policy"))
	}
	// A self-hosted bundle replaces the CDN file in the tag and the policy.
	h2 := newTestServer(t, func(c *config.Config) {
		c.Docs.ScriptURL = "https://assets.internal/scalar/standalone.js"
		c.Docs.ScriptIntegrity = "sha384-abc"
	}).Handler()
	rec = do(t, h2, "GET", "/docs", "", nil)
	if !strings.Contains(rec.Body.String(), `src="https://assets.internal/scalar/standalone.js" integrity="sha384-abc"`) || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src https://assets.internal/scalar/standalone.js") {
		t.Fatalf("self-hosted bundle: %s %s", rec.Header().Get("Content-Security-Policy"), rec.Body.String())
	}
}

// TestDocsPageRendersUnderCSP opens /docs in the embedded browser: the pinned
// bundle must pass the integrity check and the reference must render with no
// Content Security Policy violation. Skipped when the CDN is unreachable.
func TestDocsPageRendersUnderCSP(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) {
		c.Security.URLPolicy.AllowLocalhost = true
	})
	h.srv.cfg.Server.PublicURL = h.base
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sess, err := h.srv.engine.Sessions.Create(ctx, browser.SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer h.srv.engine.Sessions.Close(sess.ID, "test")
	pg, err := sess.NewPage(ctx, browser.PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Navigate(ctx, browser.NavigateOptions{URL: h.base + "/docs", WaitUntil: "load", Timeout: 60000}); err != nil {
		t.Fatal(err)
	}
	// The bundle request tells whether the CDN answered at all.
	var bundleStatus int
	for _, e := range pg.Network(browser.NetworkFilter{}) {
		if strings.Contains(e.URL, "cdn.jsdelivr.net") {
			bundleStatus = e.Status
		}
	}
	if bundleStatus != 200 {
		t.Skipf("the CDN is not reachable from here (bundle status %d)", bundleStatus)
	}
	// The document is fetched and parsed after the bundle ran; wait until an
	// operation of the API shows up in the page.
	if _, err := pg.WaitFor(ctx, browser.WaitOptions{Function: "document.body && document.body.innerText.includes('Capture')", Timeout: 60000}); err != nil {
		for _, c := range pg.Console(0, 50) {
			t.Logf("console %s: %s", c.Type, c.Text)
		}
		t.Fatalf("reference did not render: %v", err)
	}
	for _, c := range pg.Console(0, 1000) {
		text := c.Text
		if strings.Contains(text, "Content Security Policy") || strings.Contains(text, "integrity") || strings.Contains(text, "Refused to") {
			t.Errorf("console: %s", text)
		}
	}
	html, err := pg.Content(ctx, browser.ElementRef{})
	if err != nil {
		t.Fatal(err)
	}
	text, _ := pg.Text(ctx, browser.ElementRef{Selector: "body"}, false)
	if !strings.Contains(text, "Surfmonkey") || !strings.Contains(text, "Capture") {
		for _, c := range pg.Console(0, 50) {
			t.Logf("console %s: %s", c.Type, c.Text)
		}
		if len(text) > 1500 {
			text = text[:1500]
		}
		t.Fatalf("rendered reference lacks the operations: %d bytes of html, text: %q", len(html), text)
	}
	for _, c := range pg.Console(0, 1000) {
		if strings.Contains(c.Text, "Permissions-Policy") {
			t.Errorf("permissions policy warning: %s", c.Text)
		}
	}
	t.Log("docs rendered under CSP")
}
