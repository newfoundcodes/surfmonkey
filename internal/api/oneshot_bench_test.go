package api

import (
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// BenchmarkOneShotRequest sends the same one-shot request to a server over HTTP, one at a time, with and without
// pages kept ready (browser.warmPages). The benchmark waits for the pool to have its page again before each request,
// as the gap between two requests does when they arrive one after another and not as fast as they can be answered;
// the time of that wait is not counted. The page is a small one on the same machine, so what is left of a request is
// what the server and the browser spend on it and not what the network does.
//
//	go test ./internal/api -run '^$' -bench OneShotRequest -benchtime 40x
func BenchmarkOneShotRequest(b *testing.B) {
	for _, tc := range []struct {
		name string
		warm int
	}{{"cold", 0}, {"warm", 1}} {
		for _, op := range []struct {
			name, path string
			body       func(site string) map[string]any
		}{
			{"content", "/api/v1/content", func(site string) map[string]any { return map[string]any{"url": site} }},
			{"screenshot", "/api/v1/screenshot", func(site string) map[string]any {
				return map[string]any{"url": site, "format": "jpeg", "quality": 70}
			}},
		} {
			b.Run(op.name+"/"+tc.name, func(b *testing.B) {
				h := startAPIWith(b, func(c *config.Config) { c.Browser.WarmPages = tc.warm })
				wait := func() {
					deadline := time.Now().Add(30 * time.Second)
					for time.Now().Before(deadline) {
						ready := true
						for _, inst := range h.srv.engine.Instances() {
							if inst.WarmPages() < tc.warm {
								ready = false
							}
						}
						if ready {
							return
						}
						time.Sleep(2 * time.Millisecond)
					}
					b.Fatal("the pool did not fill")
				}
				wait()
				body := op.body(h.site)
				if resp, _ := h.do("POST", op.path, body); resp.StatusCode != 200 {
					b.Fatalf("status %d", resp.StatusCode)
				}
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					wait()
					b.StartTimer()
					if resp, _ := h.do("POST", op.path, body); resp.StatusCode != 200 {
						b.Fatalf("status %d", resp.StatusCode)
					}
				}
			})
		}
	}
}
