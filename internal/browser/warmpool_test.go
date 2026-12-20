package browser

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func warmEngine(t *testing.T, pages int, mutate ...func(*config.Config)) *Engine {
	t.Helper()
	eng := poolEngine(t, func(c *config.Config) {
		c.Browser.WarmPages = pages
		for _, m := range mutate {
			m(c)
		}
	})
	waitForWarmPages(t, eng, pages)
	return eng
}

// pageTargets counts the page targets of the browser processes.
func pageTargets(t *testing.T, eng *Engine) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	targets, err := eng.Targets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, tg := range targets {
		if tg.Type == "page" {
			n++
		}
	}
	return n
}

func evalJSON(t *testing.T, p *Page, expr string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := p.Evaluate(ctx, EvaluateOptions{Expression: expr})
	if err != nil {
		t.Fatalf("evaluate %q: %v", expr, err)
	}
	return string(res.Result)
}

func TestWarmEligible(t *testing.T) {
	no := false
	yes := true
	cases := []struct {
		name string
		opts SessionOptions
		want bool
	}{
		{"plain", SessionOptions{}, true},
		{"tenant and hosts", SessionOptions{Owner: "acme", AllowedHosts: [][]string{{"example.com"}}, MaxPages: 2}, true},
		{"dialog policy", SessionOptions{DialogPolicy: &DialogPolicy{Action: "dismiss"}}, true},
		{"downloads accepted", SessionOptions{AcceptDownloads: &yes}, true},
		{"proxy", SessionOptions{Proxy: "http://proxy:3128"}, false},
		{"proxy bypass", SessionOptions{ProxyBypass: "localhost"}, false},
		{"proxy credentials", SessionOptions{ProxyCredentials: &Credentials{Username: "u"}}, false},
		{"emulation", SessionOptions{Emulation: &EmulationOptions{Locale: "fr-FR"}}, false},
		{"storage state", SessionOptions{StorageState: &StorageState{}}, false},
		{"downloads refused", SessionOptions{AcceptDownloads: &no}, false},
		{"network not recorded", SessionOptions{RecordNetwork: &no}, false},
		{"console not recorded", SessionOptions{RecordConsole: &no}, false},
	}
	for _, c := range cases {
		if got := warmEligible(c.opts); got != c.want {
			t.Errorf("%s: warmEligible = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWarmBackoff(t *testing.T) {
	want := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second}
	for i, w := range want {
		if got := warmBackoff(i + 1); got != w {
			t.Errorf("warmBackoff(%d) = %s, want %s", i+1, got, w)
		}
	}
	if got := warmBackoff(1000); got != 30*time.Second {
		t.Errorf("warmBackoff(1000) = %s", got)
	}
}

func TestWarmPoolOffByDefault(t *testing.T) {
	eng := poolEngine(t, func(c *config.Config) {})
	for _, inst := range eng.Instances() {
		if inst.warm != nil {
			t.Fatal("a pool exists although browser.warmPages is zero")
		}
		if n := inst.Info().WarmPages; n != 0 {
			t.Fatalf("warm pages reported: %d", n)
		}
	}
	ctx := context.Background()
	sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Sessions.Close(sess.ID, "done") }()
	if _, err := sess.NewPage(ctx, PageOptions{}); err != nil {
		t.Fatal(err)
	}
	if h, m := eng.Stats.WarmHits.Load(), eng.Stats.WarmMisses.Load(); h != 0 || m != 0 {
		t.Fatalf("hits %d misses %d with the pool off", h, m)
	}
}

// browserKeepsContextsApart says whether a new browser context of the browser under test starts without the
// cookies of one that was closed before it. That is the browser's to do, and a ready page cannot make up for a
// browser that does not (the older full builds of Chrome in some distributions do not), so it is asked with
// sessions that the pool does not serve: one that refuses downloads is not eligible for a ready page.
func browserKeepsContextsApart(t *testing.T, eng *Engine, base string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	no := false
	read := func(path string) string {
		sess, err := eng.Sessions.Create(ctx, SessionOptions{AcceptDownloads: &no}, true)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = eng.Sessions.Close(sess.ID, "done") }()
		pg, err := sess.NewPage(ctx, PageOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pg.Navigate(ctx, NavigateOptions{URL: base + path}); err != nil {
			t.Fatal(err)
		}
		return evalJSON(t, pg, `document.cookie`)
	}
	read("/") // the page sets a cookie
	return read("/other") == `""`
}

// A ready page is used once: what the first request leaves in its browser context (cookies, storage) is not there
// for the second, which gets a context of its own again.
func TestIntegrationWarmPageIsFreshEveryTime(t *testing.T) {
	srv := testServer(t)
	eng := warmEngine(t, 1)
	if !browserKeepsContextsApart(t, eng, srv.URL) {
		t.Skip("this browser shows the cookie of a closed browser context in the next one, ready pages or not; the check needs a browser that keeps them apart")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var contexts []string
	for i := 0; i < 3; i++ {
		waitForWarmPages(t, eng, 1)
		sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
		if err != nil {
			t.Fatal(err)
		}
		pg, err := sess.NewPage(ctx, PageOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
			t.Fatal(err)
		}
		// The page the server sent set a cookie; this request sets storage as well.
		if got := evalJSON(t, pg, `document.cookie`); got != `"served=1"` {
			t.Fatalf("round %d: cookie of the page %s", i, got)
		}
		_ = evalJSON(t, pg, `(localStorage.setItem('k', 'round'), sessionStorage.setItem('s', 'round'), document.cookie = 'mine=1; path=/', 1)`)
		contexts = append(contexts, string(sess.BrowserContextID()))
		_ = eng.Sessions.Close(sess.ID, "done")

		// The next request starts blank: nothing of this one is in its context.
		waitForWarmPages(t, eng, 1)
		next, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
		if err != nil {
			t.Fatal(err)
		}
		npg, err := next.NewPage(ctx, PageOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := npg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/other"}); err != nil {
			t.Fatal(err)
		}
		if got := evalJSON(t, npg, `JSON.stringify([document.cookie, localStorage.getItem('k'), sessionStorage.getItem('s')])`); got != `"[\"\",null,null]"` {
			t.Fatalf("round %d: the next request saw %s", i, got)
		}
		cookies, err := npg.Cookies(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(cookies) != 0 {
			t.Fatalf("round %d: cookies in a new context: %+v", i, cookies)
		}
		contexts = append(contexts, string(next.BrowserContextID()))
		_ = eng.Sessions.Close(next.ID, "done")
	}
	seen := map[string]bool{}
	for _, c := range contexts {
		if seen[c] {
			t.Fatalf("browser context %s was used by two requests", c)
		}
		seen[c] = true
	}
	if h := eng.Stats.WarmHits.Load(); h != int64(len(contexts)) {
		t.Fatalf("hits %d, want %d (misses %d)", h, len(contexts), eng.Stats.WarmMisses.Load())
	}
}

// What a request asks for (emulation, dialog policy) is applied to the ready page it takes, over the defaults it was
// made with.
func TestIntegrationWarmPageTakesTheSettingsOfTheRequest(t *testing.T) {
	srv := testServer(t)
	eng := warmEngine(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	sess, err := eng.Sessions.Create(ctx, SessionOptions{Name: "ask", Owner: "acme"}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Sessions.Close(sess.ID, "done") }()
	pg, err := sess.NewPage(ctx, PageOptions{
		Emulation:    &EmulationOptions{Viewport: &Viewport{Width: 640, Height: 480}, Timezone: "Asia/Tokyo", Locale: "fr-FR"},
		DialogPolicy: &DialogPolicy{Action: "dismiss"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if eng.Stats.WarmHits.Load() != 1 {
		t.Fatalf("the session did not start from a ready page (hits %d, misses %d)", eng.Stats.WarmHits.Load(), eng.Stats.WarmMisses.Load())
	}
	if sess.Name != "ask" || sess.Owner != "acme" || sess.Info().Owner != "acme" || !sess.Ephemeral {
		t.Fatalf("session %+v", sess.Info())
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/other"}); err != nil {
		t.Fatal(err)
	}
	if got := evalJSON(t, pg, `JSON.stringify([innerWidth, innerHeight, Intl.DateTimeFormat().resolvedOptions().timeZone, Intl.DateTimeFormat().resolvedOptions().locale])`); got != `"[640,480,\"Asia/Tokyo\",\"fr-FR\"]"` {
		t.Fatalf("emulation: %s", got)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/dialog"}); err != nil {
		t.Fatal(err)
	}
	if got := evalJSON(t, pg, `window.__r`); got != `false` {
		t.Fatalf("confirm() answered %s, want false from the dismiss policy", got)
	}
	if pg.DialogPolicy().Action != "dismiss" {
		t.Fatalf("dialog policy %+v", pg.DialogPolicy())
	}
	// The page counts as an open page and a page of the session from here on, and only from here on.
	if n := len(sess.Pages()); n != 1 {
		t.Fatalf("pages of the session: %d", n)
	}
	if n := eng.Instances()[0].openPages.Load(); n != 1 {
		t.Fatalf("open pages of the browser process: %d", n)
	}
	if got := eng.Sessions.List(true); len(got) != 1 || got[0].ID != sess.ID {
		t.Fatalf("sessions listed: %d", len(got))
	}
}

// A session that is limited to some hosts gets the URL policy on the documents of a ready page, as a page of its
// own would, even when the server has no policy of its own to switch it on.
func TestIntegrationWarmPageHonoursTheHostsOfTheSession(t *testing.T) {
	srv := testServer(t)
	u, _ := url.Parse(srv.URL)
	eng := warmEngine(t, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	open := func(opts SessionOptions) (*Session, *Page) {
		t.Helper()
		waitForWarmPages(t, eng, 2)
		sess, err := eng.Sessions.Create(ctx, opts, true)
		if err != nil {
			t.Fatal(err)
		}
		pg, err := sess.NewPage(ctx, PageOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return sess, pg
	}
	hits := eng.Stats.WarmHits.Load()
	sess, pg := open(SessionOptions{AllowedHosts: [][]string{{u.Hostname()}}})
	defer func() { _ = eng.Sessions.Close(sess.ID, "done") }()
	if !pg.intercept.enabled || !pg.intercept.policy {
		t.Fatalf("a session limited to hosts did not get the policy on its documents: enabled %v policy %v", pg.intercept.enabled, pg.intercept.policy)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: "http://localhost:" + u.Port() + "/"}); err == nil || AsError(err).Code != CodeURLDenied {
		t.Fatalf("navigation to a host outside the list: %v", err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/other"}); err != nil {
		t.Fatalf("navigation to a host of the list: %v", err)
	}

	plain, ppg := open(SessionOptions{})
	defer func() { _ = eng.Sessions.Close(plain.ID, "done") }()
	if ppg.intercept.policy {
		t.Fatal("a session without limits got the policy on its documents, which the server has no use for")
	}
	if eng.Stats.WarmHits.Load() != hits+2 {
		t.Fatalf("hits %d, want %d", eng.Stats.WarmHits.Load(), hits+2)
	}
}

// The downloads of a session that took a ready page go where a session of the same owner would have put them.
func TestIntegrationWarmPageDownloadsFollowTheOwner(t *testing.T) {
	eng := warmEngine(t, 1)
	ctx := context.Background()

	owned, err := eng.Sessions.Create(ctx, SessionOptions{Owner: "Acme Inc"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if eng.Stats.WarmHits.Load() != 1 {
		t.Fatal("no ready page was used")
	}
	want := filepath.Join(eng.DownloadDir(), "tenants", "Acme_Inc", owned.ID)
	if owned.DownloadDir() != want {
		t.Fatalf("download directory %s, want %s", owned.DownloadDir(), want)
	}
	if st, err := os.Stat(want); err != nil || !st.IsDir() {
		t.Fatalf("download directory missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(eng.DownloadDir(), owned.ID)); !os.IsNotExist(err) {
		t.Fatalf("the directory made before the owner was known is still there: %v", err)
	}
	_ = eng.Sessions.Close(owned.ID, "done")
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("download directory not removed: %v", err)
	}

	waitForWarmPages(t, eng, 1)
	plain, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if plain.DownloadDir() != filepath.Join(eng.DownloadDir(), plain.ID) {
		t.Fatalf("download directory %s", plain.DownloadDir())
	}
	_ = eng.Sessions.Close(plain.ID, "done")
}

// With no page ready the request makes its own, as it always did, and says so in the counters. A session that asks
// for what a ready page was not made with never takes one.
func TestIntegrationWarmPoolMissFallsBack(t *testing.T) {
	eng := warmEngine(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Take the only ready page away: the next session finds the pool empty.
	if slot := eng.Instances()[0].warm.take(); slot == nil {
		t.Fatal("no ready page to take")
	} else {
		defer slot.discard()
	}
	sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.NewPage(ctx, PageOptions{}); err != nil {
		t.Fatalf("a page of its own: %v", err)
	}
	_ = eng.Sessions.Close(sess.ID, "done")
	if eng.Stats.WarmMisses.Load() != 1 || eng.Stats.WarmHits.Load() != 0 {
		t.Fatalf("hits %d misses %d", eng.Stats.WarmHits.Load(), eng.Stats.WarmMisses.Load())
	}

	// The pool makes the page up again without anyone asking.
	waitForWarmPages(t, eng, 1)

	// A session that wants its own page options is not an eligible one: no counter moves and the ready page stays.
	no := false
	rec, err := eng.Sessions.Create(ctx, SessionOptions{RecordNetwork: &no}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rec.NewPage(ctx, PageOptions{}); err != nil {
		t.Fatal(err)
	}
	_ = eng.Sessions.Close(rec.ID, "done")
	if eng.Stats.WarmMisses.Load() != 1 || eng.Stats.WarmHits.Load() != 0 || eng.Instances()[0].warm.count() != 1 {
		t.Fatalf("hits %d misses %d ready %d", eng.Stats.WarmHits.Load(), eng.Stats.WarmMisses.Load(), eng.Instances()[0].warm.count())
	}

	// A ready page that took what it needs from a session that asked for page options of its own is not used:
	// the options of the page win, and the session opens a page the ordinary way.
	sess2, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := sess2.NewPage(ctx, PageOptions{RecordConsole: &no})
	if err != nil {
		t.Fatal(err)
	}
	if pg.recordConsole {
		t.Fatal("the console was recorded although the page asked not to")
	}
	_ = eng.Sessions.Close(sess2.ID, "done")
}

// Pages that are taken at the same moment get a page each, nothing is lost or shared, and when it is quiet again
// the browser has the ready pages it should and no others.
func TestIntegrationWarmPoolConcurrentClaims(t *testing.T) {
	srv := testServer(t)
	eng := warmEngine(t, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	before := pageTargets(t, eng)

	const requests = 8
	var wg sync.WaitGroup
	contexts := make([]string, requests)
	errs := make([]error, requests)
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
			if err != nil {
				errs[i] = err
				return
			}
			defer func() { _ = eng.Sessions.Close(sess.ID, "done") }()
			pg, err := sess.NewPage(ctx, PageOptions{})
			if err != nil {
				errs[i] = err
				return
			}
			if _, err := pg.Navigate(ctx, NavigateOptions{URL: fmt.Sprintf("%s/other?n=%d", srv.URL, i)}); err != nil {
				errs[i] = err
				return
			}
			contexts[i] = string(sess.BrowserContextID())
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		if seen[contexts[i]] {
			t.Fatalf("context %s used twice", contexts[i])
		}
		seen[contexts[i]] = true
	}
	if h, m := eng.Stats.WarmHits.Load(), eng.Stats.WarmMisses.Load(); h+m != requests || h < 1 {
		t.Fatalf("hits %d misses %d for %d requests", h, m, requests)
	}
	waitForWarmPages(t, eng, 2)
	deadline := time.Now().Add(20 * time.Second)
	for pageTargets(t, eng) != before && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := pageTargets(t, eng); got != before {
		t.Fatalf("page targets: %d, want %d: pages were left behind", got, before)
	}
	if n := eng.Instances()[0].openPages.Load(); n != 0 {
		t.Fatalf("open pages after the requests: %d", n)
	}
}

// A browser process that dies takes its ready pages with it, and its replacement keeps its own.
func TestIntegrationWarmPoolFollowsTheBrowser(t *testing.T) {
	eng := warmEngine(t, 1)
	old := eng.Instances()[0]
	old.cancel() // what a crash does to the process, as far as the engine can tell

	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		insts := eng.Instances()
		if len(insts) == 1 && insts[0] != old && insts[0].Healthy() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	fresh := eng.Instances()[0]
	if fresh == old || !fresh.Healthy() {
		t.Fatal("the browser was not replaced")
	}
	if old.warm.enabled() || old.warm.count() != 0 {
		t.Fatalf("the dead process still has a pool: enabled %v ready %d", old.warm.enabled(), old.warm.count())
	}
	waitForWarmPages(t, eng, 1)
	ctx := context.Background()
	sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Sessions.Close(sess.ID, "done") }()
	if _, err := sess.NewPage(ctx, PageOptions{}); err != nil {
		t.Fatal(err)
	}
	if eng.Stats.WarmHits.Load() != 1 {
		t.Fatalf("hits %d after the restart", eng.Stats.WarmHits.Load())
	}
}

// A process that is being retired keeps no page ready and makes no more; the one that replaces it starts its own.
func TestIntegrationWarmPoolEmptiesWhenTheBrowserDrains(t *testing.T) {
	eng := warmEngine(t, 2)
	first := eng.Instances()[0]
	if !first.startDraining() {
		t.Fatal("the instance was draining already")
	}
	if first.warm.count() != 0 || first.warm.enabled() {
		t.Fatalf("pool of a draining process: enabled %v ready %d", first.warm.enabled(), first.warm.count())
	}
	if first.startDraining() {
		t.Fatal("draining started twice")
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		insts := eng.Instances()
		if len(insts) == 1 && insts[0] != first && insts[0].Healthy() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if eng.Instances()[0] == first {
		t.Fatal("the draining process was not replaced")
	}
	waitForWarmPages(t, eng, 2)
}

// Stopping the engine ends the goroutine that keeps the pool full and leaves no page of the pool behind.
func TestIntegrationWarmPoolStopsWithTheEngine(t *testing.T) {
	eng := warmEngine(t, 2)
	pool := eng.Instances()[0].warm
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := eng.Stop(ctx); err != nil {
		t.Logf("stop: %v", err)
	}
	select {
	case <-pool.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the goroutine of the pool did not end")
	}
	if pool.count() != 0 || pool.enabled() {
		t.Fatalf("pool after stop: enabled %v ready %d", pool.enabled(), pool.count())
	}
	if !strings.Contains(fmt.Sprint(eng.Instances()[0].Info().WarmPages), "0") {
		t.Fatal("ready pages still reported")
	}
}
