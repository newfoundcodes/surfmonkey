package browser

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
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

// headerMap reads "Name: value" lines, so that the fuzzer can reach the headers of an entry with a string.
func headerMap(lines string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(lines, "\n") {
		if name, value, ok := strings.Cut(line, ":"); ok {
			out[name] = strings.TrimSpace(value)
		}
	}
	return out
}

// FuzzHARBuild converts a request that the page made into a HAR entry. Everything in the request came from the page
// and from the servers it talked to, so the entry must come out whatever it holds: as JSON that a HAR reader can
// parse, with times that are numbers and with the parts of the request that the format keeps apart kept apart.
func FuzzHARBuild(f *testing.F) {
	f.Add("https://example.com/a?x=1&y=2&=3&z#frag?q=1", "GET", "Document", "Content-Type: text/html\nLocation: /next", "", 200, "OK", "h2", 12.5, int64(1700000000), int64(5), `{"requestTime":1}`, true, "body", false, "", 0, true)
	f.Add("wss://example.com/socket", "GET", "WebSocket", "", "", 101, "Switching Protocols", "", 0.0, int64(0), int64(0), "", false, "", false, "hello", 1, false)
	f.Add("https://example.com/?a=b?c=d&e", "POST", "XHR", "content-type: application/json\nX-A: \u00e9", `{"a":1}`, 0, "", "http/1.1", math.NaN(), int64(-62135596800), int64(0), `not json`, true, "\xff\xfe", true, "\xff", 2, true)
	f.Add("", "", "", "no colon\n:\n: value", "", -1, "", "", math.Inf(1), int64(math.MaxInt64), int64(999999999), "", false, "", false, "", 0, false)
	f.Add("https://example.com/#a&b=c?d", "GET", "Script", "", "", 304, "Not Modified", "", -5.0, int64(253402300800), int64(0), `{"a":`, true, "", false, "", 0, false)
	f.Fuzz(func(t *testing.T, url, method, resourceType, headers, postData string, status int, statusText, protocol string, durationMs float64, sec, nsec int64, timing string, hasBody bool, bodyText string, bodyBase64 bool, framePayload string, opcode int, fromCache bool) {
		e := NetworkEntry{
			RequestID: "r", URL: url, Method: method, ResourceType: resourceType, RequestHeaders: headerMap(headers), ResponseHeaders: headerMap(headers),
			PostData: postData, Status: status, StatusText: statusText, Protocol: protocol, DurationMs: durationMs, FromCache: fromCache,
			StartedAt: time.Unix(sec, nsec), Timing: json.RawMessage(timing), EncodedDataLength: int64(len(bodyText)),
		}
		var body *ResponseBody
		if hasBody {
			body = &ResponseBody{Body: bodyText, Base64: bodyBase64, Size: len(bodyText)}
		}
		frames := []WebSocketFrame{{Direction: "sent", Opcode: opcode, Payload: framePayload, Timestamp: time.Unix(sec, nsec)}, {Direction: "received", Payload: framePayload}}
		entry := harEntryFor(e, body, frames)

		doc, err := json.Marshal(HAR{Log: HARLog{Version: "1.2", Entries: []HAREntry{entry}}})
		if err != nil {
			t.Fatalf("the entry cannot be written as JSON: %v\n%+v", err, e)
		}
		if !json.Valid(doc) {
			t.Fatalf("the document is not valid JSON: %s", doc)
		}
		var back struct {
			Log struct {
				Entries []HAREntry `json:"entries"`
			} `json:"log"`
		}
		if err := json.Unmarshal(doc, &back); err != nil || len(back.Log.Entries) != 1 {
			t.Fatalf("a HAR reader cannot read the document back: %v\n%s", err, doc)
		}
		got := back.Log.Entries[0]

		if got.Time < 0 || math.IsNaN(got.Time) || math.IsInf(got.Time, 0) {
			t.Fatalf("the entry took %v ms", got.Time)
		}
		for name, ms := range got.Timings {
			if math.IsNaN(ms) || math.IsInf(ms, 0) || (ms < 0 && ms != -1) {
				t.Fatalf("timing %s is %v: the format allows -1 for not applicable, and nothing else below zero", name, ms)
			}
		}
		if len(got.Request.Headers) != len(e.RequestHeaders) || len(got.Response.Headers) != len(e.ResponseHeaders) {
			t.Fatalf("headers: %d and %d of %d and %d", len(got.Request.Headers), len(got.Response.Headers), len(e.RequestHeaders), len(e.ResponseHeaders))
		}
		if (got.Request.PostData != nil) != (postData != "") || got.Request.BodySize != len(postData) {
			t.Fatalf("post data %q became %+v with a body size of %d", postData, got.Request.PostData, got.Request.BodySize)
		}
		if isWS := resourceType == "WebSocket"; isWS != (got.ResourceType == "websocket") || isWS != (len(got.WebSocketMessages) == len(frames)) || (!isWS && len(got.WebSocketMessages) != 0) {
			t.Fatalf("resource type %q became %q with %d messages of %d frames", resourceType, got.ResourceType, len(got.WebSocketMessages), len(frames))
		}
		for _, pair := range got.Request.QueryString {
			if strings.ContainsAny(pair.Name+pair.Value, "&#") {
				t.Fatalf("the query of %q was cut in the wrong places: %+v", url, got.Request.QueryString)
			}
		}
		want := 0 // the pairs are the parts of the query that are not empty: what follows the first ? of what comes before a #
		beforeFragment, _, _ := strings.Cut(url, "#")
		if _, query, found := strings.Cut(beforeFragment, "?"); found {
			for _, part := range strings.Split(query, "&") {
				if part != "" {
					want++
				}
			}
		}
		if len(got.Request.QueryString) != want {
			t.Fatalf("the query of %q has %d pairs, not %d: %+v", url, len(got.Request.QueryString), want, got.Request.QueryString)
		}
		if _, err := time.Parse(time.RFC3339Nano, got.StartedDateTime); err != nil && e.StartedAt.Year() >= 0 && e.StartedAt.Year() <= 9999 {
			t.Fatalf("started at %q is not a time: %v", got.StartedDateTime, err)
		}
	})
}
