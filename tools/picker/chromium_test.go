package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

// This loads the extension into a browser as an unpacked extension and uses it:
// the browser's own reading of the manifest, the scripts put into a page, the
// settings that are stored, clicks made with the mouse, the request that the
// background script sends to the server and what the options page keeps.
//
// Chromium and Chrome for Testing load unpacked extensions from the command
// line. The Google Chrome that people install does not, from version 137, so
// with that as the browser this is skipped, unless
// SURFMONKEY_PICKER_REQUIRE_EXTENSION is set, which says that a skip is a
// failure (the workflow of the picker sets it). SURFMONKEY_PICKER_CHROMIUM names
// the browser to use; the browser of the other tests is used if it is not set.
//
// What it cannot do is press the toolbar button, which the browser keeps for the
// person: the scripts are put into the page with the call that the button's
// handler makes, from the options page (the handler itself is run against a
// stand-in in extension_test.go). The permission of activeTab, and the one that
// the options page asks for, are given in the manifest of the copy that is
// loaded, because the browser asks a person for them.

// evalIn runs a script in the page of ctx, waits for the promise that it
// returns, and decodes the result.
func evalIn[T any](ctx context.Context, t *testing.T, js string) T {
	t.Helper()
	v, err := chromedp.Run(ctx, chromedp.Evaluate[T](js, chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("%v\n%s", err, js)
	}
	return v
}

// spot is a place in a page that a click can be sent to, and whether what is
// there is the thing that was looked for.
type spot struct {
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	OK bool    `json:"ok"`
}

// clickAt presses and releases the mouse over a place of the page.
func clickAt(ctx context.Context, t *testing.T, s spot, what string) {
	t.Helper()
	if !s.OK {
		t.Fatalf("something else is where %s is, at %.0f,%.0f", what, s.X, s.Y)
	}
	if _, err := chromedp.Run(ctx, chromedp.MouseClickXY(s.X, s.Y)); err != nil {
		t.Fatal(err)
	}
}

// eventually runs a script until it returns true.
func eventually(ctx context.Context, t *testing.T, what, js string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if evalIn[bool](ctx, t, js) {
			return
		}
	}
	t.Fatalf("it did not happen: %s\n%s", what, js)
}

const (
	panelRoot = `document.getElementById("__surfmonkey-picker").shadowRoot`
	panelHost = `document.getElementById("__surfmonkey-picker")`
)

// elementSpot is the place of an element of the page.
func elementSpot(sel string) string {
	return `(function () {
		var e = document.querySelector(` + jsString(sel) + `);
		e.scrollIntoView({ block: "center" });
		var b = e.getBoundingClientRect();
		var x = b.left + Math.min(b.width / 2, 40), y = b.top + b.height / 2;
		return { x: x, y: y, ok: document.elementFromPoint(x, y) === e };
	})()`
}

// buttonSpot is the place of a button of the panel, which the page sees as the
// panel itself.
func buttonSpot(text string) string {
	return `(function () {
		var all = ` + panelRoot + `.querySelectorAll("button");
		for (var i = 0; i < all.length; i++) {
			if (all[i].textContent !== ` + jsString(text) + `) continue;
			all[i].scrollIntoView({ block: "center" });
			var b = all[i].getBoundingClientRect();
			var x = b.left + b.width / 2, y = b.top + b.height / 2;
			return { x: x, y: y, ok: document.elementFromPoint(x, y) === ` + panelHost + ` };
		}
		return { x: 0, y: 0, ok: false };
	})()`
}

