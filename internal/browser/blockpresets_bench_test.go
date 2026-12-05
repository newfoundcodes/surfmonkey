package browser

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// The tracking requests of the "ads" page of BenchmarkBlockPresets: scripts that the head waits for, scripts that
// are loaded without waiting, and pictures that only report that the page was seen. Every host is one that the
// no-trackers preset has, and they are pointed at the server of the benchmark with host rules. A browser upgrades
// a request for a host on its HSTS list (google-analytics.com is one) to https, which this server does not speak,
// so those hosts are left out.
var (
	benchTrackerHeadScripts = []string{
		"www.googletagmanager.com/gtm.js",
		"cdn.segment.com/analytics.js/v1/x/analytics.min.js",
		"static.hotjar.com/c/hotjar-1.js",
		"js.hs-analytics.net/analytics/1.js",
		"cdn.amplitude.com/libs/amplitude-8.js",
		"script.crazyegg.com/pages/scripts/1.js",
	}
	benchTrackerAsyncScripts = []string{
		"securepubads.g.doubleclick.net/tag/js/gpt.js",
		"ib.adnxs.com/ut/v3.js",
		"sb.scorecardresearch.com/beacon.js",
		"static.chartbeat.com/js/chartbeat.js",
		"cdn.optimizely.com/js/1.js",
		"cdn.taboola.com/libtrc/loader.js",
		"www.redditstatic.com/ads/pixel.js",
	}
	benchTrackerPixels = []string{
		"pixel.parsely.com/plogger/?idsite=1",
		"tr.snapchat.com/p",
		"pixel.quantserve.com/pixel/p-1.gif",
		"sb.scorecardresearch.com/b?c1=2",
		"ib.adnxs.com/getuid",
		"dis.criteo.com/dis/rtb/appnexus/cookiematch.aspx",
	}
)

const (
	benchTrackerLatency = 80 * time.Millisecond // what a host that is not on the same machine takes to answer
	benchTrackerScript  = 40 << 10              // a tag manager or an analytics library is about this size, after compression
	benchPictures       = 12                    // pictures of the site on the "ads" page
	benchPlainRequests  = 150                   // requests of the "plain" page, none of them to a tracker
)

// benchSite is the server of BenchmarkBlockPresets. The requests it answers are counted, those for the site itself
// apart from those for the tracking hosts.
type benchSite struct {
	*httptest.Server
	own, third, bytes atomic.Int64
	picture           []byte
}

func newBenchSite() *benchSite {
	s := &benchSite{}
	// A picture of 12 kB of noise, which a PNG cannot make smaller, so that what is fetched is what is counted.
	img := image.NewNRGBA(image.Rect(0, 0, 56, 56))
	rnd := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = uint8(rnd.Intn(256))
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	s.picture = buf.Bytes()
	dot := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	dot.Set(0, 0, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	var dotPNG bytes.Buffer
	_ = png.Encode(&dotPNG, dot)

	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		own := r.Host == s.Listener.Addr().String()
		send := func(ctype string, body []byte) {
			w.Header().Set("Content-Type", ctype)
			s.bytes.Add(int64(len(body)))
			_, _ = w.Write(body)
		}
		if !own {
			// A host that is far away: the answer takes its time.
			s.third.Add(1)
			time.Sleep(benchTrackerLatency)
			if strings.HasSuffix(r.URL.Path, ".js") {
				send("application/javascript", []byte("/*"+strings.Repeat("x", benchTrackerScript)+"*/"))
			} else {
				send("image/png", dotPNG.Bytes())
			}
			return
		}
		s.own.Add(1)
		switch {
		case r.URL.Path == "/ads":
			send("text/html; charset=utf-8", []byte(s.adsPage()))
		case r.URL.Path == "/plain":
			send("text/html; charset=utf-8", []byte(s.plainPage()))
		case r.URL.Path == "/site.css":
			send("text/css", []byte("body{font:16px/1.5 serif;margin:2em auto;max-width:40em}"))
		case strings.HasSuffix(r.URL.Path, ".js"):
			send("application/javascript", []byte("window.__ok=1;"))
		case strings.HasSuffix(r.URL.Path, ".woff2"):
			send("font/woff2", make([]byte, 24<<10))
		case strings.HasSuffix(r.URL.Path, ".png"):
			send("image/png", s.picture)
		default:
			http.NotFound(w, r)
		}
	}))
	return s
}

