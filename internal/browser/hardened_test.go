package browser

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func TestMergeFeatures(t *testing.T) {
	got := mergeFeatures([]string{"Translate", "BlinkGenPropertyTrees"}, []string{"Translate,Prerender2", " WebUSB "}, []string{"Prerender2"})
	if strings.Join(got, ",") != "Translate,BlinkGenPropertyTrees,Prerender2,WebUSB" {
		t.Fatalf("merge: %v", got)
	}
	flags := HardenedSwitches()
	if len(flags) != len(hardenedSwitches)+1 || !strings.HasPrefix(flags[len(flags)-1], "--disable-features=") {
		t.Fatalf("switches: %v", flags)
	}
	for _, f := range flags[:len(flags)-1] {
		if !strings.HasPrefix(f, "--") || strings.Contains(f, "=") {
			t.Fatalf("switch %q", f)
		}
	}
}

// TestHardenedProfileCommandLine starts a browser with browser.hardened and a
// --disable-features of its own and checks the process command line carries
// the profile, the defaults and the extra feature, then renders a page.
func TestHardenedProfileCommandLine(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if !bundled.Available() {
		if _, err := FindExecutable(""); err != nil {
			t.Skipf("no browser available: %v", err)
		}
	}
	cfg := config.Default()
	cfg.Browser.NoSandbox = true
	cfg.Browser.Hardened = true
	cfg.Browser.Args = []string{"--disable-features=WebGPU"}
	cfg.Browser.StartupTimeout = config.Duration(60 * time.Second)
	eng, err := New(Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("start engine: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = eng.Stop(ctx)
	})
	if !eng.Runtime().Hardened {
		t.Fatal("runtime info does not report the profile")
	}
	var pid int
	for _, inst := range eng.Instances() {
		if p := inst.Info().PID; p != 0 {
			pid = p
		}
	}
	if pid == 0 {
		t.Fatal("no browser pid")
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimRight(string(bytes.ReplaceAll(raw, []byte{0}, []byte{'\n'})), "\n"), "\n")
	has := func(prefix string) string {
		for _, a := range args {
			if strings.HasPrefix(a, prefix) {
				return a
			}
		}
		return ""
	}
	for _, want := range []string{"--disable-field-trial-config", "--disable-crash-reporter", "--deny-permission-prompts", "--disable-background-networking", "--disable-component-update", "--no-pings", "--metrics-recording-only"} {
		if has(want) == "" {
			t.Errorf("%s missing from %v", want, args)
		}
	}
	df := has("--disable-features=")
	for _, feat := range []string{"Translate", "BlinkGenPropertyTrees", "OptimizationHints", "MediaRouter", "WebUSB", "WebGPU"} {
		if !strings.Contains(df, feat) {
			t.Errorf("%s not in %s", feat, df)
		}
	}
	if n := strings.Count(strings.Join(args, "\n"), "--disable-features="); n != 1 {
		t.Errorf("disable-features given %d times", n)
	}
	// The profile must not cost rendering.
	sess, err := eng.Sessions.Create(ctx, SessionOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Sessions.Close(sess.ID, "test")
	pg, err := sess.NewPage(ctx, PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{HTML: `<html><body><h1 id="h">hardened</h1><script>document.getElementById('h').textContent += ' ' + (typeof navigator.usb === 'undefined' ? 'no-usb' : 'usb')</script></body></html>`}); err != nil {
		t.Fatal(err)
	}
	text, err := pg.Text(ctx, ElementRef{Selector: "#h"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "hardened") {
		t.Fatalf("rendered %q", text)
	}
	t.Logf("navigator.usb: %s", text)
}

// TestWaitFunctionUnderStrictCSP polls an expression on a page whose Content
// Security Policy forbids eval: the poller must compile the expression once,
// under the inspector's exemption, instead of evaluating it on every tick.
func TestWaitFunctionUnderStrictCSP(t *testing.T) {
	eng := testEngine(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-sm1'")
		fmt.Fprint(w, `<!doctype html><title>csp</title><p id="p">waiting</p><script nonce="sm1">setTimeout(() => { window.__ready = 42; document.getElementById('p').textContent = 'ready'; }, 400);</script>`)
	}))
	defer srv.Close()
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/"}); err != nil {
		t.Fatal(err)
	}
	w, err := pg.WaitFor(ctx, WaitOptions{Function: "window.__ready === 42 && window.__ready", Timeout: 10000})
	if err != nil {
		t.Fatalf("expression under csp: %v", err)
	}
	if string(w.Value) != "42" {
		t.Fatalf("value %s", w.Value)
	}
	if _, err := pg.WaitFor(ctx, WaitOptions{Function: "() => document.getElementById('p').textContent === 'ready'", Timeout: 10000}); err != nil {
		t.Fatalf("function under csp: %v", err)
	}
	// A multi-statement source still works where the page allows eval.
	if _, err := pg.WaitFor(ctx, WaitOptions{Function: "const n = window.__ready; n === 42", Timeout: 2000}); err == nil {
		t.Log("statements evaluated despite the policy")
	}
}
