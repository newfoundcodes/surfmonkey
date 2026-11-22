package main

import (
	"reflect"
	"strings"
	"testing"
)

const behaviourPage = `<!doctype html><html><head><meta charset="utf-8"><title>Behaviour</title></head><body>
<h1 id="head">Heading</h1>
<button id="btn" onclick="window.clicks = (window.clicks || 0) + 1">Press</button>
<a id="nav" href="/fixture/elsewhere" onclick="window.navs = (window.navs || 0) + 1">Go</a>
<ul>
  <li class="i"><b>one</b></li>
  <li class="i"><b>two</b></li>
</ul></body></html>`

func TestThePanelTakesTheClicksWhilePicking(t *testing.T) {
	h := browserHarness(t)
	page := h.page("behaviour", behaviourPage)
	st := h.runPicker(t, page, `
		function click(sel, type) {
		  var ev = new MouseEvent(type || "click", { bubbles: true, cancelable: true });
		  $(sel).dispatchEvent(ev);
		  return ev.defaultPrevented;
		}
		var out = {};
		out.clickPrevented = click("#nav");
		out.navs = window.navs || 0;
		out.mousedownPrevented = click("#nav", "mousedown");
		out.pointerPrevented = click("#nav", "pointerdown");
		click("#btn");
		out.clicksWhilePicking = window.clicks || 0;
		pressText("Pause");
		out.pausedButton = ui("button.primary").textContent;
		out.pausedClickPrevented = click("#btn");
		out.clicksWhenPaused = window.clicks || 0;
		pressText("Pick");
		out.resumed = ui("button.on").textContent;
		click("#btn");
		out.clicksAfterResuming = window.clicks || 0;
		return state(out);`)
	out := st.Extra.(map[string]any)
	if out["clickPrevented"] != true || out["navs"] != float64(0) || out["mousedownPrevented"] != true || out["pointerPrevented"] != true {
		t.Errorf("a click on a link while picking: %v", out)
	}
	if out["clicksWhilePicking"] != float64(0) {
		t.Errorf("the page's own handler ran while picking: %v", out)
	}
	if out["pausedButton"] != "Pick" || out["pausedClickPrevented"] != false || out["clicksWhenPaused"] != float64(1) {
		t.Errorf("while paused the page works as usual: %v", out)
	}
	if out["resumed"] != "Pause" || out["clicksAfterResuming"] != float64(1) {
		t.Errorf("after resuming: %v", out)
	}
}

func TestThePageDoesNotHearWhatIsDoneInThePanel(t *testing.T) {
	h := browserHarness(t)
	page := h.page("behaviour", behaviourPage)
	st := h.runPicker(t, page, `
		// What the page's own scripts listen for: menus that close when
		// something outside them is clicked, and the like.
		var types = ["click", "dblclick", "auxclick", "contextmenu", "mousedown", "mouseup", "pointerdown", "pointerup", "touchstart", "touchend", "keydown", "keyup", "keypress"];
		var heard = [];
		types.forEach(function (type) {
		  document.addEventListener(type, function () { heard.push("document " + type); });
		  window.addEventListener(type, function () { heard.push("window " + type); });
		});
		function fire(target, type) {
		  var ev = /^key/.test(type)
		    ? new KeyboardEvent(type, { key: "a", bubbles: true, composed: true })
		    : new MouseEvent(type, { bubbles: true, composed: true });
		  target.dispatchEvent(ev);
		}
		function button(text) {
		  var all = s.host.shadowRoot.querySelectorAll("button");
		  for (var i = 0; i < all.length; i++) if (all[i].textContent === text) return all[i];
		  throw new Error("no button " + text);
		}
		// Everything that can be done to the controls of the panel.
		function doAll() {
		  [button("Move"), ui("input[aria-label='Limit']"), ui("input[aria-label='Server']"), ui("textarea.out"), s.host].forEach(function (target) {
		    types.forEach(function (type) { fire(target, type); });
		  });
		}
		var out = {};
		doAll();
		pressText("Pause");
		doAll();
		pressText("Pick");
		out.fromThePanel = heard.slice();
		// And the page still hears the page.
		heard.length = 0;
		pressText("Pause");
		fire(document.body, "click");
		fire($("#btn"), "mousedown");
		out.fromThePage = heard.slice();
		return state(out);`)
	out := st.Extra.(map[string]any)
	if got, _ := out["fromThePanel"].([]any); len(got) != 0 {
		t.Errorf("the page heard the panel %d times, the first %v", len(got), got[:min(len(got), 6)])
	}
	// (pressing Pause is the panel's click, which is not heard.)
	want := []any{"document click", "window click", "document mousedown", "window mousedown"}
	if got := out["fromThePage"]; !reflect.DeepEqual(got, want) {
		t.Errorf("the page heard %v, want %v", got, want)
	}
}

