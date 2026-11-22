package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func findTool(t *testing.T, name string) *Tool {
	t.Helper()
	for _, tool := range DefaultTools() {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("no tool %q", name)
	return nil
}

type answerFunc func(path string, body map[string]any) (*Response, error)

// runTool calls a tool with the default limits and a fake API.
func runTool(t *testing.T, name string, args map[string]any, answer answerFunc) (*Result, *fakeCaller) {
	t.Helper()
	return runToolWith(t, name, DefaultLimits(), args, answer)
}

func runToolWith(t *testing.T, name string, limits Limits, args map[string]any, answer answerFunc) (*Result, *fakeCaller) {
	t.Helper()
	f := &fakeCaller{answer: func(_ context.Context, path string, body map[string]any) (*Response, error) {
		return answer(path, body)
	}}
	res := findTool(t, name).Call(context.Background(), &Env{Caller: f, Limits: limits}, args)
	if res == nil {
		t.Fatalf("%s returned no result", name)
	}
	return res, f
}

// parts splits the content of a result into its texts and its images.
func parts(t *testing.T, res *Result) (texts []string, images []imageContent) {
	t.Helper()
	for _, c := range res.Content {
		switch v := c.(type) {
		case textContent:
			texts = append(texts, v.Text)
		case imageContent:
			images = append(images, v)
		default:
			t.Fatalf("unexpected content %T", c)
		}
	}
	return texts, images
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// capture is a capture envelope as the API answers it.
func capture(data, contentType string, width, height, size int) map[string]any {
	return map[string]any{"data": data, "contentType": contentType, "extension": "png", "width": width, "height": height, "size": size, "durationMs": 12}
}

func nav(url, title string, status int) map[string]any {
	return map[string]any{"url": url, "title": title, "status": status, "durationMs": 5}
}

func TestScreenshotRequest(t *testing.T) {
	_, f := runTool(t, "screenshot", map[string]any{
		"url":      "https://example.test/",
		"fullPage": true,
		"viewport": `{"width": 390, "height": 844}`, // a model sometimes passes an object as a string
		"device":   nil,                             // null means not given
		"format":   "webp",
		"options":  map[string]any{"cookies": []any{map[string]any{"name": "a", "value": "b"}}, "format": "png", "encoding": "binary", "hideSelectors": []any{".banner"}},
	}, func(string, map[string]any) (*Response, error) {
		return json200(capture(b64("x"), "image/webp", 390, 844, 1))
	})
	call := f.last(t)
	if call.Method != "POST" || call.Path != "/api/v1/screenshot" {
		t.Errorf("request = %s %s", call.Method, call.Path)
	}
	body := call.Body
	if body["url"] != "https://example.test/" || body["fullPage"] != true {
		t.Errorf("body = %v", body)
	}
	if body["format"] != "webp" {
		t.Errorf("format = %v: an argument given directly wins over options", body["format"])
	}
	if body["encoding"] != "json" {
		t.Errorf("encoding = %v: the tool needs the JSON envelope to get the size and the type of the image", body["encoding"])
	}
	if vp, _ := body["viewport"].(map[string]any); vp["width"] != float64(390) || vp["height"] != float64(844) {
		t.Errorf("viewport = %v", body["viewport"])
	}
	if _, ok := body["device"]; ok {
		t.Errorf("a null argument was sent: %v", body)
	}
	if cookies, _ := body["cookies"].([]any); len(cookies) != 1 {
		t.Errorf("the fields of options were not sent: %v", body)
	}
	if hide, _ := body["hideSelectors"].([]any); len(hide) != 1 {
		t.Errorf("hideSelectors = %v", body["hideSelectors"])
	}
	if _, ok := body["options"]; ok {
		t.Error("the options object itself was sent")
	}
}

func TestScreenshotResult(t *testing.T) {
	env := capture(b64("PNGDATA"), "image/png", 1280, 800, 7)
	env["url"] = "https://example.test/final"
	env["title"] = "Final"
	env["navigation"] = nav("https://example.test/start", "Start", 200)
	res, _ := runTool(t, "screenshot", map[string]any{"url": "https://example.test/start"}, func(string, map[string]any) (*Response, error) { return json200(env) })
	if res.IsError {
		t.Fatalf("result = %+v", res)
	}
	texts, images := parts(t, res)
	if len(texts) != 1 || len(images) != 1 {
		t.Fatalf("content = %d texts, %d images", len(texts), len(images))
	}
	for _, want := range []string{"https://example.test/final", `title "Final"`, "HTTP 200", "1280×800 px", "7 bytes"} {
		if !strings.Contains(texts[0], want) {
			t.Errorf("the note %q does not say %q", texts[0], want)
		}
	}
	if images[0].Type != "image" || images[0].MIMEType != "image/png" || images[0].Data != b64("PNGDATA") {
		t.Errorf("image = %+v", images[0])
	}
}

func TestScreenshotLimits(t *testing.T) {
	big := strings.Repeat("A", 8<<20) // valid base64, 6 MiB of image
	cases := []struct {
		name   string
		env    map[string]any
		limits Limits
		want   []string // in the refusal, empty when the image is returned
	}{
		{"fits", capture(b64("x"), "image/png", 1280, 800, 1), DefaultLimits(), nil},
		{"too wide", capture(b64("x"), "image/png", 9000, 800, 1), DefaultLimits(), []string{"9000×800 px is more than 8000 px on a side"}},
		{"too tall", capture(b64("x"), "image/png", 1280, 30000, 1), DefaultLimits(), []string{"1280×30000 px is more than 8000 px on a side", "fullPage"}},
		{"too heavy", capture(b64("x"), "image/png", 100, 100, 6<<20), DefaultLimits(), []string{"6.0 MiB is more than 5.0 MiB", "selector", "jpeg"}},
		{"both", capture(b64("x"), "image/png", 9000, 9000, 6<<20), DefaultLimits(), []string{"is more than 8000 px on a side and 6.0 MiB is more than 5.0 MiB"}},
		{"size from the data", map[string]any{"data": big, "contentType": "image/png", "width": 100, "height": 100}, DefaultLimits(), []string{"6.0 MiB"}},
		{"no limits", capture(b64("x"), "image/png", 20000, 20000, 50<<20), Limits{}, nil},
		{"a lower limit", capture(b64("x"), "image/png", 100, 100, 2048), Limits{MaxImageBytes: 1024}, []string{"2 KiB is more than 1 KiB"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := tc.env
			env["navigation"] = nav("https://example.test/", "Example", 200)
			res, _ := runToolWith(t, "screenshot", tc.limits, map[string]any{"url": "https://example.test/"}, func(string, map[string]any) (*Response, error) { return json200(env) })
			texts, images := parts(t, res)
			if len(tc.want) == 0 {
				if res.IsError || len(images) != 1 {
					t.Errorf("the image was refused: %v", texts)
				}
				return
			}
			if !res.IsError || len(images) != 0 || len(texts) != 1 {
				t.Fatalf("the image was returned: error=%v images=%d", res.IsError, len(images))
			}
			for _, want := range append(tc.want, "The page loaded", "https://example.test/") {
				if !strings.Contains(texts[0], want) {
					t.Errorf("the message %q does not say %q", texts[0], want)
				}
			}
		})
	}
}

func TestScreenshotWithoutAnImage(t *testing.T) {
	for _, body := range []string{`{}`, `{"width": 1}`, `not json`, `[]`} {
		res, _ := runTool(t, "screenshot", map[string]any{"url": "https://example.test/"}, func(string, map[string]any) (*Response, error) {
			return &Response{Status: 200, Header: http.Header{}, Body: []byte(body)}, nil
		})
		texts, images := parts(t, res)
		if !res.IsError || len(images) != 0 || len(texts) != 1 || !strings.Contains(texts[0], "did not return an image") {
			t.Errorf("body %q: result = %+v", body, res)
		}
	}
}

func TestProblemResult(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header http.Header
		body   string
		want   []string
		not    []string
	}{
		{"url denied", 403, nil, `{"code":"url_denied","detail":"host 127.0.0.1 is not allowed","status":403,"runbook":"https://docs.test/runbook#url_denied"}`,
			[]string{"url_denied: host 127.0.0.1 is not allowed (HTTP 403)", "URL policy", "--profile development", "More: https://docs.test/runbook#url_denied"}, nil},
		{"unauthorized", 401, nil, `{"code":"unauthorized","detail":"missing credentials","status":401}`,
			[]string{"unauthorized: missing credentials (HTTP 401)", "SURFMONKEY_API_KEY", "--key"}, []string{"More:"}},
		{"evaluate disabled", 400, nil, `{"code":"evaluate_disabled","detail":"evaluate is disabled","status":400}`,
			[]string{"evaluate_disabled", "disableEvaluate"}, nil},
		{"timeout by code", 408, nil, `{"code":"timeout","detail":"navigation timed out","status":408}`,
			[]string{"timeout: navigation timed out", "domcontentloaded", "waitForSelector"}, nil},
		{"timeout by status", 504, nil, `{"code":"navigation_failed","detail":"net::ERR_TIMED_OUT","status":504}`,
			[]string{"navigation_failed", "domcontentloaded"}, nil},
		{"rate limited", 429, http.Header{"Retry-After": []string{"7"}}, `{"code":"rate_limited","detail":"slow down","status":429}`,
			[]string{"rate_limited: slow down (HTTP 429)", "try again in 7 seconds"}, nil},
		{"rate limited without a time", 429, nil, `{"code":"rate_limited","status":429}`,
			[]string{"rate_limited (HTTP 429)", "wait a moment"}, nil},
		{"busy", 503, nil, `{"code":"shutting_down","detail":"draining","status":503}`,
			[]string{"shutting_down: draining", "busy or shutting down"}, nil},
		{"a plain error", 400, nil, `{"code":"invalid_argument","detail":"json: unknown field \"wait_until\"","status":400}`,
			[]string{`invalid_argument: json: unknown field "wait_until" (HTTP 400)`}, []string{"More:", "URL policy"}},
		{"only a detail", 500, nil, `{"detail":"it broke","status":500}`,
			[]string{"it broke (HTTP 500)"}, nil},
		{"not an error document", 502, nil, `<html><body>Bad gateway</body></html>`,
			[]string{"The Surfmonkey server answered HTTP 502: <html><body>Bad gateway</body></html>"}, nil},
		{"a long body", 502, nil, strings.Repeat("x", 900),
			[]string{"HTTP 502: " + strings.Repeat("x", 500) + "…"}, []string{strings.Repeat("x", 501)}},
		{"an empty body", 502, nil, ``,
			[]string{"HTTP 502: Bad Gateway"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := tc.header
			if h == nil {
				h = http.Header{}
			}
			res := problemResult(&Response{Status: tc.status, Header: h, Body: []byte(tc.body)})
			texts, images := parts(t, res)
			if !res.IsError || len(images) != 0 || len(texts) != 1 {
				t.Fatalf("result = %+v", res)
			}
			for _, want := range tc.want {
				if !strings.Contains(texts[0], want) {
					t.Errorf("the message %q does not say %q", texts[0], want)
				}
			}
			for _, not := range tc.not {
				if strings.Contains(texts[0], not) {
					t.Errorf("the message %q says %q", texts[0], not)
				}
			}
		})
	}
}

func TestEveryToolReportsAnApiError(t *testing.T) {
	denied := func(string, map[string]any) (*Response, error) {
		return problemResponse(403, "url_denied", "private network")
	}
	args := map[string]map[string]any{
		"screenshot": {"url": "http://10.0.0.1/"},
		"page_text":  {"url": "http://10.0.0.1/"},
		"extract":    {"url": "http://10.0.0.1/", "fields": []any{map[string]any{"name": "t"}}},
		"automate":   {"url": "http://10.0.0.1/", "steps": []any{map[string]any{"type": "text"}}},
	}
	for _, tool := range DefaultTools() {
		res, _ := runTool(t, tool.Name, args[tool.Name], denied)
		texts, _ := parts(t, res)
		if !res.IsError || len(texts) != 1 || !strings.Contains(texts[0], "url_denied") || !strings.Contains(texts[0], "URL policy") {
			t.Errorf("%s: result = %+v", tool.Name, res)
		}
	}
}

func TestPageText(t *testing.T) {
	res, f := runTool(t, "page_text", map[string]any{
		"url":      "https://example.test/",
		"selector": "article",
		"options":  map[string]any{"headers": map[string]any{"X-A": "1"}},
	}, func(string, map[string]any) (*Response, error) {
		return json200(map[string]any{"content": "héllo wörld", "length": 13, "meta": map[string]any{"navigation": nav("https://example.test/", "Example", 200)}})
	})
	call := f.last(t)
	if call.Path != "/api/v1/text" || call.Body["selector"] != "article" {
		t.Errorf("request = %+v", call)
	}
	if h, _ := call.Body["headers"].(map[string]any); h["X-A"] != "1" {
		t.Errorf("body = %v", call.Body)
	}
	texts, images := parts(t, res)
	if res.IsError || len(images) != 0 || len(texts) != 2 {
		t.Fatalf("result = %+v", res)
	}
	for _, want := range []string{`Text of https://example.test/ (title "Example", HTTP 200)`, "11 characters", "untrusted"} {
		if !strings.Contains(texts[0], want) {
			t.Errorf("the header %q does not say %q", texts[0], want)
		}
	}
	if texts[1] != "héllo wörld" {
		t.Errorf("text = %q", texts[1])
	}
}

func TestPageTextEmpty(t *testing.T) {
	for _, content := range []string{"", "   \n\t "} {
		res, _ := runTool(t, "page_text", map[string]any{"url": "https://example.test/"}, func(string, map[string]any) (*Response, error) {
			return json200(map[string]any{"content": content, "length": len(content), "meta": map[string]any{}})
		})
		texts, _ := parts(t, res)
		if res.IsError || len(texts) != 2 || !strings.Contains(texts[1], "no visible text") {
			t.Errorf("content %q: result = %+v", content, texts)
		}
		if !strings.Contains(texts[0], "the page") {
			t.Errorf("a header without navigation details: %q", texts[0])
		}
	}
}

func TestPageTextTruncation(t *testing.T) {
	content := strings.Repeat("é", 100_000) // 200,000 bytes
	res, _ := runTool(t, "page_text", map[string]any{"url": "https://example.test/"}, func(string, map[string]any) (*Response, error) {
		return json200(map[string]any{"content": content, "length": len(content), "meta": map[string]any{}})
	})
	texts, _ := parts(t, res)
	if res.IsError || len(texts) != 2 {
		t.Fatalf("result = %+v", res)
	}
	if !utf8.ValidString(texts[1]) {
		t.Error("the text was cut in the middle of a character")
	}
	for _, want := range []string{"[Cut: this is the first 100000 of 200000 bytes.", "selector"} {
		if !strings.Contains(texts[1], want) {
			t.Errorf("the text does not say %q", want)
		}
	}
	if len(texts[1]) > 100_000+300 {
		t.Errorf("the text is %d bytes", len(texts[1]))
	}

	// An odd limit falls inside a character: the cut moves back to its start.
	res, _ = runToolWith(t, "page_text", Limits{MaxTextBytes: 5}, map[string]any{"url": "https://example.test/"}, func(string, map[string]any) (*Response, error) {
		return json200(map[string]any{"content": "ééé", "length": 6, "meta": map[string]any{}})
	})
	texts, _ = parts(t, res)
	if !strings.HasPrefix(texts[1], "éé\n\n[Cut: this is the first 4 of 6 bytes.") || !utf8.ValidString(texts[1]) {
		t.Errorf("text = %q", texts[1])
	}

	// No limit, no cut.
	res, _ = runToolWith(t, "page_text", Limits{}, map[string]any{"url": "https://example.test/"}, func(string, map[string]any) (*Response, error) {
		return json200(map[string]any{"content": content, "length": len(content), "meta": map[string]any{}})
	})
	if texts, _ = parts(t, res); texts[1] != content {
		t.Error("the text was cut though there is no limit")
	}
}

func TestExtract(t *testing.T) {
	items := []any{
		map[string]any{"title": "A <b>&", "price": json.Number("12345678901234567890")},
		map[string]any{"title": "B", "price": nil},
	}
	res, f := runTool(t, "extract", map[string]any{
		"url":    "https://example.test/",
		"root":   "li",
		"fields": `[{"name":"title","selector":"h2"},{"name":"href","selector":"a","attribute":"href"}]`,
		"limit":  json.Number("2"),
	}, func(string, map[string]any) (*Response, error) {
		return json200(map[string]any{"total": 5, "count": 2, "items": items, "meta": map[string]any{"navigation": nav("https://example.test/", "Example", 200)}})
	})
	call := f.last(t)
	if call.Path != "/api/v1/extract" || call.Body["root"] != "li" || call.Body["limit"] != float64(2) {
		t.Errorf("request = %+v", call)
	}
	fields, _ := call.Body["fields"].([]any)
	if len(fields) != 2 || fields[1].(map[string]any)["attribute"] != "href" {
		t.Errorf("fields = %v: a JSON string must be turned into the array it holds", call.Body["fields"])
	}
	texts, _ := parts(t, res)
	if res.IsError || len(texts) != 2 {
		t.Fatalf("result = %+v", res)
	}
	for _, want := range []string{"Records from https://example.test/", "2 of 5 items", "untrusted"} {
		if !strings.Contains(texts[0], want) {
			t.Errorf("the header %q does not say %q", texts[0], want)
		}
	}
	if strings.Contains(texts[0], "Nothing matched") {
		t.Error("the header says nothing matched")
	}
	for _, want := range []string{`"total":5`, `"count":2`, `"title":"A <b>&"`, `"price":12345678901234567890`} {
		if !strings.Contains(texts[1], want) {
			t.Errorf("the records %q do not contain %s", texts[1], want)
		}
	}
}

func TestExtractNothingMatched(t *testing.T) {
	for _, raw := range []string{`{"total":0,"count":0,"items":null,"meta":{}}`, `{"total":0,"count":0,"meta":{}}`, `{"total":0,"count":0,"items":[],"meta":{}}`} {
		res, _ := runTool(t, "extract", map[string]any{"url": "https://example.test/", "fields": []any{map[string]any{"name": "t"}}}, func(string, map[string]any) (*Response, error) {
			return &Response{Status: 200, Header: http.Header{}, Body: []byte(raw)}, nil
		})
		texts, _ := parts(t, res)
		if res.IsError || len(texts) != 2 {
			t.Fatalf("%s: result = %+v", raw, res)
		}
		if !strings.Contains(texts[0], "Nothing matched") || !strings.Contains(texts[0], "root and the selectors") {
			t.Errorf("%s: header = %q", raw, texts[0])
		}
		if texts[1] != `{"total":0,"count":0,"items":[]}` {
			t.Errorf("%s: records = %s, want an empty list", raw, texts[1])
		}
	}
}

func TestExtractTruncation(t *testing.T) {
	var items []any
	for i := 0; i < 5000; i++ {
		items = append(items, map[string]any{"text": strings.Repeat("word ", 10)})
	}
	res, _ := runTool(t, "extract", map[string]any{"url": "https://example.test/", "fields": []any{map[string]any{"name": "text"}}}, func(string, map[string]any) (*Response, error) {
		return json200(map[string]any{"total": 5000, "count": 5000, "items": items, "meta": map[string]any{}})
	})
	texts, _ := parts(t, res)
	if len(texts) != 2 || !strings.Contains(texts[1], "[Cut:") || !strings.Contains(texts[1], "limit") {
		t.Errorf("the records were not cut: %d bytes", len(texts[1]))
	}
}

func TestAutomateRequest(t *testing.T) {
	cases := []struct {
		name  string
		args  map[string]any
		check func(t *testing.T, body map[string]any)
	}{
		{"steps as a string", map[string]any{"url": "https://example.test/", "steps": `[{"type":"click","selector":"a"}]`}, func(t *testing.T, body map[string]any) {
			steps, _ := body["steps"].([]any)
			if len(steps) != 1 || steps[0].(map[string]any)["type"] != "click" {
				t.Errorf("steps = %v", body["steps"])
			}
		}},
		{"final screenshot", map[string]any{"url": "https://example.test/", "steps": []any{map[string]any{"type": "text"}}, "finalScreenshot": true}, func(t *testing.T, body map[string]any) {
			if shot, ok := body["finalScreenshot"].(map[string]any); !ok || len(shot) != 0 {
				t.Errorf("finalScreenshot = %v, want {} (the API takes the options of a screenshot)", body["finalScreenshot"])
			}
		}},
		{"no final screenshot", map[string]any{"url": "https://example.test/", "steps": []any{map[string]any{"type": "text"}}, "finalScreenshot": false}, func(t *testing.T, body map[string]any) {
			if _, ok := body["finalScreenshot"]; ok {
				t.Errorf("finalScreenshot = %v, want none", body["finalScreenshot"])
			}
		}},
		{"final screenshot with options", map[string]any{"url": "https://example.test/", "steps": []any{map[string]any{"type": "text"}}, "options": map[string]any{"finalScreenshot": map[string]any{"fullPage": true}}}, func(t *testing.T, body map[string]any) {
			if shot, _ := body["finalScreenshot"].(map[string]any); shot["fullPage"] != true {
				t.Errorf("finalScreenshot = %v", body["finalScreenshot"])
			}
		}},
		{"stop on error", map[string]any{"url": "https://example.test/", "steps": []any{map[string]any{"type": "text"}}, "stopOnError": false, "html": nil}, func(t *testing.T, body map[string]any) {
			if v, ok := body["stopOnError"]; !ok || v != false {
				t.Errorf("stopOnError = %v: false is a value, not an absent argument", v)
			}
			if _, ok := body["html"]; ok {
				t.Error("a null html was sent")
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, f := runTool(t, "automate", tc.args, func(string, map[string]any) (*Response, error) {
				return json200(map[string]any{"ok": true, "steps": []any{}, "durationMs": 1})
			})
			if call := f.last(t); call.Path != "/api/v1/automate" {
				t.Errorf("path = %s", call.Path)
			} else {
				tc.check(t, call.Body)
			}
		})
	}
}

func TestAutomateSuccess(t *testing.T) {
	shot := capture(b64("STEPSHOT"), "image/png", 800, 600, 8)
	final := capture(b64("FINALSHOT"), "image/png", 1280, 800, 9)
	res, _ := runTool(t, "automate", map[string]any{
		"url":             "https://example.test/",
		"steps":           []any{map[string]any{"type": "text"}},
		"finalScreenshot": true,
	}, func(string, map[string]any) (*Response, error) {
		return json200(map[string]any{
			"ok":         true,
			"finalUrl":   "https://example.test/done",
			"durationMs": 321,
			"navigation": nav("https://example.test/", "Example", 200),
			"steps": []any{
				map[string]any{"index": 0, "type": "text", "ok": true, "durationMs": 3, "result": map[string]any{"text": "A <b> & \"quoted\"", "big": json.Number("12345678901234567890")}},
				map[string]any{"index": 1, "type": "screenshot", "name": "the form", "ok": true, "durationMs": 40, "result": shot},
				map[string]any{"index": 2, "type": "links", "ok": true, "durationMs": 4, "result": []any{map[string]any{"href": "https://example.test/a"}}},
			},
			"screenshot": final,
		})
	})
	if res.IsError {
		t.Fatalf("result = %+v", res)
	}
	texts, images := parts(t, res)
	if len(texts) != 2 || len(images) != 2 {
		t.Fatalf("content = %d texts, %d images", len(texts), len(images))
	}
	if want := "The script ran: 3 steps, ending on https://example.test/done."; !strings.HasPrefix(texts[0], want) || !strings.Contains(texts[0], "untrusted") {
		t.Errorf("header = %q", texts[0])
	}
	if images[0].Data != b64("STEPSHOT") || images[1].Data != b64("FINALSHOT") {
		t.Errorf("the images are in the wrong order: the steps come first, then the final screenshot")
	}
	doc := texts[1]
	for _, want := range []string{`"ok":true`, `"url":"https://example.test/done"`, `"status":200`, `"durationMs":321`,
		`"text":"A <b> & \"quoted\""`, `"big":12345678901234567890`, `"name":"the form"`,
		`"image":"returned as image 1"`, `"finalScreenshot":{`, `"image":"returned as image 2"`, `"href":"https://example.test/a"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document does not contain %s:\n%s", want, doc)
		}
	}
	for _, not := range []string{b64("STEPSHOT"), b64("FINALSHOT"), `"data"`} {
		if strings.Contains(doc, not) {
			t.Errorf("the document contains the image data (%s) that is returned as an image", not)
		}
	}
}

func TestAutomateFailedStep(t *testing.T) {
	body := map[string]any{
		"ok": false, "finalUrl": "https://example.test/login", "durationMs": 99,
		"navigation": nav("https://example.test/login", "Login", 200),
		"steps": []any{
			map[string]any{"index": 0, "type": "fill", "ok": true, "durationMs": 3},
			map[string]any{"index": 1, "type": "click", "ok": false, "durationMs": 30000, "error": map[string]any{"code": "selector_timeout", "detail": `no element matches "text=Sign in"`, "status": 504, "title": "Timeout", "type": "x"}},
			map[string]any{"index": 2, "type": "text", "ok": false, "skipped": true, "durationMs": 0},
		},
	}
	for _, status := range []int{422, 504} {
		res, _ := runTool(t, "automate", map[string]any{"url": "https://example.test/login", "steps": []any{map[string]any{"type": "fill"}}}, func(string, map[string]any) (*Response, error) {
			b, _ := marshal(body)
			return &Response{Status: status, Header: http.Header{}, Body: b}, nil
		})
		texts, _ := parts(t, res)
		if !res.IsError || len(texts) != 2 {
			t.Fatalf("HTTP %d: result = %+v", status, res)
		}
		want := `The script stopped at step 1 (click): selector_timeout: no element matches "text=Sign in". The steps after it did not run.`
		if !strings.HasPrefix(texts[0], want) {
			t.Errorf("HTTP %d: header = %q", status, texts[0])
		}
		for _, w := range []string{`"ok":false`, `"skipped":true`, `"code":"selector_timeout"`, `"index":2`} {
			if !strings.Contains(texts[1], w) {
				t.Errorf("HTTP %d: the document does not contain %s", status, w)
			}
		}
	}
}

func TestAutomateErrorWithoutSteps(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
		want   string
	}{{400, "invalid_argument", "invalid_argument: bad (HTTP 400)"}, {403, "url_denied", "URL policy"}, {401, "unauthorized", "SURFMONKEY_API_KEY"}} {
		res, _ := runTool(t, "automate", map[string]any{"url": "http://10.0.0.1/", "steps": []any{map[string]any{"type": "text"}}}, func(string, map[string]any) (*Response, error) {
			return problemResponse(tc.status, tc.code, "bad")
		})
		texts, _ := parts(t, res)
		if !res.IsError || len(texts) != 1 || !strings.Contains(texts[0], tc.want) {
			t.Errorf("HTTP %d: result = %+v", tc.status, texts)
		}
	}
}

func TestAutomateImageRules(t *testing.T) {
	step := func(i int, cap map[string]any) map[string]any {
		return map[string]any{"index": i, "type": "screenshot", "ok": true, "durationMs": 1, "result": cap}
	}
	// The two that are not returned for their own reasons come first: once
	// the images are at their number the answer is always that.
	steps := []any{
		step(100, capture(b64("wide"), "image/png", 9000, 100, 4)),
		step(101, capture(b64("%PDF"), "application/pdf", 0, 0, 4)),
	}
	for i := 0; i < maxImages+2; i++ {
		steps = append(steps, step(i, capture(b64(fmt.Sprint("img", i)), "image/png", 100, 100, 5)))
	}
	res, _ := runTool(t, "automate", map[string]any{"url": "https://example.test/", "steps": []any{map[string]any{"type": "screenshot"}}}, func(string, map[string]any) (*Response, error) {
		return json200(map[string]any{"ok": true, "steps": steps, "durationMs": 1})
	})
	texts, images := parts(t, res)
	if len(images) != maxImages {
		t.Errorf("%d images returned, want %d at most", len(images), maxImages)
	}
	doc := texts[1]
	for _, want := range []string{
		fmt.Sprintf("a call returns at most %d images", maxImages),
		"9000×100 px is more than 8000 px on a side",
		"application/pdf content (4 bytes) is not returned through MCP",
		"Ask for less",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document does not say %q", want)
		}
	}
	if strings.Contains(doc, b64("%PDF")) || strings.Contains(doc, b64("wide")) {
		t.Error("the data of an image that was not returned is in the document")
	}
}

func TestAutomateHeaders(t *testing.T) {
	steps := []automateStep{{Index: 0, Type: "fill", OK: true}, {Index: 1, Type: "click", OK: false}}
	cases := []struct {
		name  string
		nav   *navigation
		final string
		ok    bool
		steps []automateStep
		want  string
	}{
		{"ok with a final url", nil, "https://a.test/z", true, steps, "The script ran: 2 steps, ending on https://a.test/z."},
		{"ok with the navigation only", &navigation{URL: "https://a.test/n"}, "", true, steps, "ending on https://a.test/n."},
		{"failed with an error", nil, "", false, []automateStep{{Index: 0, Type: "fill", OK: true}, {Index: 1, Type: "click", Error: &problem{Code: "c", Detail: "d"}}}, "stopped at step 1 (click): c: d."},
		{"failed without an error", nil, "", false, []automateStep{{Index: 3, Type: "wait"}}, "stopped at step 3 (wait): failed."},
		{"failed without a failed step", nil, "", false, []automateStep{{Index: 0, Type: "fill", OK: true}}, "The script did not finish."},
		{"skipped steps are not the failure", nil, "", false, []automateStep{{Index: 0, Type: "fill", Skipped: true}, {Index: 1, Type: "click"}}, "stopped at step 1 (click)"},
	}
	for _, tc := range cases {
		if got := automateHeader(tc.nav, tc.final, tc.ok, tc.steps); !strings.Contains(got, tc.want) || !strings.Contains(got, "untrusted") {
			t.Errorf("%s: header = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAutomateAnswerThatCannotBeRead(t *testing.T) {
	res, _ := runTool(t, "automate", map[string]any{"url": "https://example.test/", "steps": []any{map[string]any{"type": "text"}}}, func(string, map[string]any) (*Response, error) {
		return &Response{Status: 200, Header: http.Header{}, Body: []byte("<html>")}, nil
	})
	texts, _ := parts(t, res)
	if !res.IsError || len(texts) != 1 || !strings.Contains(texts[0], "could not be read") {
		t.Errorf("result = %+v", texts)
	}
}

func TestCallerFailures(t *testing.T) {
	boom := func(string, map[string]any) (*Response, error) {
		return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
	}
	res, _ := runTool(t, "page_text", map[string]any{"url": "https://example.test/"}, boom)
	if texts, _ := parts(t, res); !res.IsError || len(texts) != 1 || !strings.Contains(texts[0], "Surfmonkey could not be reached") || !strings.Contains(texts[0], "connection refused") {
		t.Errorf("result = %+v", texts)
	}

	// The context says why the call stopped.
	f := &fakeCaller{answer: func(ctx context.Context, _ string, _ map[string]any) (*Response, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	res = findTool(t, "page_text").Call(ctx, &Env{Caller: f, Limits: DefaultLimits()}, map[string]any{"url": "https://example.test/"})
	if texts, _ := parts(t, res); !res.IsError || !strings.Contains(texts[0], "time limit") {
		t.Errorf("deadline: result = %+v", texts)
	}
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	res = findTool(t, "page_text").Call(ctx, &Env{Caller: f, Limits: DefaultLimits()}, map[string]any{"url": "https://example.test/"})
	if texts, _ := parts(t, res); !res.IsError || !strings.Contains(texts[0], "cancelled") {
		t.Errorf("cancel: result = %+v", texts)
	}
}

// A server behind a balancer that sends http to https answers with a
// redirect. The bridge does not follow it, and the agent is told where it
// points instead of being told that the answer could not be read.
func TestRedirectIsExplained(t *testing.T) {
	redirect := func(location string) func(string, map[string]any) (*Response, error) {
		return func(string, map[string]any) (*Response, error) {
			h := http.Header{}
			if location != "" {
				h.Set("Location", location)
			}
			return &Response{Status: http.StatusMovedPermanently, Header: h}, nil
		}
	}
	args := map[string]map[string]any{
		"screenshot": {"url": "https://example.test/"},
		"page_text":  {"url": "https://example.test/"},
		"extract":    {"url": "https://example.test/", "fields": []any{map[string]any{"name": "t"}}},
		"automate":   {"url": "https://example.test/", "steps": []any{map[string]any{"type": "text"}}},
	}
	for _, tool := range DefaultTools() {
		res, _ := runTool(t, tool.Name, args[tool.Name], redirect("https://render.example.com/"))
		texts, _ := parts(t, res)
		if !res.IsError || len(texts) != 1 {
			t.Fatalf("%s: result = %+v", tool.Name, res)
		}
		for _, want := range []string{"redirect (HTTP 301 to https://render.example.com/)", "--url", "not followed"} {
			if !strings.Contains(texts[0], want) {
				t.Errorf("%s: the message %q does not say %q", tool.Name, texts[0], want)
			}
		}
	}

	// Without a Location, and with one that is very long or not text.
	res, _ := runTool(t, "page_text", map[string]any{"url": "https://example.test/"}, redirect(""))
	if texts, _ := parts(t, res); !res.IsError || !strings.Contains(texts[0], "redirect (HTTP 301)") {
		t.Errorf("no location: result = %+v", texts)
	}
	res, _ = runTool(t, "page_text", map[string]any{"url": "https://example.test/"}, redirect("https://example.test/"+strings.Repeat("é", 400)))
	texts, _ := parts(t, res)
	if !res.IsError || len(texts[0]) > 700 || !strings.Contains(texts[0], "…") || !utf8.ValidString(texts[0]) {
		t.Errorf("long location: %d bytes, valid %v: %q", len(texts[0]), utf8.ValidString(texts[0]), texts[0])
	}
}

func TestRequestBodyOptions(t *testing.T) {
	cases := []struct {
		name    string
		args    map[string]any
		want    map[string]any
		wantErr string
	}{
		{"no options", map[string]any{"url": "u"}, map[string]any{"url": "u"}, ""},
		{"null options", map[string]any{"url": "u", "options": nil}, map[string]any{"url": "u"}, ""},
		{"empty string options", map[string]any{"url": "u", "options": "  "}, map[string]any{"url": "u"}, ""},
		{"options as a string", map[string]any{"url": "u", "options": `{"cookies": [], "timeout": 5}`}, map[string]any{"url": "u", "cookies": []any{}, "timeout": json.Number("5")}, ""},
		{"direct wins", map[string]any{"url": "u", "timeout": 9, "options": map[string]any{"timeout": 5, "proxy": "p"}}, map[string]any{"url": "u", "timeout": 9, "proxy": "p"}, ""},
		{"options that are not an object", map[string]any{"url": "u", "options": []any{1}}, nil, `"options" must be an object`},
		{"a number", map[string]any{"url": "u", "options": 3}, nil, `"options" must be an object`},
		{"a string that is not json", map[string]any{"url": "u", "options": "cookies please"}, nil, "not a JSON object"},
		{"a string that is an array", map[string]any{"url": "u", "options": `[1]`}, nil, "not a JSON object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, bad := requestBody(tc.args)
			if tc.wantErr != "" {
				if bad == nil || !bad.IsError || !strings.Contains(bad.Content[0].(textContent).Text, tc.wantErr) {
					t.Fatalf("result = %+v, want an error with %q", bad, tc.wantErr)
				}
				return
			}
			if bad != nil {
				t.Fatalf("unexpected error: %+v", bad)
			}
			if len(body) != len(tc.want) {
				t.Fatalf("body = %v, want %v", body, tc.want)
			}
			for k, want := range tc.want {
				if fmt.Sprint(body[k]) != fmt.Sprint(want) {
					t.Errorf("%s = %v, want %v", k, body[k], want)
				}
			}
		})
	}
}
