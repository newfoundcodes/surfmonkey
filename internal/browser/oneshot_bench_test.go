package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// BenchmarkOneShotSetup measures what a one-shot request pays before it can load its URL, and then what the first
// load costs, without and with a page that was ready (browser.warmPages):
//
//   - setup-ms/op is the browser context of the throwaway session and the first page in it;
//   - load-ms/op is loading a small page from the same machine into that page, until its load event.
//
// The tear-down is not part of the time (the response is on its way by then) and neither is the wait for the pool
// to make its next page, which a request that arrives later than the gap between two requests would not see either.
//
// The third case holds back the page that replaces the one taken until the load is done. The pool makes it at once
// otherwise, and a browser with two cores spends part of them on it while the request loads; the difference between
// the load times of "warm" and "warm-held" is what the request gives back of the setup it saved.
//
//	go test ./internal/browser -run '^$' -bench OneShotSetup -benchtime 40x
func BenchmarkOneShotSetup(b *testing.B) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Bench</title></head><body><h1>Hello</h1></body></html>`)
	}))
	defer site.Close()
	for _, tc := range []struct {
		name string
		warm int
		hold bool
	}{{"cold", 0, false}, {"warm", 1, false}, {"warm-held", 1, true}} {
		b.Run(tc.name, func(b *testing.B) {
			eng := poolEngine(b, func(c *config.Config) { c.Browser.WarmPages = tc.warm })
			ctx := context.Background()
			// keepFilling lets the pool make its next page, or stops it from doing so.
			keepFilling := func(on bool) {
				for _, inst := range eng.Instances() {
					inst.warm.mu.Lock()
					inst.warm.want = map[bool]int{true: tc.warm, false: 0}[on]
					inst.warm.mu.Unlock()
					if on {
						inst.warm.signal()
					}
				}
			}
			var setup, load time.Duration
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				waitForWarmPages(b, eng, tc.warm)
				if tc.hold {
					keepFilling(false)
				}
				b.StartTimer()
				start := time.Now()
				sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
				if err != nil {
					b.Fatal(err)
				}
				pg, err := sess.NewPage(ctx, PageOptions{Emulation: &EmulationOptions{}})
				if err != nil {
					b.Fatal(err)
				}
				setup += time.Since(start)
				start = time.Now()
				if _, err := pg.Navigate(ctx, NavigateOptions{URL: site.URL, WaitUntil: "load"}); err != nil {
					b.Fatal(err)
				}
				load += time.Since(start)
				b.StopTimer()
				if tc.hold {
					keepFilling(true)
				}
				_ = sess.ClosePage(pg.ID)
				_ = eng.Sessions.Close(sess.ID, "done")
				b.StartTimer()
			}
			b.ReportMetric(float64(setup.Microseconds())/float64(b.N)/1000, "setup-ms/op")
			b.ReportMetric(float64(load.Microseconds())/float64(b.N)/1000, "load-ms/op")
			if tc.warm > 0 {
				b.ReportMetric(float64(eng.Stats.WarmHits.Load())/float64(b.N), "hits/op")
			}
		})
	}
}

// waitForWarmPages blocks until every browser process has the number of ready pages that was asked for.
func waitForWarmPages(tb testing.TB, eng *Engine, want int) {
	tb.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		full := true
		for _, inst := range eng.Instances() {
			if inst.warm.count() < want {
				full = false
			}
		}
		if full {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	tb.Fatalf("the browser did not have %d ready pages in time", want)
}