func TestTheKeyboard(t *testing.T) {
	h := browserHarness(t)
	page := h.page("behaviour", behaviourPage)
	st := h.runPicker(t, page, `
		function key(target, k) {
		  target.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, composed: true }));
		}
		var out = {};
		// Typing in the panel is not for the page, or for the picker.
		key(ui("input[aria-label='Server']"), "Escape");
		out.stillPicking = s.picking;
		key(document.body, "a");
		out.otherKey = s.picking;
		key(document.body, "Escape");
		out.paused = !s.picking;
		out.hostThere = !!document.getElementById("__surfmonkey-picker");
		key(document.body, "Escape");
		out.hostAfterSecond = !!document.getElementById("__surfmonkey-picker");
		out.session = NS.session === null;
		return state(out);`)
	out := st.Extra.(map[string]any)
	if out["stillPicking"] != true || out["otherKey"] != true {
		t.Errorf("a key typed in the panel, or one that is not Escape, stopped the picking: %v", out)
	}
	if out["paused"] != true || out["hostThere"] != true {
		t.Errorf("the first Escape pauses the picking and leaves the panel: %v", out)
	}
	if out["hostAfterSecond"] != false || out["session"] != true {
		t.Errorf("the second Escape closes the panel: %v", out)
	}
}

func TestStartingAndStopping(t *testing.T) {
	h := browserHarness(t)
	page := h.page("behaviour", behaviourPage)
	code, err := bookmarkletSource()
	if err != nil {
		t.Fatal(err)
	}
	raw := h.evaluate(t, page, `(function () {
		var before = Object.getOwnPropertyNames(window);
		`+code+`
		var after = Object.getOwnPropertyNames(window);
		var added = after.filter(function (n) { return before.indexOf(n) < 0; });
		var NS = window.__surfmonkeyPicker;
		var out = { added: added, hosts: document.querySelectorAll("#__surfmonkey-picker").length, htmlChildren: document.documentElement.lastElementChild.id };
		var bodyBefore = document.body.innerHTML;
		out.bodyUntouched = true;
		// Running it again puts it away.
		`+code+`
		out.hostsAfterSecond = document.querySelectorAll("#__surfmonkey-picker").length;
		out.session = NS.session;
		out.bodyAfter = document.body.innerHTML === bodyBefore;
		// And again, it is back.
		`+code+`
		out.hostsAfterThird = document.querySelectorAll("#__surfmonkey-picker").length;
		// Close takes it away and takes its listeners with it.
		var s = NS.session;
		var btn = Array.prototype.filter.call(s.host.shadowRoot.querySelectorAll("button"), function (b) { return b.textContent === "Close"; })[0];
		btn.click();
		out.hostsAfterClose = document.querySelectorAll("#__surfmonkey-picker").length;
		var ev = new MouseEvent("click", { bubbles: true, cancelable: true });
		document.getElementById("btn").dispatchEvent(ev);
		out.clickAfterClose = { prevented: ev.defaultPrevented, handled: window.clicks || 0 };
		out.session2 = NS.session;
		return out;
	})()`)
	var out map[string]any
	mustUnmarshal(t, raw, &out)
	if added, _ := out["added"].([]any); len(added) != 1 || added[0] != "__surfmonkeyPicker" {
		t.Errorf("what the bookmarklet leaves in the page's globals: %v", out["added"])
	}
	if out["hosts"] != float64(1) || out["hostsAfterSecond"] != float64(0) || out["session"] != nil || out["hostsAfterThird"] != float64(1) || out["hostsAfterClose"] != float64(0) {
		t.Errorf("starting and stopping: %v", out)
	}
	if out["bodyAfter"] != true {
		t.Error("the picker changed the body of the page")
	}
	if prevented, _ := out["clickAfterClose"].(map[string]any); prevented["prevented"] != false || prevented["handled"] != float64(1) || out["session2"] != nil {
		t.Errorf("after Close: %v", out["clickAfterClose"])
	}
}

