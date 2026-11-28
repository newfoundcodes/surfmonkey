package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

func FuzzDecodeQuery(f *testing.F) {
	for _, s := range []string{"url=https://example.com&fullPage=true", "viewport.width=800&viewport.height=600", "extraHeaders.X=1", "hideSelectors=.a,.b", "quality=abc", "viewport=1", "a.b.c.d=1", "", "fullPage", "clip.x=1&clip.width=10"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		values, err := url.ParseQuery(raw)
		if err != nil {
			return
		}
		var req ScreenshotRequest
		_ = decodeQuery(values, &req)
		var pdf PDFRequest
		_ = decodeQuery(values, &pdf)
	})
}

func FuzzStepUnmarshal(f *testing.F) {
	for _, s := range []string{`{"type":"click","selector":"#a"}`, `{"type":"sleep","ms":10,"optional":true}`, `{}`, `[]`, `{"type":1}`, `{"type":"wait","timeout":"x"}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		var st Step
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return
		}
		out, err := json.Marshal(st)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if !json.Valid(out) {
			t.Fatalf("invalid json produced: %s", out)
		}
		_, _ = decodeStep[selectorParams](st.Params)
	})
}

func FuzzToProblem(f *testing.F) {
	for _, s := range []string{"boom", "", "json: unknown field \"x\"", "Could not find node", "lost connection"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, msg string) {
		p := toProblem(errors.New(msg), "/x", "r")
		if p.Status < 100 || p.Status > 599 {
			t.Fatalf("invalid status %d", p.Status)
		}
		if p.Code == "" || p.Type == "" || p.Title == "" {
			t.Fatalf("incomplete problem %+v", p)
		}
		if !json.Valid([]byte(mustJSON(p))) {
			t.Fatal("problem not serializable")
		}
	})
}

func FuzzSanitizeHeader(f *testing.F) {
	f.Add("https://example.com/path?q=1")
	f.Add("line\nbreak")
	f.Add("ünïcödé")
	f.Fuzz(func(t *testing.T, v string) {
		out := sanitizeHeader(v)
		for _, r := range out {
			if r < 0x20 || r > 0x7e {
				t.Fatalf("unsafe header byte %q in %q", r, out)
			}
		}
	})
}

// importable holds an imported cookie to what the browser is going to be asked: a name, a place to live and an
// expiry that is a time. Whether the browser likes the rest is its answer to give.
func importable(t *testing.T, cookies []browser.Cookie) {
	t.Helper()
	for i, c := range cookies {
		if c.Name == "" {
			t.Fatalf("cookie %d has no name: %+v", i, c)
		}
		if c.Domain == "" && c.URL == "" {
			t.Fatalf("cookie %d has no domain or url: %+v", i, c)
		}
		if c.Domain != "" && strings.Trim(c.Domain, ".") == "" {
			t.Fatalf("cookie %d has the domain %q: %+v", i, c.Domain, c)
		}
		if math.IsNaN(c.Expires) || math.IsInf(c.Expires, 0) || c.Expires < 0 {
			t.Fatalf("cookie %d expires at %v: %+v", i, c.Expires, c)
		}
		if _, err := json.Marshal(c); err != nil {
			t.Fatalf("cookie %d cannot be sent to the browser: %v", i, err)
		}
	}
}

func FuzzNetscapeCookies(f *testing.F) {
	for _, s := range []string{
		"# Netscape HTTP Cookie File\n.example.com\tTRUE\t/\tTRUE\t1893456000\tsession\tabc123",
		"#HttpOnly_.example.com\tTRUE\t/\tFALSE\t0\tid\tx\r\nexample.org\tFALSE\t/a\tFALSE\t-1\tn\t",
		"example.com TRUE / FALSE 0 name value with spaces",
		".example.com\tTRUE\t/\tFALSE\tNaN\tn\tv", ".example.com\tTRUE\t/\tFALSE\tInf\tn\tv", ".example.com\tTRUE\t/\tFALSE\t-Infinity\tn\tv",
		".example.com\tTRUE\t/\tFALSE\t1e999\tn\tv", ".example.com\tTRUE\t/\tFALSE\t0x1p3\tn\tv", ".example.com\tTRUE\t/\tFALSE\t1_000\tn\tv",
		".example.com\tTRUE\t/\tFALSE\t0\t\tvalue", "\tTRUE\t/\tFALSE\t0\tn\tv", ".\tTRUE\t/\tFALSE\t0\tn\tv", "..\tFALSE\t/\tFALSE\t0\tn\tv",
		"#HttpOnly_\t\t\t\t\t\t", "a\tb\tc", "", "#", "\n\n\n", "\t\t\t\t\t\t\t",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		cookies, err := parseNetscapeCookies(text)
		if err != nil {
			return
		}
		importable(t, cookies)
	})
}

func FuzzBrowserExportCookies(f *testing.F) {
	for _, s := range []string{
		`[{"name":"a","value":"b","domain":".example.com","path":"/","expirationDate":1893456000.5,"httpOnly":true,"secure":true,"sameSite":"no_restriction"}]`,
		`{"cookies":[{"name":"a","value":"b","url":"https://example.com/","expires":-1}]}`,
		`[{"name":"a","value":"b","domain":"example.com","session":true,"expires":99}]`,
		`[{"name":"","value":"b","domain":"example.com"}]`, `[{"name":"a","value":"b"}]`, `[{"name":"a","domain":"."}]`, `[{"name":"a","domain":".."}]`,
		`[{"name":"a","domain":"x","expires":1e999}]`, `[{"name":"a","domain":"x","expires":1e308}]`, `[{"name":"a","domain":"x","expires":-1e308}]`,
		`[null]`, `[[]]`, `{}`, `{"cookies":null}`, `[]`, `null`, `"x"`, `1`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		cookies, err := parseBrowserExport(json.RawMessage(raw))
		if err != nil {
			return
		}
		importable(t, cookies)
	})
}

func FuzzSessionCookiesRequest(f *testing.F) {
	f.Add("a=b; c=d", "https://example.com/", "", "")
	f.Add("=x; ;y; z=", "https://example.com/", ".example.com\tTRUE\t/\tFALSE\t0\tn\tv", `[{"name":"a","domain":"x"}]`)
	f.Add("a=b", "", "", "")
	f.Fuzz(func(t *testing.T, header, pageURL, netscape, export string) {
		req := SessionCookiesRequest{HeaderValue: header, URL: pageURL, Netscape: netscape, Browser: json.RawMessage(export)}
		cookies, err := req.cookies()
		if err != nil {
			return
		}
		if len(cookies) == 0 {
			t.Fatal("no cookies and no error")
		}
		importable(t, cookies)
	})
}