// adsPage is an article with the weight of one: a style sheet, a script, two web fonts and twelve pictures of its
// own, and nineteen requests to hosts that only exist to advertise, measure and watch.
func (s *benchSite) adsPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><title>Article</title>
<link rel="stylesheet" href="/site.css">
<style>@font-face{font-family:A;src:url(/a.woff2) format("woff2")}@font-face{font-family:B;src:url(/b.woff2) format("woff2")}h1{font-family:A,serif}p{font-family:B,serif}</style>
<script src="/app.js"></script>
`)
	for _, u := range benchTrackerHeadScripts {
		fmt.Fprintf(&b, "<script src=\"http://%s\"></script>\n", u)
	}
	b.WriteString("</head><body><h1>An article</h1><p>The text that a request for the text of this page wants.</p>\n")
	for i := 0; i < benchPictures; i++ {
		fmt.Fprintf(&b, "<img src=\"/pic/%d.png\" width=\"56\" height=\"56\">\n", i)
	}
	for _, u := range benchTrackerPixels {
		fmt.Fprintf(&b, "<img src=\"http://%s\" width=\"1\" height=\"1\">\n", u)
	}
	for _, u := range benchTrackerAsyncScripts {
		fmt.Fprintf(&b, "<script async src=\"http://%s\"></script>\n", u)
	}
	b.WriteString("</body></html>")
	return b.String()
}

// plainPage is a page that makes many requests and none to a tracker: what a preset costs when it has nothing to
// stop is the cost of looking at every request.
func (s *benchSite) plainPage() string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><meta charset=\"utf-8\"><title>Plain</title></head><body>\n")
	for i := 0; i < benchPlainRequests-10; i++ {
		fmt.Fprintf(&b, "<img src=\"/pic/%d.png\" width=\"8\" height=\"8\">\n", i)
	}
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "<script async src=\"/s%d.js\"></script>\n", i)
	}
	b.WriteString("</body></html>")
	return b.String()
}

// hostRules points every tracking host of the pages at the server.
func (s *benchSite) hostRules() []string {
	u, _ := url.Parse(s.URL)
	var hosts []string
	for _, list := range [][]string{benchTrackerHeadScripts, benchTrackerAsyncScripts, benchTrackerPixels} {
		for _, entry := range list {
			if h, _, _ := strings.Cut(entry, "/"); !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
	}
	rules := make([]string, 0, len(hosts))
	for _, h := range hosts {
		rules = append(rules, "MAP "+h+" "+u.Host)
	}
	return rules
}

// BenchmarkBlockPresets loads two synthetic pages into a page of a new session, until their load event, with the
// block presets that a request can name:
//
//   - "ads" is an article with twelve pictures and two fonts of its own and nineteen requests to tracking hosts,
//     each of which takes 80 ms to answer, as one that is not on the same machine would;
//   - "plain" makes 150 requests, all of them to its own host, so that there is nothing for no-trackers to stop.
//
// The numbers of one operation are the median of the load time, and what reached the server: the requests for the
// site, the requests for the tracking hosts, and the bytes of all the answers. The pages are the same every time
// and the browser has no cache of the last load, because the session is new.
//
//	go test ./internal/browser -run '^$' -bench BlockPresets -benchtime 25x -count 3
func BenchmarkBlockPresets(b *testing.B) {
	site := newBenchSite()
	defer site.Close()
	eng := poolEngine(b, func(c *config.Config) { c.Browser.HostRules = site.hostRules() })
	ctx := context.Background()
	type variant struct {
		name string
		emu  EmulationOptions
	}
	variants := []variant{
		{"none", EmulationOptions{}},
		{"fast-text", EmulationOptions{BlockPresets: []string{"fast-text"}}},
		{"no-trackers", EmulationOptions{BlockPresets: []string{"no-trackers"}}},
		{"fast-text+no-trackers", EmulationOptions{BlockPresets: []string{"fast-text", "no-trackers"}}},
	}
	for _, page := range []string{"ads", "plain"} {
		for _, v := range variants {
			name := page + "/" + v.name
			b.Run(name, func(b *testing.B) {
				var loads []time.Duration
				var own, third, served int64
				run := func() {
					site.own.Store(0)
					site.third.Store(0)
					site.bytes.Store(0)
					sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
					if err != nil {
						b.Fatal(err)
					}
					defer func() { _ = eng.Sessions.Close(sess.ID, "benchmark") }()
					emu := v.emu // a page keeps what it is given
					pg, err := sess.NewPage(ctx, PageOptions{Emulation: &emu})
					if err != nil {
						b.Fatal(err)
					}
					start := time.Now()
					if _, err := pg.Navigate(ctx, NavigateOptions{URL: site.URL + "/" + page, WaitUntil: "load"}); err != nil {
						b.Fatal(err)
					}
					loads = append(loads, time.Since(start))
					own += site.own.Load()
					third += site.third.Load()
					served += site.bytes.Load()
				}
				run() // the first load of a browser is not like the others
				loads, own, third, served = nil, 0, 0, 0
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					run()
				}
				b.StopTimer()
				slices.Sort(loads)
				n := float64(b.N)
				b.ReportMetric(float64(loads[len(loads)/2].Microseconds())/1000, "load-ms/op")
				b.ReportMetric(float64(own)/n, "site-requests/op")
				b.ReportMetric(float64(third)/n, "tracker-requests/op")
				b.ReportMetric(float64(served)/n/1024, "kB/op")
			})
		}
	}
}

// BenchmarkBlockPatternCost measures what patterns cost on a page that has nothing for them to stop: the "plain"
// page, without presets and with no-trackers, and with fast-text, so that the browser is not kept waiting for the
// pictures, with patterns that match no request added to it. The browser compares every request with every
// pattern, so the cost is that of the number of requests times the number of patterns, which no-trackers (930 of
// them) brings along.
//
// The variants are loaded one after the other in every round, and in a different order each time, because the
// differences are a few percent and the speed of a machine drifts by more than that over minutes.
//
//	go test ./internal/browser -run '^$' -bench BlockPatternCost -benchtime 25x -count 3
func BenchmarkBlockPatternCost(b *testing.B) {
	site := newBenchSite()
	defer site.Close()
	eng := poolEngine(b, func(c *config.Config) { c.Browser.HostRules = site.hostRules() })
	ctx := context.Background()
	fast := []string{"fast-text"}
	variants := []struct {
		name string
		emu  EmulationOptions
	}{
		{"none", EmulationOptions{}},
		{"no-trackers", EmulationOptions{BlockPresets: []string{"no-trackers"}}},
		{"fast-text", EmulationOptions{BlockPresets: fast}},
		{"fast-text+100-patterns", EmulationOptions{BlockPresets: fast, BlockURLs: unmatchedPatterns(100)}},
		{"fast-text+900-patterns", EmulationOptions{BlockPresets: fast, BlockURLs: unmatchedPatterns(900)}},
		{"fast-text+no-trackers", EmulationOptions{BlockPresets: []string{"fast-text", "no-trackers"}}},
	}
	loads := make([][]time.Duration, len(variants))
	load := func(i int) time.Duration {
		sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
		if err != nil {
			b.Fatal(err)
		}
		defer func() { _ = eng.Sessions.Close(sess.ID, "benchmark") }()
		emu := variants[i].emu // a page keeps what it is given
		pg, err := sess.NewPage(ctx, PageOptions{Emulation: &emu})
		if err != nil {
			b.Fatal(err)
		}
		start := time.Now()
		if _, err := pg.Navigate(ctx, NavigateOptions{URL: site.URL + "/plain", WaitUntil: "load"}); err != nil {
			b.Fatal(err)
		}
		return time.Since(start)
	}
	for i := range variants {
		load(i) // the first load of a browser is not like the others
	}
	b.ResetTimer()
	for round := 0; round < b.N; round++ {
		for k := range variants {
			i := (k + round) % len(variants)
			loads[i] = append(loads[i], load(i))
		}
	}
	b.StopTimer()
	for i, v := range variants {
		slices.Sort(loads[i])
		b.ReportMetric(float64(loads[i][len(loads[i])/2].Microseconds())/1000, v.name+"-ms/op")
	}
}

// unmatchedPatterns are n patterns for hosts that a page does not ask for.
func unmatchedPatterns(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("https://*.unmatched-%d.invalid/*", i)
	}
	return out
}