func TestOutlinesAndNotes(t *testing.T) {
	h := browserHarness(t)
	page := h.page("behaviour", behaviourPage)
	st := h.runPicker(t, page, `
		var out = {};
		pick("li.i");
		out.items = layer("item");
		out.first = layer("first");
		out.noteAfterItem = s.note;
		pick("li.i");
		out.noteForTheItem = s.note;
		pick("#head");
		out.noteOutside = s.note;
		pick("li.i b");
		out.values = layer("value");
		return state(out);`)
	out := st.Extra.(map[string]any)
	if out["items"] != float64(2) || out["first"] != float64(1) || out["values"] != float64(1) {
		t.Errorf("outlines = %v", out)
	}
	if !strings.Contains(out["noteForTheItem"].(string), "not the item itself") || !strings.Contains(out["noteOutside"].(string), "outlined in green") {
		t.Errorf("notes = %v", out)
	}
	if len(st.Fields) != 1 || st.Fields[0].Selector != "b" || st.Note != "" {
		t.Errorf("values = %s, note = %q", describe(st.Fields), st.Note)
	}
	h.verify(t, st)
}

func TestHovering(t *testing.T) {
	h := browserHarness(t)
	page := h.page("behaviour", behaviourPage)
	st := h.runPicker(t, page, `
		function move(target) {
		  target.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, composed: true }));
		}
		var out = {};
		move($("li.i"));
		return later(120, function () {
		  out.hover = layer("hover");
		  move(ui("button"));
		  return later(60, function () {
		    out.overThePanel = layer("hover");
		    move($("#head"));
		    return later(60, function () {
		      out.moved = layer("hover");
		      pressText("Pause");
		      out.paused = layer("hover");
		      return state(out);
		    });
		  });
		});`)
	out := st.Extra.(map[string]any)
	if out["hover"] != float64(1) || out["overThePanel"] != float64(1) || out["moved"] != float64(1) || out["paused"] != float64(0) {
		t.Errorf("hover boxes = %v", out)
	}
}

func TestEditingTheValues(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	st := h.runPicker(t, page, `
		pick(".products li:nth-child(1) h3");
		pick(".products li:nth-child(1) .price");
		var out = {};
		type("div.field input.name", "Product Title!");
		var second = s.host.shadowRoot.querySelectorAll("div.field input.name")[1];
		second.value = "product title";
		second.dispatchEvent(new Event("input", { bubbles: true }));
		out.names = s.build().fields.map(function (f) { return f.name; });
		// A value that is not given a name gets one.
		second.value = "";
		second.dispatchEvent(new Event("input", { bubbles: true }));
		out.unnamed = s.build().fields.map(function (f) { return f.name; });
		pressText("Move");
		out.left = s.host.shadowRoot.querySelector(".panel").className;
		pressText("Move");
		out.right = s.host.shadowRoot.querySelector(".panel").className;
		s.host.shadowRoot.querySelectorAll("div.field button")[0].click();
		out.afterRemove = s.model.fields.map(function (f) { return f.selector; });
		pressText("Start again");
		out.afterReset = { mode: s.mode, fields: s.model.fields.length, root: s.model.root, items: layer("item") };
		pick(".products li:nth-child(1)");
		return state(out);`)
	out := st.Extra.(map[string]any)
	if got := strings.Join(asStringList(out["names"]), ","); got != "product_title,product_title_2" {
		t.Errorf("names = %s", got)
	}
	if got := strings.Join(asStringList(out["unnamed"]), ","); got != "product_title,field" {
		t.Errorf("a value without a name is called %s", got)
	}
	if out["left"] != "panel left" || out["right"] != "panel" {
		t.Errorf("the panel moved to %v and back to %v", out["left"], out["right"])
	}
	if got := strings.Join(asStringList(out["afterRemove"]), ","); got != "p.price" {
		t.Errorf("after removing the first value: %s", got)
	}
	reset, _ := out["afterReset"].(map[string]any)
	if reset["mode"] != "root" || reset["fields"] != float64(0) || reset["root"] != "" || reset["items"] != float64(0) {
		t.Errorf("after starting again: %v", reset)
	}
}

