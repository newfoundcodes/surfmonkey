package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNetscapeImportAcceptsWhatExportersWrite(t *testing.T) {
	text := "# Netscape HTTP Cookie File\r\n" +
		"\r\n" +
		".example.com\tTRUE\t/\tTRUE\t1893456000\tsession\tabc123\r\n" +
		"#HttpOnly_.example.com\tTRUE\t/app\tFALSE\t0\tid\tx y\r\n" +
		"example.org\tFALSE\t/\tFALSE\t-1\tempty\t\r\n" +
		"example.net TRUE / FALSE 1893456000 spaced value\n"
	got, err := parseNetscapeCookies(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("cookies: %+v", got)
	}
	if c := got[0]; c.Name != "session" || c.Value != "abc123" || c.Domain != ".example.com" || !c.Secure || c.HTTPOnly || c.Expires != 1893456000 {
		t.Errorf("first cookie: %+v", c)
	}
	if c := got[1]; !c.HTTPOnly || c.Path != "/app" || c.Expires != 0 || c.Value != "x y" {
		t.Errorf("an HttpOnly session cookie: %+v", c)
	}
	if c := got[2]; c.Name != "empty" || c.Value != "" || c.Domain != "example.org" || c.Expires != 0 {
		t.Errorf("a cookie with no value, and a negative expiry that makes it a session cookie: %+v", c)
	}
	if c := got[3]; c.Name != "spaced" || c.Domain != ".example.net" {
		t.Errorf("a line separated by spaces: %+v", c)
	}
}

// ParseFloat reads "inf" and "nan" as numbers, and the browser is asked for a cookie that has to be stored whole or
// not at all: a batch with one cookie that cannot be is refused for all of them.
func TestNetscapeImportRefusesACookieTheBrowserCannotStore(t *testing.T) {
	for name, line := range map[string]string{
		"infinite expiry":     ".example.com\tTRUE\t/\tFALSE\tInf\tn\tv",
		"negative infinity":   ".example.com\tTRUE\t/\tFALSE\t-Infinity\tn\tv",
		"not a number":        ".example.com\tTRUE\t/\tFALSE\tNaN\tn\tv",
		"out of range":        ".example.com\tTRUE\t/\tFALSE\t1e999\tn\tv",
		"no name":             ".example.com\tTRUE\t/\tFALSE\t0\t\tvalue",
		"no domain":           "\tTRUE\t/\tFALSE\t0\tn\tv",
		"a dot for a domain":  ".\tTRUE\t/\tFALSE\t0\tn\tv",
		"dots for a domain":   "..\tFALSE\t/\tFALSE\t0\tn\tv",
		"too few fields":      ".example.com\tTRUE\t/\tFALSE\t0\tn",
		"an HttpOnly no name": "#HttpOnly_.example.com\tTRUE\t/\tFALSE\t0\t\tv",
	} {
		_, err := parseNetscapeCookies(line)
		if err == nil {
			t.Errorf("%s: accepted %q", name, line)
			continue
		}
		if !strings.Contains(err.Error(), "line 1") {
			t.Errorf("%s: the error does not say which line: %v", name, err)
		}
	}
}

func TestBrowserExportNeedsANameAndAPlaceToLive(t *testing.T) {
	good, err := parseBrowserExport(json.RawMessage(`[
		{"name":"a","value":"b","domain":".example.com","expirationDate":1893456000.5,"httpOnly":true,"sameSite":"no_restriction"},
		{"name":"c","url":"https://example.com/x","domain":".","expires":-1},
		{"name":"d","domain":"example.org","session":true,"expires":99}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(good) != 3 || good[0].Expires != 1893456000.5 || good[0].SameSite != "None" || good[0].Path != "/" {
		t.Fatalf("cookies: %+v", good)
	}
	if good[1].Domain != "" || good[1].URL != "https://example.com/x" || good[1].Path != "" {
		t.Errorf("a dot is not a domain, and the url says where the cookie lives: %+v", good[1])
	}
	if good[2].Expires != 0 {
		t.Errorf("a session cookie has no expiry: %+v", good[2])
	}
	for name, raw := range map[string]string{
		"no name":      `[{"name":"","domain":"example.com"}]`,
		"no place":     `[{"name":"a"}]`,
		"a dot":        `[{"name":"a","domain":"."}]`,
		"dots":         `[{"name":"a","domain":".."}]`,
		"out of range": `[{"name":"a","domain":"x","expires":1e999}]`,
		"not a list":   `"x"`,
		"an empty one": `{}`,
	} {
		if _, err := parseBrowserExport(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: accepted %s", name, raw)
		}
	}
}

func TestHeaderCookiesSkipWhatIsNotACookie(t *testing.T) {
	got, err := SessionCookiesRequest{HeaderValue: "=x; ;y; z=; a = b ", URL: "https://example.com/"}.cookies()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "z" || got[0].Value != "" || got[1].Name != "a" || got[1].Value != "b" {
		t.Fatalf("cookies: %+v", got)
	}
	if _, err := (SessionCookiesRequest{HeaderValue: "a=b"}).cookies(); err == nil {
		t.Error("header cookies without a url were accepted")
	}
	if _, err := (SessionCookiesRequest{}).cookies(); err == nil {
		t.Error("a request without cookies was accepted")
	}
}
