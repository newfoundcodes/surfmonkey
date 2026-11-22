/*
 * Surfmonkey element picker: the panel and the picking.
 *
 * start() puts a panel in the page, inside a shadow root so that the styles of
 * the page do not reach it and its styles do not reach the page. The person
 * clicks one item that repeats on the page, then the values to read from it,
 * and the panel shows the request of POST /api/v1/extract that does the same,
 * what it would extract from this page, and the commands that send it.
 *
 * Nothing leaves the page. The panel reads the page that it is in and changes
 * nothing in it; only the extension, which is given a run function, can send
 * the request, and only to the server that was set in its options.
 *
 * Same constraints as core.js: ES5, semicolons, no template literals.
 */
(function (global) {
  "use strict";

  var NS = (global.__surfmonkeyPicker = global.__surfmonkeyPicker || {});
  var HOST_ID = "__surfmonkey-picker";
  var MAX_BOXES = 150;
  // The most items that a value is looked for in to say how many have it,
  // which is what core.fieldSelector looks at too.
  var MAX_COVERED = 300;

  var ATTRIBUTES = ["", "href", "src", "alt", "title", "content", "value", "datetime", "html", "outerHTML"];

  var CSS = [
    ":host{all:initial}",
    "*{box-sizing:border-box}",
    ".layer{position:fixed;left:0;top:0;width:0;height:0;pointer-events:none;z-index:1}",
    ".box{position:fixed;pointer-events:none;border:2px solid;border-radius:3px}",
    ".box.hover{border-color:#2563eb;background:rgba(37,99,235,.12)}",
    ".box.item{border-color:#16a34a;background:rgba(22,163,74,.08)}",
    ".box.first{border-width:3px}",
    ".box.value{border-color:#ea580c;background:rgba(234,88,12,.16)}",
    ".panel{position:fixed;bottom:12px;right:12px;width:392px;max-height:86vh;overflow:auto;z-index:2;",
    "background:#fff;color:#111827;border:1px solid #d1d5db;border-radius:10px;box-shadow:0 10px 30px rgba(0,0,0,.28);",
    "font:13px/1.45 system-ui,-apple-system,Segoe UI,Roboto,sans-serif;padding:10px 12px}",
    ".panel.left{right:auto;left:12px}",
    ".panel *{font-family:inherit}",
    ".head{display:flex;align-items:center;gap:6px;margin-bottom:6px}",
    ".head b{flex:1;font-size:14px}",
    ".step{margin:4px 0 8px;color:#374151}",
    ".note{margin:4px 0;color:#92400e;min-height:1em}",
    ".row{display:flex;align-items:center;gap:6px;margin:4px 0;flex-wrap:wrap}",
    "button{font-size:12px;border:1px solid #9ca3af;background:#f3f4f6;color:#111827;border-radius:6px;padding:3px 8px;cursor:pointer}",
    "button:hover{background:#e5e7eb}",
    "button.primary{background:#16a34a;border-color:#15803d;color:#fff}",
    "button.on{background:#2563eb;border-color:#1d4ed8;color:#fff}",
    "input,select,textarea{font-size:12px;border:1px solid #9ca3af;border-radius:5px;padding:2px 5px;background:#fff;color:#111827}",
    "h4{margin:10px 0 3px;font-size:12px;text-transform:uppercase;letter-spacing:.04em;color:#6b7280}",
    ".field{border:1px solid #e5e7eb;border-radius:6px;padding:5px 6px;margin:4px 0}",
    ".field .sel{font:11px/1.3 ui-monospace,Menlo,Consolas,monospace;color:#374151;word-break:break-all;margin:2px 0}",
    ".field input.name{width:110px}",
    ".cov{font-size:11px;color:#6b7280}",
    ".cov.bad{color:#b91c1c}",
    "pre,textarea.out{margin:0;width:100%;font:11px/1.35 ui-monospace,Menlo,Consolas,monospace;background:#f9fafb;border:1px solid #e5e7eb;border-radius:6px;padding:6px;white-space:pre-wrap;word-break:break-all;max-height:150px;overflow:auto}",
    "textarea.out{height:120px;resize:vertical}",
    ".muted{color:#6b7280;font-size:11px}"
  ].join("");

  function el(doc, tag, attrs, kids) {
    var e = doc.createElement(tag);
    var k;
    if (attrs) {
      for (k in attrs) {
        if (Object.prototype.hasOwnProperty.call(attrs, k)) {
          if (k === "text") e.textContent = attrs[k];
          else if (k === "class") e.className = attrs[k];
          // Through the style of the element and not as an attribute, which a
          // page that does not allow inline styles would refuse.
          else if (k === "style") e.style.cssText = attrs[k];
          else e.setAttribute(k, attrs[k]);
        }
      }
    }
    (kids || []).forEach(function (c) {
      if (c != null) e.appendChild(typeof c === "string" ? doc.createTextNode(c) : c);
    });
    return e;
  }

  function clear(node) {
    while (node.firstChild) node.removeChild(node.firstChild);
  }

  function start(options) {
    options = options || {};
    var core = NS.core;
    var doc = global.document;
    if (!core || !doc || !doc.documentElement) return null;

    // Starting it a second time puts it away.
    if (NS.session) {
      NS.session.stop();
      return null;
    }

    var model = {
      url: String(doc.location.href).replace(/#.*$/, ""),
      root: "",
      fields: [],
      limit: 0,
      waitForSelector: true
    };
    var s = {
      model: model,
      mode: "root",
      picking: true,
      single: false,
      item: null,
      items: [],
      choices: [],
      choice: 0,
      tab: "json",
      server: options.server || "http://localhost:9876",
      useKey: !!options.hasKey,
      hover: null,
      nextId: 1,
      note: "",
      ran: null
    };

    // ---- The panel --------------------------------------------------

    var host = el(doc, "div", { id: HOST_ID });
    host.style.cssText = "all:initial;position:fixed;left:0;top:0;width:0;height:0;z-index:2147483647;";
    var root = host.attachShadow({ mode: "open" });
    // What a person does in the panel is not for the page to hear. A menu or a
    // dialog of the page that closes when something outside it is clicked would
    // close, and a page that counts clicks and keys would count these, if they
    // went on to the page's listeners. The panel's own controls have heard them
    // by the time they get here. (A listener that the page set for the capture
    // phase, on the window or the document, comes before all of ours, and
    // cannot be kept from them.)
    ["click", "dblclick", "auxclick", "contextmenu", "mousedown", "mouseup", "pointerdown", "pointerup", "touchstart", "touchend", "keydown", "keyup", "keypress"].forEach(function (type) {
      host.addEventListener(type, function (e) {
        e.stopPropagation();
      });
    });
    // A stylesheet that is built and adopted is not one that a page can forbid
    // with its content security policy, as it can an inline <style>.
    var adopted = false;
    try {
      if (typeof global.CSSStyleSheet === "function" && "adoptedStyleSheets" in root) {
        var sheet = new global.CSSStyleSheet();
        sheet.replaceSync(CSS);
        root.adoptedStyleSheets = [sheet];
        adopted = root.adoptedStyleSheets.length === 1;
      }
    } catch (e) {
      adopted = false;
    }
    if (!adopted) root.appendChild(el(doc, "style", { text: CSS }));
    var layer = el(doc, "div", { class: "layer" });
    var panel = el(doc, "div", { class: "panel", role: "dialog", "aria-label": "Surfmonkey picker" });
    root.appendChild(layer);
    root.appendChild(panel);

    var ui = {};
    ui.title = el(doc, "b", { text: "Surfmonkey picker" });
    ui.dock = el(doc, "button", { type: "button", text: "Move", title: "Move the panel to the other side" });
    ui.close = el(doc, "button", { type: "button", text: "Close" });
    ui.step = el(doc, "div", { class: "step" });
    ui.noteLine = el(doc, "div", { class: "note", "aria-live": "polite" });
    ui.pick = el(doc, "button", { type: "button" });
    ui.single = el(doc, "button", { type: "button", text: "The page is one item" });
    ui.reset = el(doc, "button", { type: "button", text: "Start again" });
    ui.itemsBox = el(doc, "div");
    ui.fieldsBox = el(doc, "div");
    ui.preview = el(doc, "pre");
    ui.previewHead = el(doc, "div", { class: "muted" });
    ui.limit = el(doc, "input", { type: "number", min: "0", step: "1", style: "width:70px", "aria-label": "Limit" });
    ui.wait = el(doc, "input", { type: "checkbox", "aria-label": "Wait for the items" });
    ui.url = el(doc, "input", { type: "text", style: "width:100%", "aria-label": "Page" });
    ui.tabs = el(doc, "div", { class: "row" });
    ui.out = el(doc, "textarea", { class: "out", readonly: "readonly", "aria-label": "The request" });
    ui.copy = el(doc, "button", { type: "button", class: "primary", text: "Copy" });
    ui.server = el(doc, "input", { type: "text", style: "width:200px", "aria-label": "Server" });
    ui.key = el(doc, "input", { type: "checkbox", "aria-label": "Send an API key" });
    ui.run = el(doc, "button", { type: "button", text: "Run on my server" });
    ui.ran = el(doc, "pre");

    var tabButtons = {};
    [["json", "Request"], ["curl", "curl"], ["cli", "surfmonkey"]].forEach(function (t) {
      var b = el(doc, "button", { type: "button", text: t[1] });
      b.addEventListener("click", function () {
        s.tab = t[0];
        render();
      });
      tabButtons[t[0]] = b;
      ui.tabs.appendChild(b);
    });

    panel.appendChild(el(doc, "div", { class: "head" }, [ui.title, ui.dock, ui.close]));
    panel.appendChild(ui.step);
    panel.appendChild(ui.noteLine);
    panel.appendChild(el(doc, "div", { class: "row" }, [ui.pick, ui.single, ui.reset]));
    panel.appendChild(ui.itemsBox);
    panel.appendChild(el(doc, "h4", { text: "Values" }));
    panel.appendChild(ui.fieldsBox);
    panel.appendChild(el(doc, "h4", { text: "What this page gives" }));
    panel.appendChild(ui.previewHead);
    panel.appendChild(ui.preview);
    panel.appendChild(el(doc, "h4", { text: "Request" }));
    panel.appendChild(el(doc, "div", { class: "row" }, [
      el(doc, "label", {}, ["Page "]),
      ui.url
    ]));
    panel.appendChild(el(doc, "div", { class: "row" }, [
      el(doc, "label", {}, ["Limit ", ui.limit]),
      el(doc, "label", {}, [ui.wait, " wait for the items"])
    ]));
    panel.appendChild(ui.tabs);
    panel.appendChild(ui.out);
    panel.appendChild(el(doc, "div", { class: "row" }, [
      ui.copy,
      el(doc, "label", {}, ["Server ", ui.server]),
      el(doc, "label", {}, [ui.key, " key"])
    ]));
    if (typeof options.run === "function") {
      panel.appendChild(el(doc, "div", { class: "row" }, [ui.run]));
      panel.appendChild(ui.ran);
    }

    // ---- What the person has chosen ---------------------------------

    function setNote(text) {
      s.note = text || "";
      ui.noteLine.textContent = s.note;
    }

    function scopeOf(item) {
      return item || doc;
    }

    function refreshItems() {
      s.items = s.single ? [doc] : model.root ? core.matches(model.root, doc) : [];
    }

    // reanchor makes the selectors of the values relative to the items that
    // there are now: a value is the element that was clicked, and the way to it
    // from a wider item is not the way from a narrower one.
    function reanchor() {
      refreshItems();
      model.fields.forEach(function (f) {
        if (!f.element) return;
        var owner = null;
        if (!s.single) {
          for (var i = 0; i < s.items.length; i++) {
            if (s.items[i].contains(f.element)) {
              owner = s.items[i];
              break;
            }
          }
          // Outside every item: nothing to anchor it to, and the coverage says so.
          if (!owner) return;
        }
        var picked = core.fieldSelector(f.element, owner, s.single ? [doc] : s.items);
        f.single = picked.selector;
        f.list = core.listSelector(f.element, scopeOf(owner));
        if (!f.list) f.multiple = false;
        f.selector = f.multiple ? f.list.selector : f.single;
      });
    }

    function recompute() {
      refreshItems();
      model.fields.forEach(function (f) {
        var sample = s.items.slice(0, MAX_COVERED);
        f.total = sample.length;
        f.sampled = s.items.length > sample.length;
        f.hits = 0;
        sample.forEach(function (it) {
          if (core.matches(f.selector, scopeOf(it)).length) f.hits++;
        });
      });
      render();
    }

    function chooseItem(item) {
      s.item = item;
      s.choices = core.rootChoices(item);
      s.choice = 0;
      s.single = false;
      model.root = s.choices.length ? s.choices[0].selector : "";
      s.mode = "field";
      reanchor();
      recompute();
    }

    function hasField(selector, attribute) {
      return model.fields.some(function (f) {
        return (f.selector === selector || f.single === selector) && f.attribute === attribute;
      });
    }

    function addField(el0, item) {
      var items = s.single ? [doc] : s.items;
      var target = el0;
      var picked = core.fieldSelector(el0, item, items);
      var clicked = picked.selector;
      var attr = core.firstAttribute(el0);
      var taken = {};
      model.fields.forEach(function (f) {
        taken[core.slug(f.name)] = true;
      });
      var name;
      if (hasField(picked.selector, attr)) {
        // A second click on a value reads where it links to: the element's own
        // address, or that of the link it is in.
        target = core.linkTarget(el0, item);
        if (target && target !== el0) picked = core.fieldSelector(target, item, items);
        attr = "href";
        if (!target || hasField(picked.selector, attr)) {
          setNote("That one is already a value.");
          return;
        }
        name = taken.url ? core.slug(model.fields.filter(function (f) {
          return f.selector === clicked || f.single === clicked;
        })[0].name) + "_url" : "url";
      } else {
        name = core.suggestName(el0, taken);
      }
      var base = name;
      var n = 1;
      while (taken[name]) {
        n++;
        name = base + "_" + n;
      }
      var list = core.listSelector(target, scopeOf(item));
      model.fields.push({
        id: s.nextId++,
        name: name,
        selector: picked.selector,
        single: picked.selector,
        attribute: attr,
        multiple: false,
        list: list,
        element: target
      });
      setNote("");
      recompute();
    }

    function pickRoot(el0) {
      var item = core.itemFor(el0);
      if (!item) {
        s.single = true;
        s.mode = "field";
        model.root = "";
        recompute();
        addField(el0, null);
        setNote("Nothing repeats around that, so the whole page is one item.");
        return;
      }
      chooseItem(item);
      if (el0 !== item && item.contains(el0)) addField(el0, item);
    }

    function pickField(el0) {
      if (s.single) {
        addField(el0, null);
        return;
      }
      var owner = null;
      for (var i = 0; i < s.items.length; i++) {
        if (s.items[i].contains(el0)) {
          owner = s.items[i];
          break;
        }
      }
      if (!owner) {
        setNote("Click inside one of the items that are outlined in green.");
        render();
        return;
      }
      if (owner === el0) {
        setNote("Click something inside the item, not the item itself.");
        render();
        return;
      }
      addField(el0, owner);
    }

    function pick(el0) {
      if (!el0 || el0.nodeType !== 1) return;
      if (s.mode === "root") pickRoot(el0);
      else pickField(el0);
    }

    function reset() {
      model.root = "";
      model.fields = [];
      s.mode = "root";
      s.single = false;
      s.item = null;
      s.items = [];
      s.choices = [];
      s.ran = null;
      setNote("");
      render();
    }

    // ---- Drawing ----------------------------------------------------

    function box(kind, target) {
      var r = target.getBoundingClientRect();
      if (!r.width && !r.height) return;
      var b = el(doc, "div", { class: "box " + kind });
      b.style.left = r.left + "px";
      b.style.top = r.top + "px";
      b.style.width = r.width + "px";
      b.style.height = r.height + "px";
      layer.appendChild(b);
    }

    function drawBoxes() {
      clear(layer);
      if (s.hover && s.picking) box("hover", s.hover);
      if (!s.single) {
        s.items.slice(0, MAX_BOXES).forEach(function (it, i) {
          box(i === 0 ? "item first" : "item", it);
        });
      }
      model.fields.forEach(function (f) {
        var first = s.single ? doc : s.items[0];
        if (!first) return;
        core.matches(f.selector, first).slice(0, 20).forEach(function (e) {
          box("value", e);
        });
      });
    }

    var frame = 0;
    function schedule() {
      if (frame) return;
      frame = global.requestAnimationFrame(function () {
        frame = 0;
        drawBoxes();
      });
    }

    function render() {
      ui.step.textContent = !s.picking
        ? "Picking is paused: the page works as usual. Press Pick to continue."
        : s.mode === "root"
          ? "1. Click one of the items that repeat on this page: a product, a result, a row."
          : "2. Click the values to read inside an item: a title, a price, a link. Click an element again to also read where it links to.";
      ui.noteLine.textContent = s.note;
      ui.pick.textContent = s.picking ? "Pause" : "Pick";
      ui.pick.className = s.picking ? "on" : "primary";
      ui.single.style.display = s.mode === "root" ? "" : "none";

      clear(ui.itemsBox);
      if (s.single) {
        ui.itemsBox.appendChild(el(doc, "div", { class: "muted", text: "The page is one item." }));
      } else if (s.mode === "field") {
        var select = el(doc, "select", { "aria-label": "Which items", style: "max-width:250px" });
        s.choices.forEach(function (c, i) {
          var o = el(doc, "option", { value: String(i), text: c.selector + "  (" + c.count + (c.kind === "page" ? ", all on the page" : "") + ")" });
          if (i === s.choice) o.selected = true;
          select.appendChild(o);
        });
        select.addEventListener("change", function () {
          s.choice = Number(select.value);
          model.root = s.choices[s.choice].selector;
          reanchor();
          recompute();
        });
        var wider = el(doc, "button", { type: "button", text: "Wider" });
        wider.title = "Take the item that holds this one";
        wider.addEventListener("click", function () {
          var up = core.widerItem(s.item);
          if (!up) {
            setNote("There is nothing around these items that repeats.");
            render();
            return;
          }
          chooseItem(up);
        });
        ui.itemsBox.appendChild(el(doc, "div", { class: "row" }, [
          el(doc, "span", { text: "Items " }),
          select,
          el(doc, "span", { class: "muted", text: String(s.items.length) + " found" }),
          wider
        ]));
      }

      clear(ui.fieldsBox);
      if (!model.fields.length) {
        ui.fieldsBox.appendChild(el(doc, "div", { class: "muted", text: "None yet." }));
      }
      model.fields.forEach(function (f) {
        var name = el(doc, "input", { type: "text", class: "name", value: f.name, "aria-label": "Name" });
        name.addEventListener("input", function () {
          f.name = name.value;
          renderOutput();
        });
        var attr = el(doc, "select", { "aria-label": "What to read" });
        var known = ATTRIBUTES.indexOf(f.attribute) >= 0 ? ATTRIBUTES : ATTRIBUTES.concat([f.attribute]);
        known.forEach(function (a) {
          var o = el(doc, "option", { value: a, text: a === "" ? "text" : a });
          if (a === f.attribute) o.selected = true;
          attr.appendChild(o);
        });
        attr.addEventListener("change", function () {
          f.attribute = attr.value;
          renderOutput();
          renderPreview();
        });
        var remove = el(doc, "button", { type: "button", text: "Remove" });
        remove.addEventListener("click", function () {
          model.fields = model.fields.filter(function (x) {
            return x !== f;
          });
          recompute();
        });
        var row = [name, attr];
        if (f.list) {
          var multi = el(doc, "input", { type: "checkbox" });
          multi.checked = f.multiple;
          multi.addEventListener("change", function () {
            f.multiple = multi.checked;
            f.selector = f.multiple ? f.list.selector : f.single;
            recompute();
          });
          row.push(el(doc, "label", { title: "Collect every match as a list" }, [multi, " all " + f.list.count]));
        }
        row.push(remove);
        var cov = el(doc, "span", { class: "cov" + (f.total && f.hits < f.total ? " bad" : ""), text: f.total ? "in " + f.hits + " of " + (f.sampled ? "the first " : "") + f.total + (f.total === 1 ? " item" : " items") : "" });
        ui.fieldsBox.appendChild(el(doc, "div", { class: "field" }, [
          el(doc, "div", { class: "row" }, row),
          el(doc, "div", { class: "sel", text: f.selector }),
          cov
        ]));
      });

      renderPreview();
      renderOutput();
      Object.keys(tabButtons).forEach(function (k) {
        tabButtons[k].className = k === s.tab ? "on" : "";
      });
      drawBoxes();
    }

    function renderPreview() {
      var p = core.preview(model, doc, 3);
      var shown = p.items.length;
      ui.previewHead.textContent = !model.fields.length
        ? "Pick a value to see what it gives."
        : p.total + (p.total === 1 ? " item" : " items") + (model.root ? " match " + model.root : "") + (shown < p.total ? "; the first " + shown + ":" : ":");
      ui.preview.textContent = model.fields.length ? JSON.stringify(p.items, null, 2) : "";
    }

    function renderOutput() {
      model.url = ui.url.value || model.url;
      model.limit = Number(ui.limit.value) || 0;
      model.waitForSelector = ui.wait.checked;
      var req = core.buildRequest(model);
      s.request = req;
      ui.out.value = s.tab === "curl"
        ? core.toCurl(req, { server: s.server, key: s.useKey })
        : s.tab === "cli"
          ? core.toCLI(req)
          : core.toJSON(req);
    }

    ui.url.value = model.url;
    ui.wait.checked = true;
    ui.server.value = s.server;
    ui.key.checked = s.useKey;
    ui.url.addEventListener("input", renderOutput);
    ui.limit.addEventListener("input", function () {
      renderOutput();
      renderPreview();
    });
    ui.wait.addEventListener("change", renderOutput);
    ui.server.addEventListener("input", function () {
      s.server = ui.server.value;
      renderOutput();
    });
    ui.key.addEventListener("change", function () {
      s.useKey = ui.key.checked;
      renderOutput();
    });

    function copyText(text) {
      function done() {
        setNote("Copied.");
      }
      function fallback() {
        ui.out.focus();
        ui.out.select();
        var ok = false;
        try {
          ok = doc.execCommand("copy");
        } catch (e) {
          ok = false;
        }
        if (ok) done();
        else setNote("Press Ctrl+C to copy.");
      }
      if (global.navigator && global.navigator.clipboard && global.isSecureContext) {
        global.navigator.clipboard.writeText(text).then(done, fallback);
      } else {
        fallback();
      }
    }

    ui.copy.addEventListener("click", function () {
      copyText(ui.out.value);
    });
    ui.pick.addEventListener("click", function () {
      s.picking = !s.picking;
      if (!s.picking) s.hover = null;
      render();
    });
    ui.single.addEventListener("click", function () {
      s.single = true;
      s.mode = "field";
      model.root = "";
      setNote("");
      reanchor();
      recompute();
    });
    ui.reset.addEventListener("click", reset);
    ui.close.addEventListener("click", function () {
      stop();
    });
    ui.dock.addEventListener("click", function () {
      panel.className = panel.className.indexOf("left") >= 0 ? "panel" : "panel left";
    });
    ui.run.addEventListener("click", function () {
      if (typeof options.run !== "function") return;
      ui.ran.textContent = "Running...";
      options.run(s.request).then(function (result) {
        s.ran = result;
        if (result && result.error) {
          ui.ran.textContent = result.error;
          return;
        }
        var body = result && result.body;
        var text = "HTTP " + (result && result.status);
        if (body && typeof body === "object" && body.items) {
          text += ": " + body.count + " of " + body.total + " items\n" + JSON.stringify(body.items.slice(0, 3), null, 2);
        } else if (body && typeof body === "object") {
          text += "\n" + JSON.stringify(body, null, 2);
        } else if (body) {
          text += "\n" + String(body).slice(0, 600);
        }
        ui.ran.textContent = text;
      }, function (err) {
        ui.ran.textContent = String((err && err.message) || err);
      });
    });

    // ---- The page ---------------------------------------------------

    function isOwn(e) {
      var path = typeof e.composedPath === "function" ? e.composedPath() : [];
      for (var i = 0; i < path.length; i++) {
        if (path[i] === host) return true;
      }
      return e.target === host;
    }

    function targetOf(e) {
      var t = e.target;
      if (t && t.nodeType === 3) t = t.parentElement;
      if (!t || t.nodeType !== 1 || t === doc.documentElement || t === doc.body) return null;
      return t;
    }

    function onMove(e) {
      if (!s.picking || isOwn(e)) return;
      var t = targetOf(e);
      if (t !== s.hover) {
        s.hover = t;
        schedule();
      }
    }

    function onClick(e) {
      if (!s.picking || isOwn(e)) return;
      e.preventDefault();
      e.stopPropagation();
      if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
      pick(targetOf(e));
    }

    function onOther(e) {
      if (!s.picking || isOwn(e)) return;
      e.preventDefault();
      e.stopPropagation();
      if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
    }

    function onKey(e) {
      if (e.key !== "Escape" || isOwn(e)) return;
      if (s.picking) {
        s.picking = false;
        s.hover = null;
        render();
      } else {
        stop();
      }
    }

    var BLOCKED = ["pointerdown", "pointerup", "mousedown", "mouseup", "auxclick", "dblclick"];
    doc.addEventListener("mousemove", onMove, true);
    doc.addEventListener("click", onClick, true);
    BLOCKED.forEach(function (t) {
      doc.addEventListener(t, onOther, true);
    });
    doc.addEventListener("keydown", onKey, true);
    global.addEventListener("scroll", schedule, true);
    global.addEventListener("resize", schedule, true);

    function stop() {
      doc.removeEventListener("mousemove", onMove, true);
      doc.removeEventListener("click", onClick, true);
      BLOCKED.forEach(function (t) {
        doc.removeEventListener(t, onOther, true);
      });
      doc.removeEventListener("keydown", onKey, true);
      global.removeEventListener("scroll", schedule, true);
      global.removeEventListener("resize", schedule, true);
      if (frame) global.cancelAnimationFrame(frame);
      if (host.parentNode) host.parentNode.removeChild(host);
      if (NS.session === s) NS.session = null;
    }

    // What a test, or a script of the extension, can reach.
    s.host = host;
    s.pick = pick;
    s.stop = stop;
    s.reset = reset;
    s.request = core.buildRequest(model);
    s.build = function () {
      renderOutput();
      return core.buildRequest(model);
    };
    s.render = render;
    s.copy = copyText;

    NS.session = s;
    doc.documentElement.appendChild(host);
    render();
    return s;
  }

  NS.start = start;
  NS.ui = { start: start };
})(typeof window !== "undefined" ? window : globalThis);