func asStringList(v any) []string {
	var out []string
	if list, ok := v.([]any); ok {
		for _, e := range list {
			out = append(out, e.(string))
		}
	}
	return out
}

// The extension gives the panel a way to send the request; the bookmarklet
// does not.
func TestTheRunButton(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	st := h.runPicker(t, page, `
		var out = { buttonWithoutRun: Array.prototype.some.call(s.host.shadowRoot.querySelectorAll("button"), function (b) { return b.textContent === "Run on my server"; }) };
		s.stop();
		var calls = [];
		var answer;
		NS.start({
		  server: "http://sm.example.test:9876",
		  hasKey: true,
		  run: function (req) { calls.push(req); return answer(); }
		});
		s = NS.session;
		pick(".products li:nth-child(1) h3");
		out.server = ui("input[aria-label='Server']").value;
		out.key = ui("input[aria-label='Send an API key']").checked;
		function shown() {
		  var pres = s.host.shadowRoot.querySelectorAll("pre");
		  return pres[pres.length - 1].textContent;
		}
		answer = function () {
		  return Promise.resolve({ status: 200, body: { total: 3, count: 3, items: [{ title: "Anvil" }, { title: "Rope" }, { title: "Bucket" }] } });
		};
		pressText("Run on my server");
		return later(50, function () {
		  out.ok = shown();
		  answer = function () { return Promise.resolve({ error: "Could not reach the server." }); };
		  pressText("Run on my server");
		  return later(50, function () {
		    out.unreachable = shown();
		    answer = function () { return Promise.resolve({ status: 422, body: { title: "Unprocessable", detail: "no such field" } }); };
		    pressText("Run on my server");
		    return later(50, function () {
		      out.problem = shown();
		      answer = function () { return Promise.reject(new Error("the extension is gone")); };
		      pressText("Run on my server");
		      return later(50, function () {
		        out.rejected = shown();
		        answer = function () { return Promise.resolve({ status: 502, body: "<html>Bad gateway</html>" }); };
		        pressText("Run on my server");
		        return later(50, function () {
		          out.text = shown();
		          out.calls = calls.length;
		          out.sent = calls[0];
		          pressText("curl");
		          out.curl = ui("textarea.out").value;
		          return state(out);
		        });
		      });
		    });
		  });
		});`)
	out := st.Extra.(map[string]any)
	if out["buttonWithoutRun"] != false {
		t.Error("the bookmarklet has a button that sends the request")
	}
	if out["server"] != "http://sm.example.test:9876" || out["key"] != true {
		t.Errorf("server = %v, key = %v", out["server"], out["key"])
	}
	if ok, _ := out["ok"].(string); !strings.HasPrefix(ok, "HTTP 200: 3 of 3 items\n[") || !strings.Contains(ok, `"title": "Anvil"`) {
		t.Errorf("an answer is shown as %q", out["ok"])
	}
	if out["unreachable"] != "Could not reach the server." || out["rejected"] != "the extension is gone" {
		t.Errorf("failures are shown as %q and %q", out["unreachable"], out["rejected"])
	}
	if p, _ := out["problem"].(string); !strings.HasPrefix(p, "HTTP 422\n{") || !strings.Contains(p, "no such field") {
		t.Errorf("a problem is shown as %q", out["problem"])
	}
	if out["text"] != "HTTP 502\n<html>Bad gateway</html>" {
		t.Errorf("text is shown as %q", out["text"])
	}
	sent, _ := out["sent"].(map[string]any)
	if out["calls"] != float64(5) || sent["root"] != "ul.products > li.product" {
		t.Errorf("calls = %v, first sent %v", out["calls"], out["sent"])
	}
	if curl, _ := out["curl"].(string); !strings.Contains(curl, "$SURFMONKEY_API_KEY") || !strings.Contains(curl, "http://sm.example.test:9876/api/v1/extract") {
		t.Errorf("curl = %q", out["curl"])
	}
}

