package browser

import (
	"encoding/json"
	"testing"
)

func FuzzGlobMatch(f *testing.F) {
	f.Add("*://*.example.com/*", "https://a.example.com/x")
	f.Add("*", "")
	f.Add("a?c", "abc")
	f.Add("**", "anything")
	f.Add("a*b*c", "aXbYc")
	f.Fuzz(func(t *testing.T, pattern, s string) {
		_ = globMatch(pattern, s)
		_ = globMatchPath(pattern, s)
	})
}

func FuzzParseShortcut(f *testing.F) {
	for _, s := range []string{"Enter", "Control+a", "Shift+Tab", "Control++", "+", "", "Meta+Shift+ArrowDown", "x+y+z", "ctrl+", "F13"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		mods, key, err := parseShortcut(s)
		if err == nil && key == "" {
			t.Fatalf("empty key accepted for %q", s)
		}
		_ = mods
		_ = keyParams(key, mods)
	})
}

func FuzzImageSize(f *testing.F) {
	f.Add([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0x0D, 'I', 'H', 'D', 'R', 0, 0, 0, 10, 0, 0, 0, 20})
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 0x11, 8, 0, 20, 0, 10})
	f.Add([]byte("RIFF\x00\x00\x00\x00WEBPVP8 \x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		w, h := imageSize(data)
		if w < 0 || h < 0 {
			t.Fatal("negative size")
		}
	})
}

func FuzzParseLength(f *testing.F) {
	for _, s := range []string{"1in", "2.5cm", "10mm", "96px", "72pt", "", " 3 in ", "abc", "-1in", "1e9cm"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := parseLength(s)
		if err == nil && v < 0 {
			t.Fatalf("negative length accepted: %q", s)
		}
	})
}

func FuzzWrapUserExpression(f *testing.F) {
	for _, s := range []string{"1+1", "() => 1", "async function(){}", "(a, b) => a", "const x = 1; return x", "", "((", "function f() {}"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := wrapUserExpression(s)
		if out == "" {
			t.Fatal("empty wrap")
		}
		_ = looksLikeFunction(s)
	})
}

func FuzzJSCallArgs(f *testing.F) {
	f.Add(`{"selector":"a"}`)
	f.Add(`" "`)
	f.Add(`[1,2,3]`)
	f.Add(`null`)
	f.Fuzz(func(t *testing.T, raw string) {
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return
		}
		expr, err := jsCall(jsQuery, v)
		if err != nil {
			t.Fatal(err)
		}
		if len(expr) == 0 {
			t.Fatal("empty expression")
		}
	})
}

func FuzzValidateRule(f *testing.F) {
	f.Add("block", "*", "BlockedByClient", 0)
	f.Add("fulfill", "*/api", "", 200)
	f.Add("delay", "", "", 0)
	f.Add("", "", "", 0)
	f.Fuzz(func(t *testing.T, action, pattern, reason string, status int) {
		r := InterceptRule{Action: action, URLPattern: pattern, ErrorReason: reason, Status: status, ResourceTypes: []string{"image", "xhr"}, Methods: []string{"get"}}
		if err := validateRule(&r); err != nil {
			return
		}
		switch r.Action {
		case "block", "fulfill", "modify", "continue", "delay":
		default:
			t.Fatalf("invalid action accepted: %q", r.Action)
		}
	})
}

func FuzzNormaliseWaitUntil(f *testing.F) {
	for _, s := range []string{"load", "networkidle", "NONE", "domcontentloaded", "x", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = normaliseWaitUntil(s)
	})
}
