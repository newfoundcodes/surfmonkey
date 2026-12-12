package api

import (
	"testing"
)

// BenchmarkRenderCache sends the same one-shot request to a server over HTTP, one at a time, and measures what it
// costs when the page is opened ("render": Cache-Control: no-store, which is what a server with the cache off does
// for every request) and when the answer is kept already ("hit"). The page is a small one on the same machine, so
// what is left of a request is what the server and the browser spend on it, and not what the network does.
//
//	go test ./internal/api -run '^$' -bench RenderCache -benchtime 40x
func BenchmarkRenderCache(b *testing.B) {
	for _, op := range []struct {
		name, path string
		body       func(site string) map[string]any
	}{
		{"content", "/api/v1/content", func(site string) map[string]any { return map[string]any{"url": site} }},
		{"screenshot", "/api/v1/screenshot", func(site string) map[string]any {
			return map[string]any{"url": site, "format": "jpeg", "quality": 70}
		}},
	} {
		for _, mode := range []string{"render", "hit"} {
			b.Run(op.name+"/"+mode, func(b *testing.B) {
				h := cacheAPI(b, nil)
				body := op.body(h.site)
				var headers []string
				want := "hit"
				if mode == "render" {
					headers, want = []string{"Cache-Control", "no-store"}, "bypass"
				}
				// The first request makes the answer that the others are given, and warms the browser up.
				resp, first := h.call("POST", op.path, body, headers...)
				if resp.StatusCode != 200 {
					b.Fatalf("status %d", resp.StatusCode)
				}
				b.Logf("the answer is %d bytes", len(first))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					resp, _ := h.call("POST", op.path, body, headers...)
					if resp.StatusCode != 200 || resp.Header.Get("Surfmonkey-Cache") != want {
						b.Fatalf("status %d, cache %q, want %q", resp.StatusCode, resp.Header.Get("Surfmonkey-Cache"), want)
					}
				}
			})
		}
	}
}