func TestTheExtensionInChromium(t *testing.T) {
	h := browserHarness(t)
	exe := os.Getenv("SURFMONKEY_PICKER_CHROMIUM")
	if exe == "" {
		var err error
		if exe, err = browser.FindExecutable(""); err != nil {
			t.Skipf("no browser: %v", err)
		}
	}
	skip := func(format string, args ...any) {
		t.Helper()
		if os.Getenv("SURFMONKEY_PICKER_REQUIRE_EXTENSION") != "" {
			t.Fatalf(format, args...)
		}
		t.Skipf(format, args...)
	}

	// The extension, with the permissions that a person would give.
	dir := t.TempDir()
	files, err := extensionFiles("chrome", "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	ms, err := parseObject(files["manifest.json"])
	if err != nil {
		t.Fatal(err)
	}
	// A key of its own gives the extension an id that the test knows (the first
	// half of the SHA-256 of the key, written with the letters a to p), so that
	// it is not taken for one of the extensions that a Google Chrome ships with
	// and starts by itself, which have service workers too.
	key := []byte("the element picker of the tests")
	sum := sha256.Sum256(key)
	ours := make([]byte, 0, 32)
	for _, b := range sum[:16] {
		ours = append(ours, 'a'+b>>4, 'a'+b&0x0f)
	}
	ms = setMember(ms, "key", base64.StdEncoding.EncodeToString(key))
	if files["manifest.json"], err = writeObject(setMember(ms, "host_permissions", []string{"http://127.0.0.1/*"})); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	opts := append([]chromedp.ExecAllocatorOption(nil), chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts,
		chromedp.ExecPath(exe),
		chromedp.Flag("headless", "new"),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-extensions", false),
		chromedp.Flag("disable-features", "Translate,DisableLoadExtensionCommandLineSwitch"),
		chromedp.Flag("disable-extensions-except", dir),
		chromedp.Flag("load-extension", dir),
		chromedp.UserDataDir(t.TempDir()),
		chromedp.WindowSize(1200, 900),
	)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	pageCtx, cancelPage := chromedp.NewContext(allocCtx)
	defer cancelPage()
	pageCtx, cancelTimeout := context.WithTimeout(pageCtx, 2*time.Minute)
	defer cancelTimeout()

	page := h.page("shop-extension", shopPage)
	if _, err := chromedp.Run(pageCtx, chromedp.Navigate(page)); err != nil {
		t.Fatalf("the browser did not start: %v", err)
	}

	// The extension is there when its service worker is.
	var id string
	for end := time.Now().Add(15 * time.Second); id == "" && time.Now().Before(end); {
		infos, err := chromedp.Targets(pageCtx)
		if err != nil {
			t.Fatal(err)
		}
		for _, info := range infos {
			if info.Type == "service_worker" && strings.HasPrefix(info.URL, "chrome-extension://"+string(ours)+"/") {
				id = string(ours)
			}
		}
		if id == "" {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if id == "" {
		skip("this browser did not load the extension (%s): Google Chrome 137 and later do not load unpacked extensions from the command line, Chrome for Testing and Chromium do", exe)
	}
	t.Logf("the extension %s is loaded in %s", id, exe)

	// The page of the options is the one place that the test can run the calls
	// of the extension from.
	optionsCtx, cancelOptions := chromedp.NewContext(pageCtx)
	defer cancelOptions()
	if _, err := chromedp.Run(optionsCtx, chromedp.Navigate("chrome-extension://"+id+"/options.html")); err != nil {
		t.Fatalf("the options page: %v", err)
	}
	if got := evalIn[map[string]any](optionsCtx, t, `chrome.runtime.getManifest()`); got["version"] != "9.9.9" || got["manifest_version"] != float64(3) {
		t.Errorf("the browser read the manifest as %v", got)
	}

	// Pages that the browser keeps for itself cannot be scripted, which is what
	// the handler of the button expects when it catches the failure.
	refused := evalIn[string](optionsCtx, t, `(async function () {
		var tab = await chrome.tabs.create({ url: "chrome://version" });
		try {
			await chrome.scripting.executeScript({ target: { tabId: tab.id }, files: ["core.js"] });
			return "scripted";
		} catch (e) {
			return "refused: " + e.message;
		} finally {
			await chrome.tabs.remove(tab.id);
		}
	})()`)
	if !strings.HasPrefix(refused, "refused: ") {
		t.Errorf("a page of the browser: %s", refused)
	}

	// The settings that the options page keeps, and the picker put into the
	// page the way that the button does it.
	const press = `(async function () {
		var tabs = (await chrome.tabs.query({})).filter(function (t) { return t.url === PAGE; });
		if (tabs.length !== 1) return "tabs: " + tabs.length;
		await chrome.scripting.executeScript({ target: { tabId: tabs[0].id }, files: ["core.js", "ui.js", "content.js"] });
		return "ok";
	})()`
	pressButton := func() {
		t.Helper()
		if got := evalIn[string](optionsCtx, t, strings.ReplaceAll(press, "PAGE", jsString(page))); got != "ok" {
			t.Fatalf("the scripts were not put into the page: %s", got)
		}
	}
	evalIn[bool](optionsCtx, t, `chrome.storage.local.set({ server: `+jsString(h.base)+`, key: "ext-key" }).then(function () { return true; })`)
	evalIn[chromedp.Void](pageCtx, t, `window.__pageClicks = 0; document.addEventListener("click", function () { window.__pageClicks++; });`)
	pressButton()
	eventually(pageCtx, t, "the panel is in the page", `!!`+panelHost)

	// Real clicks, as a person makes them, pick elements and the page does not
	// get them.
	clickAt(pageCtx, t, evalIn[spot](pageCtx, t, elementSpot(".products li:nth-child(1) h3")), "the title")
	eventually(pageCtx, t, "the title is picked", `Array.prototype.some.call(`+panelRoot+`.querySelectorAll("input.name"), function (e) { return e.value === "title"; })`)
	clickAt(pageCtx, t, evalIn[spot](pageCtx, t, elementSpot(".products li:nth-child(1) .price")), "the price")
	eventually(pageCtx, t, "the price is picked", `Array.prototype.some.call(`+panelRoot+`.querySelectorAll("input.name"), function (e) { return e.value === "price"; })`)
	if n := evalIn[float64](pageCtx, t, `window.__pageClicks`); n != 0 {
		t.Errorf("the page got %v clicks while the picker was picking", n)
	}

	// The request that the panel shows is the one that the picker makes when it
	// is run by the server's own browser.
	want := h.runPicker(t, page, `
		pick(".products li:nth-child(1) h3");
		pick(".products li:nth-child(1) .price");
		return state();`)
	var request map[string]any
	shown := evalIn[string](pageCtx, t, panelRoot+`.querySelector("textarea.out").value`)
	if err := json.Unmarshal([]byte(shown), &request); err != nil {
		t.Fatalf("%v\n%s", err, shown)
	}
	if !reflect.DeepEqual(request, want.Request) {
		t.Fatalf("the panel in the extension shows\n%s\nthe picker of the server's browser makes\n%s", describe(request), describe(want.Request))
	}
	if ext := h.verify(t, want); ext.Total != 3 || ext.Items[0]["title"] != "Anvil" || ext.Items[1]["price"] != "$4.50" || ext.Items[2]["price"] != nil {
		t.Errorf("the server finds %s", describe(ext.Items))
	}

	// "Run on my server" is sent by the background script, to the server that
	// was set, with the key that was set.
	before := len(h.recorded())
	clickAt(pageCtx, t, evalIn[spot](pageCtx, t, buttonSpot("Run on my server")), "the Run button")
	eventually(pageCtx, t, "the answer of the server is shown", `Array.prototype.some.call(`+panelRoot+`.querySelectorAll("pre"), function (p) { return /^HTTP 200: 3 of 3 items/.test(p.textContent); })`)
	calls := h.recorded()[before:]
	if len(calls) != 1 || calls[0].Header.Get("X-API-Key") != "ext-key" || calls[0].Header.Get("Content-Type") != "application/json" {
		t.Fatalf("the server got %d requests: %+v", len(calls), calls)
	}
	var sent map[string]any
	if err := json.Unmarshal(calls[0].Body, &sent); err != nil || !reflect.DeepEqual(sent, want.Request) {
		t.Errorf("the server was sent %s (%v), not\n%s", calls[0].Body, err, describe(want.Request))
	}

	// Close puts the panel away and gives the page its clicks back.
	clickAt(pageCtx, t, evalIn[spot](pageCtx, t, buttonSpot("Close")), "the Close button")
	eventually(pageCtx, t, "the panel is gone", `!`+panelHost)
	clickAt(pageCtx, t, evalIn[spot](pageCtx, t, elementSpot(".products li:nth-child(1) h3")), "the title")
	if n := evalIn[float64](pageCtx, t, `window.__pageClicks`); n != 1 {
		t.Errorf("after Close the page got %v clicks, want 1", n)
	}

	// Pressing the button puts the picker in, pressing it again puts it away,
	// and it is never there twice.
	for i, wantPanels := range []float64{1, 0, 1} {
		pressButton()
		time.Sleep(400 * time.Millisecond)
		if n := evalIn[float64](pageCtx, t, `document.querySelectorAll("#__surfmonkey-picker").length`); n != wantPanels {
			t.Errorf("after press %d there are %v panels, want %v", i+1, n, wantPanels)
		}
	}

	// The options page keeps the address that it is given, as an origin, and
	// the key without the spaces around it. The click is a real one, which the
	// browser needs for the permission that the page asks for.
	evalIn[bool](optionsCtx, t, `(function () {
		document.getElementById("server").value = `+jsString(h.base+"/ignored/path")+`;
		document.getElementById("key").value = " second ";
		return true;
	})()`)
	clickAt(optionsCtx, t, evalIn[spot](optionsCtx, t, `(function () {
		var b = document.getElementById("save").getBoundingClientRect();
		var x = b.left + b.width / 2, y = b.top + b.height / 2;
		return { x: x, y: y, ok: document.elementFromPoint(x, y) === document.getElementById("save") };
	})()`), "the Save button")
	eventually(optionsCtx, t, "the settings are saved", `document.getElementById("status").textContent === "Saved."`)
	stored := evalIn[map[string]any](optionsCtx, t, `chrome.storage.local.get({ server: "", key: "" })`)
	if stored["server"] != h.base || stored["key"] != "second" {
		t.Errorf("stored = %v", stored)
	}

	// An address that is not one is refused, and what was kept stays.
	evalIn[bool](optionsCtx, t, `(function () { document.getElementById("server").value = "ftp://example.com"; return true; })()`)
	clickAt(optionsCtx, t, evalIn[spot](optionsCtx, t, `(function () {
		var b = document.getElementById("save").getBoundingClientRect();
		var x = b.left + b.width / 2, y = b.top + b.height / 2;
		return { x: x, y: y, ok: document.elementFromPoint(x, y) === document.getElementById("save") };
	})()`), "the Save button")
	eventually(optionsCtx, t, "the address is refused", `document.getElementById("status").textContent === "Use an http or https address."`)
	if stored := evalIn[map[string]any](optionsCtx, t, `chrome.storage.local.get({ server: "", key: "" })`); stored["server"] != h.base {
		t.Errorf("a refused address changed what was kept: %v", stored)
	}
}
