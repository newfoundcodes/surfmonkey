package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// badLoads are requests to load a page that cannot succeed, with the answer that every way of asking has to
// give: the same status and the same code, whether the page is loaded by a one-shot request, a new session, a new
// page, the navigate route or the navigate step.
var badLoads = []struct {
	name   string
	fields map[string]any // the navigation fields, as the navigate route spells them
	status int
	code   string
}{
	{"a relative URL", map[string]any{"url": "/relative"}, 400, "invalid_argument"},
	{"no scheme", map[string]any{"url": "example.com/page"}, 400, "invalid_argument"},
	{"a URL and html", map[string]any{"url": "https://example.com/", "html": "<p>"}, 400, "invalid_argument"},
	{"an unknown wait", map[string]any{"url": "https://example.com/", "waitUntil": "sometime"}, 400, "invalid_argument"},
	{"a method that does not exist", map[string]any{"url": "https://example.com/", "method": "FETCH"}, 400, "invalid_argument"},
	{"a base URL that is not absolute", map[string]any{"html": "<p>", "baseUrl": "/here"}, 400, "invalid_argument"},
	{"a link-local address", map[string]any{"url": "http://169.254.169.254/latest/meta-data/"}, 403, "url_denied"},
	{"a file", map[string]any{"url": "file:///etc/passwd"}, 403, "url_denied"},
	{"a base URL that the policy refuses", map[string]any{"html": "<p>", "baseUrl": "http://169.254.169.254/"}, 403, "url_denied"},
}

// A request that cannot succeed is refused before there is a browser for it, in the same way by every entry that
// loads a page. The server here has no browser, so an entry that asks for a context first answers 503.
func TestEveryWayOfLoadingAPageRefusesBadInputBeforeABrowser(t *testing.T) {
	h := newTestServer(t, nil).Handler()
	for _, tc := range badLoads {
		entries := map[string]struct{ path, body string }{
			"one-shot request": {"/api/v1/text", mustJSON(tc.fields)},
			"navigate route":   {"/api/v1/sessions/ses_none/pages/pg_none/navigate", mustJSON(tc.fields)},
		}
		// A session carries a first URL and nothing else about loading.
		if len(tc.fields) == 1 && tc.fields["url"] != nil {
			entries["new session"] = struct{ path, body string }{"/api/v1/sessions", mustJSON(tc.fields)}
		}
		for entry, in := range entries {
			rec := do(t, h, "POST", in.path, in.body, nil)
			p := decodeProblem(t, rec)
			if rec.Code != tc.status || p.Code != tc.code {
				t.Errorf("%s with %s: %d %s, want %d %s\n%s", entry, tc.name, rec.Code, p.Code, tc.status, tc.code, rec.Body.String())
			}
		}
	}
}

func TestClientJavaScriptOfANavigationIsRefusedWhenItIsDisabled(t *testing.T) {
	h := newTestServer(t, func(c *config.Config) { c.Security.DisableEvaluate = true }).Handler()
	fields := mustJSON(map[string]any{"url": "https://example.com/", "waitForFunction": "true"})
	for entry, path := range map[string]string{
		"one-shot request": "/api/v1/text",
		"navigate route":   "/api/v1/sessions/ses_none/pages/pg_none/navigate",
	} {
		rec := do(t, h, "POST", path, fields, nil)
		if p := decodeProblem(t, rec); rec.Code != 501 || p.Code != "evaluate_disabled" {
			t.Errorf("%s: %d %s", entry, rec.Code, rec.Body.String())
		}
	}
}

// Every entry answers a bad load with the same status and code, and none of them has opened a page or started a
// navigation by then: what is refused costs nothing.
func TestARefusedLoadOpensNoPage(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) { c.Browser.WarmPages = 0 })
	stats := &h.srv.engine.Stats
	sess := h.json("POST", "/api/v1/sessions", map[string]any{"openPage": true}, 201)
	sid := sess["session"].(map[string]any)["id"].(string)
	pid := sess["page"].(map[string]any)["id"].(string)
	base := "/api/v1/sessions/" + sid
	sessions := func() int { return int(h.json("GET", "/api/v1/sessions", nil, 200)["count"].(float64)) }
	pages := func() int { return int(h.json("GET", base+"/pages", nil, 200)["count"].(float64)) }

	check := func(entry, name string, status int, code string, resp *http.Response, body []byte) {
		t.Helper()
		if resp.StatusCode != status {
			t.Errorf("%s with %s: status %d, want %d\n%s", entry, name, resp.StatusCode, status, body)
			return
		}
		if p := problemOf(t, body); p.Code != code {
			t.Errorf("%s with %s: code %s, want %s", entry, name, p.Code, code)
		}
	}
	opened, navigations, nsess, npages := stats.PagesOpened.Load(), stats.Navigations.Load(), sessions(), pages()
	for _, tc := range badLoads {
		resp, body := h.do("POST", "/api/v1/text", tc.fields)
		check("one-shot request", tc.name, tc.status, tc.code, resp, body)

		resp, body = h.do("POST", base+"/pages/"+pid+"/navigate", tc.fields)
		check("navigate route", tc.name, tc.status, tc.code, resp, body)

		resp, body = h.do("POST", base+"/pages", map[string]any{"navigate": tc.fields})
		check("new page", tc.name, tc.status, tc.code, resp, body)

		if len(tc.fields) == 1 && tc.fields["url"] != nil {
			resp, body = h.do("POST", "/api/v1/sessions", tc.fields)
			check("new session", tc.name, tc.status, tc.code, resp, body)
			resp, body = h.do("POST", base+"/pages", tc.fields)
			check("new page with a url", tc.name, tc.status, tc.code, resp, body)
		}

		// A step reports the problem of the step, inside the run of its sequence.
		step := map[string]any{"type": "navigate"}
		for k, v := range tc.fields {
			step[k] = v
		}
		_, body = h.do("POST", base+"/pages/"+pid+"/actions", map[string]any{"steps": []any{step}})
		var run struct {
			Steps []struct {
				Error *Problem `json:"error"`
			} `json:"steps"`
		}
		if err := json.Unmarshal(body, &run); err != nil || len(run.Steps) != 1 || run.Steps[0].Error == nil {
			t.Errorf("navigate step with %s: %s", tc.name, body)
		} else if got := run.Steps[0].Error; got.Status != tc.status || got.Code != tc.code {
			t.Errorf("navigate step with %s: %d %s, want %d %s", tc.name, got.Status, got.Code, tc.status, tc.code)
		}
	}
	if got := stats.PagesOpened.Load() - opened; got != 0 {
		t.Errorf("%d pages were opened for requests that were refused", got)
	}
	if got := stats.Navigations.Load() - navigations; got != 0 {
		t.Errorf("%d navigations were started for requests that were refused", got)
	}
	if got := sessions() - nsess; got != 0 {
		t.Errorf("%d sessions were left behind", got)
	}
	if got := pages() - npages; got != 0 {
		t.Errorf("%d pages were left behind", got)
	}
}
