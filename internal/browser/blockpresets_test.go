package browser

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/blockpresets"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// A page that asks for everything a preset has a view on: scripts of the site and of two tracking hosts, an image,
// a web font and a video of the site, and a picture from a tracking host. The tracking hosts are the real names of
// hosts on the list, pointed at this server with a host rule, so that a request that is not blocked arrives here
// and can be counted.
const presetPage = `<!doctype html><html><head><meta charset="utf-8"><title>Presets</title>
<link rel="stylesheet" href="/site.css">
<style>@font-face{font-family:T;src:url(/face.woff2) format("woff2")} h1{font-family:T,sans-serif}</style>
<script src="/app.js"></script>
<script src="/global.js"></script>
<script src="/own.js"></script>
<script src="http://ib.adnxs.com/ut/v3.js"></script>
</head><body><h1>Hello presets</h1><p id="text">readable text</p>
<img src="/pic.png" width="8" height="8">
<img src="http://sb.scorecardresearch.com/b.gif" width="1" height="1">
<video src="/clip.mp4" preload="auto" muted width="40" height="30"></video>
</body></html>`

const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

type presetSite struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hits map[string]int // host and path of every request the server saw
}

func newPresetSite(t *testing.T) *presetSite {
	t.Helper()
	s := &presetSite{hits: map[string]int{}}
	png, _ := base64.StdEncoding.DecodeString(tinyPNG)
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.Host+r.URL.Path]++
		s.mu.Unlock()
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, presetPage)
		case "/site.css":
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprint(w, "body{background:#eef}")
		case "/app.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, "window.__app = true;")
		case "/global.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, "window.__global = true;")
		case "/own.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, "window.__own = true;")
		case "/ut/v3.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, "window.__tracker = true;")
		case "/pic.png", "/b.gif":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		case "/face.woff2":
			w.Header().Set("Content-Type", "font/woff2")
			_, _ = w.Write(make([]byte, 2048))
		case "/clip.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(make([]byte, 4096))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *presetSite) count(hostAndPath string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[hostAndPath]
}

func (s *presetSite) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hits = map[string]int{}
}

// own is the host and the port that the page of the site is on, as they appear in a request.
func (s *presetSite) own(path string) string {
	u, _ := url.Parse(s.srv.URL)
	return u.Host + path
}

// engine starts a browser whose tracking hosts are this server.
func (s *presetSite) engine(t *testing.T, mutate ...func(*config.Config)) *Engine {
	t.Helper()
	u, _ := url.Parse(s.srv.URL)
	return poolEngine(t, func(c *config.Config) {
		c.Browser.HostRules = []string{"MAP *.adnxs.com " + u.Host, "MAP *.scorecardresearch.com " + u.Host}
		for _, m := range mutate {
			m(c)
		}
	})
}

// visit opens the page in a page of a fresh session with these options and waits for it to settle.
func (s *presetSite) visit(t *testing.T, eng *Engine, emu *EmulationOptions) *Page {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Sessions.Close(sess.ID, "test done") })
	pg, err := sess.NewPage(ctx, PageOptions{Emulation: emu})
	if err != nil {
		t.Fatalf("new page: %v", err)
	}
	s.navigate(t, pg)
	return pg
}

func (s *presetSite) navigate(t *testing.T, pg *Page) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: s.srv.URL + "/", WaitUntil: "networkidle"}); err != nil {
		t.Fatalf("navigate: %v", err)
	}
}

func evalBool(t *testing.T, pg *Page, expr string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := pg.Evaluate(ctx, EvaluateOptions{Expression: expr})
	if err != nil {
		t.Fatalf("evaluate %q: %v", expr, err)
	}
	return string(res.Result) == "true"
}

func hasCode(err error, code string) bool {
	e := AsError(err)
	return e != nil && e.Code == code
}

