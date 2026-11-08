package api

import (
	"encoding/json"
	"errors"
	"net/url"
	"testing"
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
