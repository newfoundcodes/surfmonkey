package api

import (
	"bufio"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// SessionCookiesRequest stores cookies given in one of several formats:
// the native shape, a Netscape cookies.txt export, or the JSON written by
// browser extensions (EditThisCookie, Cookie-Editor, Playwright/Puppeteer).
type SessionCookiesRequest struct {
	Cookies     []browser.Cookie `json:"cookies,omitempty" doc:"Cookies in the native shape."`
	Netscape    string           `json:"netscape,omitempty" doc:"Contents of a Netscape cookies.txt file (as written by curl, wget, yt-dlp and browser exporters)." example:"# Netscape HTTP Cookie File\n.example.com\tTRUE\t/\tTRUE\t1893456000\tsession\tabc123"`
	Browser     json.RawMessage  `json:"browserExport,omitempty" doc:"JSON array exported by a browser cookie extension or Playwright/Puppeteer (name, value, domain, path, expirationDate/expires, httpOnly, secure, sameSite)."`
	HeaderValue string           `json:"header,omitempty" doc:"A Cookie request header value (name=value; other=value) stored for the given url." example:"session=abc123; theme=dark"`
	URL         string           `json:"url,omitempty" doc:"URL the header cookies apply to (required with header)."`
}

// cookies merges every supplied format into native cookies.
func (r SessionCookiesRequest) cookies() ([]browser.Cookie, error) {
	out := append([]browser.Cookie{}, r.Cookies...)
	if r.Netscape != "" {
		parsed, err := parseNetscapeCookies(r.Netscape)
		if err != nil {
			return nil, err
		}
		out = append(out, parsed...)
	}
	if len(r.Browser) > 0 && string(r.Browser) != "null" {
		parsed, err := parseBrowserExport(r.Browser)
		if err != nil {
			return nil, err
		}
		out = append(out, parsed...)
	}
	if r.HeaderValue != "" {
		if r.URL == "" {
			return nil, BadRequest("url is required with header cookies")
		}
		for _, part := range strings.Split(r.HeaderValue, ";") {
			name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok || name == "" {
				continue
			}
			out = append(out, browser.Cookie{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value), URL: r.URL})
		}
	}
	if len(out) == 0 {
		return nil, BadRequest("no cookies given (use cookies, netscape, browserExport or header)")
	}
	return out, nil
}

// parseNetscapeCookies reads the tab separated cookies.txt format:
// domain, includeSubdomains, path, secure, expires, name, value. The
// "#HttpOnly_" domain prefix used by curl marks HttpOnly cookies.
func parseNetscapeCookies(text string) ([]browser.Cookie, error) {
	var out []browser.Cookie
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimRight(sc.Text(), "\r")
		httpOnly := false
		if strings.HasPrefix(line, "#HttpOnly_") {
			httpOnly = true
			line = strings.TrimPrefix(line, "#HttpOnly_")
		} else if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 7 {
			// Some exporters separate with spaces.
			fields = strings.Fields(line)
			if len(fields) < 7 {
				return nil, BadRequest("netscape cookies: line %d has %d fields, expected 7", lineNo, len(fields))
			}
		}
		// ParseFloat reads "inf" and "nan" as numbers; an expiry is a time, so neither is one.
		expires, err := strconv.ParseFloat(fields[4], 64)
		if err != nil || math.IsNaN(expires) || math.IsInf(expires, 0) {
			return nil, BadRequest("netscape cookies: line %d has an invalid expiry %q", lineNo, fields[4])
		}
		domain := fields[0]
		if strings.Trim(domain, ".") == "" {
			return nil, BadRequest("netscape cookies: line %d has no domain", lineNo)
		}
		if fields[5] == "" {
			return nil, BadRequest("netscape cookies: line %d has no cookie name", lineNo)
		}
		if strings.EqualFold(fields[1], "TRUE") && !strings.HasPrefix(domain, ".") {
			domain = "." + domain
		}
		c := browser.Cookie{Name: fields[5], Value: strings.Join(fields[6:], "\t"), Domain: domain, Path: fields[2], Secure: strings.EqualFold(fields[3], "TRUE"), HTTPOnly: httpOnly}
		if expires > 0 {
			c.Expires = expires
		}
		out = append(out, c)
	}
	if err := sc.Err(); err != nil {
		return nil, BadRequest("netscape cookies: %v", err)
	}
	return out, nil
}

// browserCookie is the superset of fields used by common exporters.
type browserCookie struct {
	Name           string   `json:"name"`
	Value          string   `json:"value"`
	Domain         string   `json:"domain"`
	Path           string   `json:"path"`
	Expires        *float64 `json:"expires"`
	ExpirationDate *float64 `json:"expirationDate"`
	HTTPOnly       bool     `json:"httpOnly"`
	Secure         bool     `json:"secure"`
	Session        bool     `json:"session"`
	SameSite       string   `json:"sameSite"`
	URL            string   `json:"url"`
}

// parseBrowserExport accepts an array of cookies, or an object with a
// "cookies" array (Playwright storage state), in extension export shapes.
func parseBrowserExport(raw json.RawMessage) ([]browser.Cookie, error) {
	var list []browserCookie
	if err := json.Unmarshal(raw, &list); err != nil {
		var wrapped struct {
			Cookies []browserCookie `json:"cookies"`
		}
		if err2 := json.Unmarshal(raw, &wrapped); err2 != nil || wrapped.Cookies == nil {
			return nil, BadRequest("browserExport must be a JSON array of cookies (or an object with a cookies array)")
		}
		list = wrapped.Cookies
	}
	out := make([]browser.Cookie, 0, len(list))
	for i, bc := range list {
		if bc.Name == "" {
			return nil, BadRequest("browserExport[%d]: name is required", i)
		}
		c := browser.Cookie{Name: bc.Name, Value: bc.Value, Domain: bc.Domain, Path: bc.Path, HTTPOnly: bc.HTTPOnly, Secure: bc.Secure, URL: bc.URL}
		if strings.Trim(c.Domain, ".") == "" {
			c.Domain = "" // a dot is no domain; the url, if there is one, says where the cookie lives
		}
		if c.Path == "" && c.URL == "" {
			c.Path = "/"
		}
		switch exp := firstFloat(bc.ExpirationDate, bc.Expires); {
		case exp > 0 && !bc.Session:
			c.Expires = exp
		}
		switch strings.ToLower(strings.TrimSpace(bc.SameSite)) {
		case "strict":
			c.SameSite = "Strict"
		case "lax":
			c.SameSite = "Lax"
		case "none", "no_restriction":
			c.SameSite = "None"
		}
		if c.Domain == "" && c.URL == "" {
			return nil, BadRequest("browserExport[%d]: domain or url is required", i)
		}
		out = append(out, c)
	}
	return out, nil
}

func firstFloat(vals ...*float64) float64 {
	for _, v := range vals {
		if v != nil {
			return *v
		}
	}
	return 0
}