// A bookmarklet is a javascript: URL; this is what a click on one does, with the
// URL as the generator wrote it.
func TestTheBookmarkletRunsAsAURL(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	code, err := bookmarkletSource()
	if err != nil {
		t.Fatal(err)
	}
	href := bookmarkletURL(code)
	var out map[string]any
	mustUnmarshal(t, h.evaluate(t, page, `(function () {
		var a = document.createElement("a");
		a.href = `+jsString(href)+`;
		document.body.appendChild(a);
		a.click();
		return new Promise(function (resolve) {
		  setTimeout(function () {
		    var NS = window.__surfmonkeyPicker;
		    resolve({
		      session: !!(NS && NS.session),
		      host: document.querySelectorAll("#__surfmonkey-picker").length,
		      // A javascript: URL that ends in a value replaces the page with it.
		      pageKept: !!document.querySelector("h1") && document.querySelectorAll("li.product").length === 5,
		      url: location.href
		    });
		  }, 400);
		});
	})()`), &out)
	if out["session"] != true || out["host"] != float64(1) || out["pageKept"] != true || out["url"] != page {
		t.Errorf("after a click on the bookmarklet: %v", out)
	}
}

// A page that does not allow scripts of its own origin only does not allow a
// bookmarklet either. That is what the extension is for; this keeps the
// documentation honest about it.
func TestTheBookmarkletIsRefusedByAScriptPolicy(t *testing.T) {
	h := browserHarness(t)
	page := h.pageWith("csp-script", shopPage, map[string]string{"Content-Security-Policy": "script-src 'self'"})
	code, err := bookmarkletSource()
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	mustUnmarshal(t, h.evaluate(t, page, `(function () {
		var a = document.createElement("a");
		a.href = `+jsString(bookmarkletURL(code))+`;
		document.body.appendChild(a);
		a.click();
		return new Promise(function (resolve) {
		  setTimeout(function () { resolve({ started: !!window.__surfmonkeyPicker }); }, 400);
		});
	})()`), &out)
	if out["started"] != false {
		t.Errorf("a javascript: URL ran on a page whose policy forbids it: %v", out)
	}
}

// The panel is made so that a page that does not allow inline styles does not
// take its look away: the stylesheet is adopted and the styles that are set on
// elements are set through their style, not as attributes.
func TestThePanelUnderAStrictStylePolicy(t *testing.T) {
	h := browserHarness(t)
	page := h.pageWith("csp-style", shopPage, map[string]string{"Content-Security-Policy": "default-src 'self'; style-src 'self'"})
	st := h.runPicker(t, page, `
		pick(".products li:nth-child(1) h3");
		var panel = s.host.shadowRoot.querySelector(".panel");
		var limit = ui("input[aria-label='Limit']");
		var cs = getComputedStyle(panel);
		return state({
		  position: cs.position,
		  width: cs.width,
		  limitWidth: getComputedStyle(limit).width,
		  adopted: s.host.shadowRoot.adoptedStyleSheets.length,
		  styleElements: s.host.shadowRoot.querySelectorAll("style").length,
		  outline: layer("item")
		});`)
	out := st.Extra.(map[string]any)
	if out["position"] != "fixed" || out["width"] != "392px" || out["limitWidth"] != "70px" {
		t.Errorf("the panel under a style policy: %v", out)
	}
	if out["adopted"] != float64(1) || out["styleElements"] != float64(0) || out["outline"] != float64(3) {
		t.Errorf("the stylesheet: %v", out)
	}
}
