package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// The scripts of the extension need the extension API of the browser, which a
// page does not have. These run them in a page with a stand-in for it, so what
// they do with the messages, the storage and the permissions is looked at; that
// the browser lets an installed extension do it is not something that this
// proves.

func extensionSource(t *testing.T, name string) string {
	t.Helper()
	src, err := readAsset("extension/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// storageStub is the part of the stand-in that keeps what an extension stores.
const storageStub = `
var store = {};
var stored = [];
function area() {
  return {
    get: function (defaults) {
      var r = {};
      var k;
      for (k in defaults) r[k] = defaults[k];
      for (k in store) r[k] = store[k];
      return Promise.resolve(r);
    },
    set: function (o) { stored.push(o); for (var k in o) store[k] = o[k]; return Promise.resolve(); }
  };
}
`

func TestTheBackgroundScript(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	before := len(h.recorded())
	request := map[string]any{"url": page, "root": "ul.products > li.product", "fields": []any{map[string]any{"name": "title", "selector": "h3.title"}}}
	js, _ := json.Marshal(request)

	var out map[string]any
	mustUnmarshal(t, h.evaluate(t, page, `(function () {
		`+storageStub+`
		var listeners = {};
		var executed = [];
		var badges = [];
		var failing = false;
		var chrome = {
		  runtime: { id: "ext-1", onMessage: { addListener: function (f) { listeners.message = f; } } },
		  action: {
		    onClicked: { addListener: function (f) { listeners.clicked = f; } },
		    setBadgeText: function (o) { badges.push(o); },
		    setTitle: function (o) { badges.push(o); }
		  },
		  scripting: { executeScript: function (o) { executed.push(o); return failing ? Promise.reject(new Error("Cannot access")) : Promise.resolve([]); } },
		  storage: { local: { get: area().get } }
		};
		`+extensionSource(t, "background.js")+`
		var request = `+string(js)+`;
		function ask(message, sender) {
		  return new Promise(function (resolve) {
		    var asynchronous = listeners.message(message, sender, resolve);
		    if (asynchronous !== true) resolve({ notAnswered: asynchronous });
		  });
		}
		var mine = { id: "ext-1", tab: { id: 7 } };
		var run = { type: "surfmonkey-picker:run", request: request };
		var out = {};
		return (async function () {
		  listeners.clicked({ id: 7 });
		  listeners.clicked(null);
		  listeners.clicked({});
		  out.executed = executed.slice();
		  failing = true;
		  listeners.clicked({ id: 9 });
		  await new Promise(function (r) { setTimeout(r, 20); });
		  out.badges = badges;

		  store = { server: location.origin + "///", key: "k-123" };
		  out.answer = await ask(run, mine);
		  store = { server: location.origin, key: "" };
		  out.withoutKey = await ask(run, mine);
		  store = { server: location.origin, key: "k-123" };
		  out.strangerAnswer = await ask(run, { id: "other", tab: { id: 1 } });
		  out.noTab = await ask(run, { id: "ext-1" });
		  out.otherType = await ask({ type: "else", request: request }, mine);
		  out.noMessage = await ask(null, mine);
		  out.notARequest = await ask({ type: "surfmonkey-picker:run", request: "x" }, mine);
		  out.noURL = await ask({ type: "surfmonkey-picker:run", request: {} }, mine);
		  store = { server: "" };
		  out.noServer = await ask(run, mine);
		  store = { server: "http://127.0.0.1:1" };
		  out.unreachable = await ask(run, mine);
		  store = { server: location.origin + "/fixture/shop" };
		  out.text = await ask(run, mine);
		  return out;
		})();
	})()`), &out)

	executed, _ := out["executed"].([]any)
	if len(executed) != 1 {
		t.Fatalf("the button put the picker into %d pages: %v", len(executed), out["executed"])
	}
	first, _ := executed[0].(map[string]any)
	if first["target"].(map[string]any)["tabId"] != float64(7) || !strings.Contains(describe(first["files"]), `"core.js"`) || len(first["files"].([]any)) != 3 {
		t.Errorf("executeScript = %v", first)
	}
	badges, _ := out["badges"].([]any)
	if len(badges) != 2 || badges[0].(map[string]any)["text"] != "!" || badges[0].(map[string]any)["tabId"] != float64(9) || !strings.Contains(badges[1].(map[string]any)["title"].(string), "cannot run on this page") {
		t.Errorf("a page that cannot be scripted is said on the button: %v", out["badges"])
	}

	answer, _ := out["answer"].(map[string]any)
	if answer["status"] != float64(200) || answer["body"].(map[string]any)["total"] != float64(3) {
		t.Errorf("answer = %v", out["answer"])
	}
	if wk, _ := out["withoutKey"].(map[string]any); wk["status"] != float64(200) {
		t.Errorf("without a key = %v", out["withoutKey"])
	}
	// The same server answered twice, with and without a key, and was sent the
	// request as the picker wrote it.
	calls := h.recorded()[before:]
	if len(calls) != 2 {
		t.Fatalf("the server received %d requests", len(calls))
	}
	if calls[0].Header.Get("X-API-Key") != "k-123" || calls[1].Header.Get("X-API-Key") != "" {
		t.Errorf("keys sent: %q and %q", calls[0].Header.Get("X-API-Key"), calls[1].Header.Get("X-API-Key"))
	}
	if calls[0].Header.Get("Content-Type") != "application/json" {
		t.Errorf("Content-Type = %q", calls[0].Header.Get("Content-Type"))
	}
	var sent map[string]any
	_ = json.Unmarshal(calls[0].Body, &sent)
	if sent["root"] != request["root"] || sent["url"] != page {
		t.Errorf("the server was sent %s", calls[0].Body)
	}

	// Only the picker of this extension, in a tab, is answered.
	for _, k := range []string{"strangerAnswer", "noTab", "otherType", "noMessage"} {
		if m, _ := out[k].(map[string]any); m["notAnswered"] != false {
			t.Errorf("%s was answered: %v", k, out[k])
		}
	}
	for _, k := range []string{"notARequest", "noURL"} {
		if m, _ := out[k].(map[string]any); m["error"] != "That is not a request." {
			t.Errorf("%s = %v", k, out[k])
		}
	}
	if m, _ := out["noServer"].(map[string]any); m["error"] != "Set the server in the options of the extension first." {
		t.Errorf("noServer = %v", out["noServer"])
	}
	if m, _ := out["unreachable"].(map[string]any); !strings.Contains(m["error"].(string), "Could not reach the server") {
		t.Errorf("unreachable = %v", out["unreachable"])
	}
	if m, _ := out["text"].(map[string]any); m["status"] != float64(404) || !strings.Contains(m["body"].(string), "not found") {
		t.Errorf("a body that is not JSON is passed on as text: %v", out["text"])
	}
}

func TestTheContentScript(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	var out map[string]any
	mustUnmarshal(t, h.evaluate(t, page, `(function () {
		`+storageStub+`
		var started = [];
		var sent = [];
		var gets = 0;
		var chrome = {
		  storage: { local: { get: function (d) { gets++; return area().get(d); } } },
		  runtime: { sendMessage: function (m) { sent.push(m); return Promise.resolve({ status: 200, body: "ok" }); } }
		};
		function load() {
		  started = [];
		  window.__surfmonkeyPicker = { core: {}, start: function (o) { started.push(o); } };
		  `+extensionSource(t, "content.js")+`
		}
		var out = {};
		return (async function () {
		  store = { server: "http://sm.test:9876", key: "k" };
		  load();
		  await new Promise(function (r) { setTimeout(r, 20); });
		  out.server = started[0].server;
		  out.hasKey = started[0].hasKey;
		  out.answer = await started[0].run({ url: "x" });
		  out.sent = sent[0];
		  store = {};
		  load();
		  await new Promise(function (r) { setTimeout(r, 20); });
		  out.defaultServer = started[0].server;
		  out.defaultKey = started[0].hasKey;
		  // Without the picker's scripts it does nothing, and reads nothing.
		  var reads = gets;
		  delete window.__surfmonkeyPicker;
		  `+extensionSource(t, "content.js")+`
		  await new Promise(function (r) { setTimeout(r, 20); });
		  out.readsWithoutPicker = gets - reads;
		  return out;
		})();
	})()`), &out)
	if out["server"] != "http://sm.test:9876" || out["hasKey"] != true {
		t.Errorf("server = %v, key = %v", out["server"], out["hasKey"])
	}
	if out["defaultServer"] != "http://localhost:9876" || out["defaultKey"] != false {
		t.Errorf("without settings: server = %v, key = %v", out["defaultServer"], out["defaultKey"])
	}
	if sent, _ := out["sent"].(map[string]any); sent["type"] != "surfmonkey-picker:run" || sent["request"].(map[string]any)["url"] != "x" {
		t.Errorf("the message sent = %v", out["sent"])
	}
	if ans, _ := out["answer"].(map[string]any); ans["status"] != float64(200) {
		t.Errorf("the answer is passed on: %v", out["answer"])
	}
	if out["readsWithoutPicker"] != float64(0) {
		t.Errorf("without the picker the content script read the settings anyway")
	}
}

func TestTheOptionsPage(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	html := extensionSource(t, "options.html")
	body := regexp.MustCompile(`(?s)<body>(.*)</body>`).FindStringSubmatch(html)
	if body == nil {
		t.Fatal("options.html has no body")
	}
	markup := regexp.MustCompile(`(?s)<script[^>]*></script>`).ReplaceAllString(body[1], "")

	var out map[string]any
	mustUnmarshal(t, h.evaluate(t, page, `(function () {
		document.body.innerHTML = `+jsString(markup)+`;
		`+storageStub+`
		store = { server: "http://old.test:1", key: "old" };
		var requested = [];
		var inClick = false;
		var calledInClick = [];
		var grant = true;
		var reject = false;
		var chrome = {
		  storage: { local: { get: area().get, set: area().set } },
		  permissions: { request: function (o) {
		    requested.push(o);
		    calledInClick.push(inClick);
		    return reject ? Promise.reject(new Error("the browser said no")) : Promise.resolve(grant);
		  } }
		};
		`+extensionSource(t, "options.js")+`
		var out = {};
		var el = function (id) { return document.getElementById(id); };
		function save(server, key) {
		  el("server").value = server;
		  el("key").value = key;
		  inClick = true;
		  el("save").click();
		  inClick = false;
		  return new Promise(function (r) { setTimeout(function () { r(el("status").textContent); }, 20); });
		}
		return (async function () {
		  await new Promise(function (r) { setTimeout(r, 20); });
		  out.loaded = [el("server").value, el("key").value];
		  out.saved = await save("http://localhost:9876/some/path?x=1", " k2 ");
		  out.requested = requested.slice();
		  out.stored = stored.slice();
		  out.shown = el("server").value;
		  out.calledInClick = calledInClick.slice();
		  stored.length = 0;
		  grant = false;
		  out.denied = await save("https://sm.example.com", "k3");
		  out.storedAfterDenied = stored.length;
		  grant = true;
		  out.notAnAddress = await save("not a url", "k");
		  out.notHTTP = await save("ftp://x.test", "k");
		  out.storedAfterInvalid = stored.length;
		  var asked = requested.length;
		  out.cleared = await save("  ", "k4");
		  out.askedToClear = requested.length - asked;
		  out.storedToClear = stored.slice();
		  reject = true;
		  out.rejected = await save("http://localhost:1", "k");
		  return out;
		})();
	})()`), &out)

	if !sameJSON(out["loaded"], []any{"http://old.test:1", "old"}) {
		t.Errorf("the page opens with %v", out["loaded"])
	}
	if out["saved"] != "Saved." || out["shown"] != "http://localhost:9876" {
		t.Errorf("saved = %v, shows %v", out["saved"], out["shown"])
	}
	if !sameJSON(out["requested"], []any{map[string]any{"origins": []any{"http://localhost:9876/*"}}}) {
		t.Errorf("the permission asked for = %v", out["requested"])
	}
	if !sameJSON(out["stored"], []any{map[string]any{"server": "http://localhost:9876", "key": "k2"}}) {
		t.Errorf("stored = %v", out["stored"])
	}
	// A browser only gives a permission when it is asked for in the click.
	if calls, _ := out["calledInClick"].([]any); len(calls) == 0 || calls[0] != true {
		t.Errorf("the permission is not asked for within the click: %v", out["calledInClick"])
	}
	if out["denied"] != "The extension needs your permission to reach that server." || out["storedAfterDenied"] != float64(0) {
		t.Errorf("when the permission is refused: %v (stored %v)", out["denied"], out["storedAfterDenied"])
	}
	if out["notAnAddress"] != "That is not an address." || out["notHTTP"] != "Use an http or https address." || out["storedAfterInvalid"] != float64(0) {
		t.Errorf("invalid addresses: %v, %v (stored %v)", out["notAnAddress"], out["notHTTP"], out["storedAfterInvalid"])
	}
	if out["cleared"] != "Saved." || out["askedToClear"] != float64(0) || !sameJSON(out["storedToClear"], []any{map[string]any{"server": "", "key": "k4"}}) {
		t.Errorf("clearing the server: %v, asked %v, stored %v", out["cleared"], out["askedToClear"], out["storedToClear"])
	}
	if out["rejected"] != "the browser said no" {
		t.Errorf("a failure of the browser is shown: %v", out["rejected"])
	}
}