// want checks which requests reached the server: every path in loaded at least once, none in refused.
func (s *presetSite) want(t *testing.T, what string, loaded, refused []string) {
	t.Helper()
	for _, p := range loaded {
		if s.count(p) == 0 {
			t.Errorf("%s: %s should have been requested", what, p)
		}
	}
	for _, p := range refused {
		if n := s.count(p); n != 0 {
			t.Errorf("%s: %s was requested %d times and should have been blocked", what, p, n)
		}
	}
}

func TestIntegrationBlockPresetNoTrackers(t *testing.T) {
	site := newPresetSite(t)
	eng := site.engine(t)
	trackers := []string{"ib.adnxs.com/ut/v3.js", "sb.scorecardresearch.com/b.gif"}
	rest := []string{site.own("/app.js"), site.own("/pic.png"), site.own("/site.css"), site.own("/face.woff2")}

	site.visit(t, eng, &EmulationOptions{})
	site.want(t, "without the preset", append(slices.Clone(trackers), rest...), nil)

	site.reset()
	pg := site.visit(t, eng, &EmulationOptions{BlockPresets: []string{"No Trackers"}})
	site.want(t, "no-trackers", rest, trackers)
	if !evalBool(t, pg, "window.__app === true && window.__tracker === undefined") {
		t.Error("the scripts of the site should run and the script of the tracking host should not")
	}
	if got := pg.Emulation().BlockPresets; !slices.Equal(got, []string{"no-trackers"}) {
		t.Errorf("the page reports presets %v", got)
	}
}

func TestIntegrationBlockPresetFastText(t *testing.T) {
	site := newPresetSite(t)
	eng := site.engine(t)
	media := []string{site.own("/pic.png"), site.own("/face.woff2"), site.own("/clip.mp4"), "sb.scorecardresearch.com/b.gif"}
	rest := []string{site.own("/"), site.own("/site.css"), site.own("/app.js"), "ib.adnxs.com/ut/v3.js"}

	site.visit(t, eng, &EmulationOptions{})
	site.want(t, "without the preset", append(slices.Clone(media), rest...), nil)

	site.reset()
	pg := site.visit(t, eng, &EmulationOptions{BlockPresets: []string{"fast-text"}})
	site.want(t, "fast-text", rest, media)
	if !evalBool(t, pg, "document.getElementById('text').innerText === 'readable text' && window.__app === true") {
		t.Error("the text and the scripts of the page should be there")
	}
	// The rule that does it is the preset's own and says how much it stopped.
	rules := pg.InterceptRules()
	if len(rules) != 1 || rules[0].ID != "preset-fast-text" || rules[0].Hits == 0 {
		t.Errorf("rules of the page: %+v", rules)
	}
}

// What a preset adds to must stay: the blocklist of the server, the patterns and the types that the page asked for,
// and the other presets. Taking one of these away because a request named another is what the combination must not do.
func TestIntegrationBlockPresetsAddToTheOthers(t *testing.T) {
	site := newPresetSite(t)
	global := "http://" + site.own("/global.js*")
	eng := site.engine(t, func(c *config.Config) { c.Browser.BlockedURLs = []string{global} })
	tracker := "ib.adnxs.com/ut/v3.js"

	pg := site.visit(t, eng, &EmulationOptions{
		BlockURLs:          []string{"http://" + site.own("/own.js*")},
		BlockResourceTypes: []string{"Font"},
		BlockPresets:       []string{"no-trackers"},
	})
	site.want(t, "everything at once", []string{site.own("/app.js"), site.own("/pic.png"), site.own("/site.css")},
		[]string{site.own("/global.js"), site.own("/own.js"), tracker, site.own("/face.woff2")})

	// A request that names only a preset must not lift the blocklist of the server.
	site.reset()
	site.visit(t, eng, &EmulationOptions{BlockPresets: []string{"no-trackers"}})
	site.want(t, "only a preset", []string{site.own("/own.js")}, []string{site.own("/global.js"), tracker})

	// And one that names only patterns must not lift it either.
	site.reset()
	site.visit(t, eng, &EmulationOptions{BlockURLs: []string{"http://" + site.own("/own.js*")}})
	site.want(t, "only patterns", []string{tracker}, []string{site.own("/global.js"), site.own("/own.js")})

	// Presets can be added to a page that is open, one after the other, and the first stays.
	site.reset()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := pg.ApplyEmulation(ctx, EmulationOptions{BlockPresets: []string{"fast-text"}}); err != nil {
		t.Fatal(err)
	}
	if got := pg.Emulation().BlockPresets; !slices.Equal(got, []string{"no-trackers", "fast-text"}) {
		t.Errorf("presets of the page: %v", got)
	}
	site.navigate(t, pg)
	site.want(t, "a second preset", []string{site.own("/app.js")}, []string{site.own("/global.js"), site.own("/own.js"), tracker, site.own("/pic.png")})

	// Replacing the blocked patterns replaces the patterns of the page and nothing else.
	site.reset()
	if err := pg.SetBlockedURLs(ctx, nil); err != nil {
		t.Fatal(err)
	}
	site.navigate(t, pg)
	site.want(t, "after replacing the patterns", []string{site.own("/own.js")}, []string{site.own("/global.js"), tracker, site.own("/pic.png")})

	// Resetting the emulation gives the page back, but still not what the server blocks.
	site.reset()
	if err := pg.ResetEmulation(ctx); err != nil {
		t.Fatal(err)
	}
	if len(pg.Emulation().BlockPresets) != 0 {
		t.Errorf("presets after a reset: %v", pg.Emulation().BlockPresets)
	}
	site.navigate(t, pg)
	site.want(t, "after a reset", []string{site.own("/own.js"), tracker, site.own("/pic.png")}, []string{site.own("/global.js")})
}

