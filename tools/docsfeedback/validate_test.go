package main

import (
	"strings"
	"testing"
)

func TestCleanPage(t *testing.T) {
	for _, page := range []string{"/", "/guides/pdf/", "/es/getting-started/quick-start/", "/api/endpoints/pdf.html", "/reference/glossary/"} {
		if got, ok := cleanPage(page); !ok || got != page {
			t.Errorf("cleanPage(%q) = %q, %v; want it as it is", page, got, ok)
		}
	}
	for name, page := range map[string]string{
		"empty":        "",
		"no slash":     "guides/pdf/",
		"query":        "/guides/pdf/?utm_source=x",
		"fragment":     "/guides/pdf/#margins",
		"parent":       "/guides/../etc/",
		"double slash": "//example.com/",
		"scheme":       "https://example.com/",
		"space":        "/guides/ pdf/",
		"too long":     "/" + strings.Repeat("a", maxPage),
		"html":         "/<script>/",
	} {
		if got, ok := cleanPage(page); ok {
			t.Errorf("%s: cleanPage(%q) = %q, true; want false", name, page, got)
		}
	}
}

func TestCleanLang(t *testing.T) {
	for in, want := range map[string]string{"": "en", "en": "en", "es": "es", "pt-BR": "pt-BR", "zh-Hans": "zh-Hans"} {
		if got, ok := cleanLang(in); !ok || got != want {
			t.Errorf("cleanLang(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"EN", "english", "e", "en_US", "en-", "en-<b>", "x y"} {
		if got, ok := cleanLang(in); ok {
			t.Errorf("cleanLang(%q) = %q, true; want false", in, got)
		}
	}
}

func TestCleanQuery(t *testing.T) {
	for in, want := range map[string]string{
		"pdf":                    "pdf",
		"  PDF   Margins ":       "pdf margins",
		"waitUntil\tnetworkidle": "waituntil networkidle",
		"port 9876":              "port 9876",
		"rfc 9110":               "rfc 9110",
		"márgenes del pdf":       "márgenes del pdf",
	} {
		if got, ok := cleanQuery(in); !ok || got != want {
			t.Errorf("cleanQuery(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for name, in := range map[string]string{
		"empty":     "",
		"one char":  "a",
		"spaces":    "    ",
		"too long":  strings.Repeat("a b ", maxQuery),
		"control":   "pdf\x00margins",
		"escape":    "pdf\x1bmargins",
		"email":     "me@example.com",
		"number":    "call 5551234567",
		"key":       "sk1234567890abcdefghijkl",
		"jwt":       "eyJhbGciOiJIUzI1NiJ9.e30",
		"url token": "https://x.test/?k=abcdefghij0123456789",
	} {
		if got, ok := cleanQuery(in); ok {
			t.Errorf("%s: cleanQuery(%q) = %q, true; want false", name, in, got)
		}
	}
}

func TestCleanComment(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "",
		"   ":                           "",
		"The margins example is wrong.": "The margins example is wrong.",
		"two\nlines\r\nand\ta tab":      "two\nlines\r\nand\ta tab",
		"  trimmed  ":                   "trimmed",
	} {
		if got, ok := cleanComment(in); !ok || got != want {
			t.Errorf("cleanComment(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := cleanComment(strings.Repeat("é", maxComment+1)); ok {
		t.Error("a comment of more than 500 characters was accepted")
	}
	if got, ok := cleanComment(strings.Repeat("é", maxComment)); !ok || len([]rune(got)) != maxComment {
		t.Error("a comment of 500 characters was refused: the limit is on characters, not bytes")
	}
	if _, ok := cleanComment("bell\x07"); ok {
		t.Error("a control character was accepted")
	}
}

func TestLooksPrivate(t *testing.T) {
	private := []string{
		"write to nathanne@nthnn.dev",
		"my number is 0123456789",
		"4111 1111 1111 1111 is not matched by digits alone but the run below is: 4111111111111111",
		"token abcdefghijklmnop0123456789",
		"ghp_0123456789abcdefghijklmnopqrstuvwxyz",
	}
	for _, text := range private {
		if !looksPrivate(text) {
			t.Errorf("looksPrivate(%q) = false; want true", text)
		}
	}
	plain := []string{
		"the margins example does not say which unit it uses",
		"X-Surfmonkey-Wait-For-Selector has no example",          // a long word, but no digits
		"waitForSelector and waitForFunction",                    // long words, no digits
		"status 429 on /api/v1/pdf after 5 requests",             // short numbers
		"chrome 153.0.8010.12",                                   // dots and digits, but short tokens
		"set server.port to 9876 and restart",                    // a port
		"the at sign @ alone and an @mention are not an address", // not an address
	}
	for _, text := range plain {
		if looksPrivate(text) {
			t.Errorf("looksPrivate(%q) = true; want false", text)
		}
	}
}