func TestIntegrationBlockPresetUnknown(t *testing.T) {
	site := newPresetSite(t)
	eng := site.engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Sessions.Close(sess.ID, "test done") })
	_, err = sess.NewPage(ctx, PageOptions{Emulation: &EmulationOptions{BlockPresets: []string{"no-trackers", "no-ads"}}})
	if !hasCode(err, CodeNotFound) || !strings.Contains(err.Error(), `"no-ads"`) || !strings.Contains(err.Error(), "fast-text, no-trackers") {
		t.Fatalf("an unknown preset should be named and the known ones listed: %v", err)
	}
	pg, err := sess.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.ApplyEmulation(ctx, EmulationOptions{BlockPresets: []string{"nope"}, UserAgent: "Changed/1.0"}); !hasCode(err, CodeNotFound) {
		t.Fatalf("applying an unknown preset: %v", err)
	}
	if got := pg.Emulation(); got.UserAgent != "" || len(got.BlockPresets) != 0 {
		t.Errorf("a request that is refused should change nothing: %+v", got)
	}
}

// A page that was ready takes the presets of the request like any other.
func TestIntegrationBlockPresetOnAReadyPage(t *testing.T) {
	site := newPresetSite(t)
	eng := site.engine(t, func(c *config.Config) { c.Browser.WarmPages = 1 })
	waitForWarmPages(t, eng, 1)
	hits := eng.Stats.WarmHits.Load()
	pg := site.visit(t, eng, &EmulationOptions{BlockPresets: []string{"no-trackers", "fast-text"}})
	if eng.Stats.WarmHits.Load() != hits+1 {
		t.Fatal("the page was not a ready one")
	}
	site.want(t, "a ready page", []string{site.own("/app.js")}, []string{"ib.adnxs.com/ut/v3.js", site.own("/pic.png")})
	if got := pg.Emulation().BlockPresets; !slices.Equal(got, []string{"no-trackers", "fast-text"}) {
		t.Errorf("presets of the page: %v", got)
	}
}

// The enum that the field documents is the list of presets there are.
func TestBlockPresetsEnumIsTheListOfPresets(t *testing.T) {
	f, ok := reflect.TypeOf(EmulationOptions{}).FieldByName("BlockPresets")
	if !ok {
		t.Fatal("no BlockPresets field")
	}
	if got, want := strings.Split(f.Tag.Get("enum"), ","), blockpresets.Names(); !slices.Equal(got, want) {
		t.Errorf("enum tag is %v, the presets are %v", got, want)
	}
}
