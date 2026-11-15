// Shared helpers injected ahead of every Surfmonkey page function.
// This file is concatenated in front of the other helpers at build time.
const __sm = (() => {
  const abs = (u) => { try { return new URL(u, document.baseURI).href; } catch (e) { return u || ""; } };
  const isVisible = (el) => {
    if (!(el instanceof Element)) return false;
    const st = window.getComputedStyle(el);
    if (st.display === "none" || st.visibility === "hidden" || parseFloat(st.opacity) === 0) return false;
    const r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  const rect = (el) => {
    const r = el.getBoundingClientRect();
    return { x: r.left + window.scrollX, y: r.top + window.scrollY, width: r.width, height: r.height };
  };
  const attrs = (el, only) => {
    const out = {};
    for (const a of el.attributes) {
      if (!only || only.length === 0 || only.includes(a.name)) out[a.name] = a.value;
    }
    return out;
  };
  const cssPath = (el) => {
    if (!(el instanceof Element)) return "";
    if (el.id && document.querySelectorAll("#" + CSS.escape(el.id)).length === 1) return "#" + CSS.escape(el.id);
    const parts = [];
    let cur = el;
    while (cur && cur.nodeType === 1 && cur !== document.documentElement) {
      let sel = cur.localName;
      if (cur.id && document.querySelectorAll("#" + CSS.escape(cur.id)).length === 1) {
        parts.unshift("#" + CSS.escape(cur.id));
        break;
      }
      const parent = cur.parentElement;
      if (parent) {
        const same = Array.from(parent.children).filter((c) => c.localName === cur.localName);
        if (same.length > 1) sel += ":nth-of-type(" + (same.indexOf(cur) + 1) + ")";
      }
      parts.unshift(sel);
      cur = parent;
    }
    return parts.join(" > ");
  };
  const xpath = (el) => {
    if (!(el instanceof Element)) return "";
    const parts = [];
    let cur = el;
    while (cur && cur.nodeType === 1) {
      let idx = 1;
      let sib = cur.previousElementSibling;
      while (sib) { if (sib.localName === cur.localName) idx++; sib = sib.previousElementSibling; }
      parts.unshift(cur.localName + "[" + idx + "]");
      cur = cur.parentElement;
    }
    return "/" + parts.join("/");
  };
  const evalXPath = (expr, root) => {
    const out = [];
    const it = document.evaluate(expr, root || document, null, XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null);
    for (let i = 0; i < it.snapshotLength; i++) out.push(it.snapshotItem(i));
    return out;
  };
  const text = (el) => ((el.innerText != null ? el.innerText : el.textContent) || "").trim();
  const serialize = (el, i, opts) => {
    opts = opts || {};
    const o = {
      index: i,
      tag: el.localName,
      id: el.id || undefined,
      classes: el.classList && el.classList.length ? Array.from(el.classList) : undefined,
      attributes: attrs(el, opts.attributes),
      text: text(el).slice(0, opts.maxText || 4000),
      rect: rect(el),
      visible: isVisible(el),
      xpath: xpath(el),
      selector: cssPath(el),
    };
    if ("value" in el && typeof el.value === "string") o.value = el.value;
    if (el.href) o.href = abs(el.getAttribute("href"));
    if (el.src) o.src = abs(el.getAttribute("src"));
    if (opts.includeHtml) o.html = el.outerHTML;
    return o;
  };
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  // Selector engine ---------------------------------------------------------
  // selector := step ( " >> " step )*      step := [engine "="] body
  // Engines: css (default; ">>>" pierces open shadow roots, and plain CSS falls
  // back to a deep search when nothing matches in light DOM), xpath (also any
  // body starting with "//", "(//" or "./"), text ("text=Buy now" is a
  // case-insensitive substring match on the smallest element containing it,
  // text="Buy now" with quotes is exact), role ("role=button[name=Save]"),
  // testid (data-testid / data-test-id), aria (accessible name), label (form
  // control by its <label> text), id, name, placeholder, alt, title, and the
  // filters nth=N (0-based, negative from the end) and visible=true|false that
  // narrow the previous step's results.
  const ENGINES = ["css", "xpath", "text", "role", "testid", "aria", "label", "id", "name", "placeholder", "alt", "title", "nth", "visible"];
  const norm = (s) => String(s == null ? "" : s).replace(/\s+/g, " ").trim();
  const splitChain = (sel) => {
    const parts = [];
    let cur = "";
    let quote = null;
    for (let i = 0; i < sel.length; i++) {
      const ch = sel[i];
      if (quote) { cur += ch; if (ch === quote && sel[i - 1] !== "\\") quote = null; continue; }
      if (ch === '"' || ch === "'") { quote = ch; cur += ch; continue; }
      if (ch === ">" && sel[i + 1] === ">" && sel[i + 2] !== ">" && sel[i - 1] !== ">") { parts.push(cur); cur = ""; i += 1; continue; }
      cur += ch;
    }
    parts.push(cur);
    return parts.map((p) => p.trim()).filter(Boolean);
  };
  const parseStep = (raw) => {
    const m = /^([a-z-]+)=([\s\S]*)$/.exec(raw);
    if (m && ENGINES.includes(m[1])) return { engine: m[1], body: m[2].trim() };
    if (/^(\(?\/\/|\.\/|\.\.\/)/.test(raw)) return { engine: "xpath", body: raw };
    return { engine: "css", body: raw };
  };
  const unquote = (b) => {
    const m = /^(["'])([\s\S]*)\1$/.exec(b);
    return m ? { exact: true, value: m[2] } : { exact: false, value: b };
  };
  const openShadowRoots = (root) => {
    const roots = [];
    const walk = (n) => {
      const all = n.querySelectorAll ? n.querySelectorAll("*") : [];
      for (const el of all) if (el.shadowRoot) { roots.push(el.shadowRoot); walk(el.shadowRoot); }
    };
    walk(root);
    return roots;
  };
  const cssQuery = (root, body) => {
    if (body.includes(">>>")) {
      const parts = body.split(">>>").map((x) => x.trim()).filter(Boolean);
      let scopes = [root];
      let matched = [];
      parts.forEach((part, idx) => {
        matched = [];
        for (const sc of scopes) for (const el of sc.querySelectorAll(part)) matched.push(el);
        if (idx < parts.length - 1) scopes = matched.map((el) => el.shadowRoot).filter(Boolean);
      });
      return matched;
    }
    let out;
    try { out = Array.from(root.querySelectorAll(body)); } catch (e) { throw new Error("invalid CSS selector " + JSON.stringify(body) + ": " + e.message); }
    if (out.length === 0) for (const sr of openShadowRoots(root)) out = out.concat(Array.from(sr.querySelectorAll(body)));
    return out;
  };
  const IGNORED = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "HEAD", "META", "LINK", "TITLE"]);
  const textQuery = (root, body) => {
    const q = unquote(body);
    const needle = q.exact ? norm(q.value) : norm(q.value).toLowerCase();
    const matches = [];
    const textOf = (el) => (q.exact ? norm(el.textContent) : norm(el.textContent).toLowerCase());
    const hit = (el) => (q.exact ? textOf(el) === needle : textOf(el).includes(needle));
    const walk = (el) => {
      if (!(el instanceof Element) || IGNORED.has(el.tagName)) return false;
      let childHit = false;
      for (const c of el.children) childHit = walk(c) || childHit;
      if (el.shadowRoot) for (const c of el.shadowRoot.children) childHit = walk(c) || childHit;
      if (!childHit && hit(el)) { matches.push(el); return true; }
      return childHit;
    };
    const start = root === document ? document.body || document.documentElement : root;
    if (start) walk(start);
    return matches;
  };
  const labelText = (el) => {
    const parts = [];
    if (el.labels) for (const l of el.labels) parts.push(norm(l.textContent));
    const wrap = el.closest ? el.closest("label") : null;
    if (wrap) parts.push(norm(wrap.textContent));
    return parts.join(" ");
  };
  const accessibleName = (el) => {
    const aria = el.getAttribute("aria-label");
    if (aria) return norm(aria);
    const by = el.getAttribute("aria-labelledby");
    if (by) return norm(by.split(/\s+/).map((id) => { const t = document.getElementById(id); return t ? t.textContent : ""; }).join(" "));
    const tag = el.tagName;
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") {
      const lt = labelText(el);
      if (lt) return lt;
      const type = (el.getAttribute("type") || "").toLowerCase();
      if (["button", "submit", "reset"].includes(type)) return norm(el.value || (type === "submit" ? "Submit" : type === "reset" ? "Reset" : ""));
      return norm(el.getAttribute("placeholder") || el.getAttribute("title") || "");
    }
    if (tag === "IMG" || tag === "AREA") return norm(el.getAttribute("alt") || el.getAttribute("title") || "");
    if (tag === "SVG") { const t = el.querySelector("title"); return norm(t ? t.textContent : el.getAttribute("title") || ""); }
    return norm(el.textContent || el.getAttribute("title") || "");
  };
  const implicitRole = (el) => {
    const explicit = el.getAttribute("role");
    if (explicit) return explicit.trim().split(/\s+/)[0].toLowerCase();
    const tag = el.tagName;
    const type = (el.getAttribute("type") || "").toLowerCase();
    switch (tag) {
      case "A": case "AREA": return el.hasAttribute("href") ? "link" : "generic";
      case "BUTTON": return "button";
      case "INPUT":
        if (["button", "submit", "reset", "image"].includes(type)) return "button";
        if (type === "checkbox") return "checkbox";
        if (type === "radio") return "radio";
        if (type === "range") return "slider";
        if (type === "number") return "spinbutton";
        if (type === "search") return el.hasAttribute("list") ? "combobox" : "searchbox";
        if (["hidden", "file", "color", "date", "datetime-local", "month", "time", "week"].includes(type)) return type === "hidden" ? "" : "textbox";
        return el.hasAttribute("list") ? "combobox" : "textbox";
      case "SELECT": return el.multiple || el.size > 1 ? "listbox" : "combobox";
      case "TEXTAREA": return "textbox";
      case "OPTION": return "option";
      case "H1": case "H2": case "H3": case "H4": case "H5": case "H6": return "heading";
      case "IMG": return el.getAttribute("alt") === "" ? "presentation" : "img";
      case "NAV": return "navigation";
      case "MAIN": return "main";
      case "HEADER": return el.closest("article, aside, main, nav, section") ? "generic" : "banner";
      case "FOOTER": return el.closest("article, aside, main, nav, section") ? "generic" : "contentinfo";
      case "ASIDE": return "complementary";
      case "FORM": return "form";
      case "SECTION": return "region";
      case "ARTICLE": return "article";
      case "TABLE": return "table";
      case "TR": return "row";
      case "TD": return "cell";
      case "TH": return "columnheader";
      case "UL": case "OL": return "list";
      case "LI": return "listitem";
      case "DIALOG": return "dialog";
      case "DETAILS": return "group";
      case "SUMMARY": return "button";
      case "PROGRESS": return "progressbar";
      case "METER": return "meter";
      case "HR": return "separator";
      case "FIGURE": return "figure";
      case "BLOCKQUOTE": return "blockquote";
      case "MENU": return "list";
      case "OUTPUT": return "status";
      default: return "";
    }
  };
  const parseRole = (body) => {
    const m = /^([a-zA-Z]+)\s*(?:\[([\s\S]*)\])?$/.exec(body.trim());
    if (!m) throw new Error("invalid role selector " + JSON.stringify(body));
    const opts = { role: m[1].toLowerCase() };
    if (m[2]) {
      for (const part of m[2].split(/\s*,\s*(?=[a-z-]+\s*[*^$]?=)/i)) {
        const am = /^([a-z-]+)\s*([*^$]?=)\s*([\s\S]*)$/i.exec(part.trim());
        if (!am) continue;
        opts[am[1].toLowerCase()] = { op: am[2], value: unquote(am[3].trim()).value };
      }
    }
    return opts;
  };
  const matchAttr = (actual, want) => {
    if (!want) return true;
    const a = norm(actual).toLowerCase();
    const w = norm(want.value).toLowerCase();
    if (want.op === "*=") return a.includes(w);
    if (want.op === "^=") return a.startsWith(w);
    if (want.op === "$=") return a.endsWith(w);
    return a === w;
  };
  const roleQuery = (root, body) => {
    const o = parseRole(body);
    const out = [];
    const all = root.querySelectorAll ? Array.from(root.querySelectorAll("*")) : [];
    for (const sr of openShadowRoots(root)) all.push(...sr.querySelectorAll("*"));
    for (const el of all) {
      if (IGNORED.has(el.tagName)) continue;
      if (implicitRole(el) !== o.role) continue;
      if (!matchAttr(accessibleName(el), o.name)) continue;
      if (o.level && String(el.getAttribute("aria-level") || (el.tagName[0] === "H" ? el.tagName[1] : "")) !== o.level.value) continue;
      if (o.checked && String(el.checked != null ? el.checked : el.getAttribute("aria-checked") === "true") !== o.checked.value) continue;
      if (o.pressed && String(el.getAttribute("aria-pressed") || "false") !== o.pressed.value) continue;
      if (o.expanded && String(el.getAttribute("aria-expanded") || (el.open != null ? el.open : "false")) !== o.expanded.value) continue;
      if (o.selected && String(el.selected != null ? el.selected : el.getAttribute("aria-selected") === "true") !== o.selected.value) continue;
      if (o.disabled && String(el.disabled === true || el.getAttribute("aria-disabled") === "true") !== o.disabled.value) continue;
      out.push(el);
    }
    return out;
  };
  const attrQuery = (root, attrs, body) => {
    const q = unquote(body);
    const parts = attrs.map((a) => (q.exact ? "[" + a + "=" + JSON.stringify(q.value) + "]" : "[" + a + "*=" + JSON.stringify(q.value) + " i]"));
    return cssQuery(root, parts.join(", "));
  };
  const nameQuery = (root, body, controlsOnly) => {
    const q = unquote(body);
    const needle = norm(q.value).toLowerCase();
    const all = root.querySelectorAll ? Array.from(root.querySelectorAll(controlsOnly ? "input, textarea, select, button, [contenteditable], [role]" : "*")) : [];
    for (const sr of openShadowRoots(root)) all.push(...sr.querySelectorAll(controlsOnly ? "input, textarea, select, button, [contenteditable], [role]" : "*"));
    return all.filter((el) => {
      if (IGNORED.has(el.tagName)) return false;
      const n = (controlsOnly ? (labelText(el) || accessibleName(el)) : accessibleName(el)).toLowerCase();
      if (!n) return false;
      return q.exact ? n === needle : n.includes(needle);
    });
  };
  const runStep = (step, roots) => {
    const seen = new Set();
    const out = [];
    const add = (els) => { for (const el of els) if (el && !seen.has(el)) { seen.add(el); out.push(el); } };
    switch (step.engine) {
      case "nth": {
        const flat = roots;
        let i = parseInt(step.body, 10);
        if (Number.isNaN(i)) throw new Error("nth needs an integer index");
        if (i < 0) i = flat.length + i;
        return flat[i] ? [flat[i]] : [];
      }
      case "visible": {
        const want = step.body !== "false";
        return roots.filter((el) => isVisible(el) === want);
      }
    }
    for (const root of roots) {
      switch (step.engine) {
        case "css": add(cssQuery(root, step.body)); break;
        case "xpath": add(evalXPath(step.body, root === document ? document : root)); break;
        case "text": add(textQuery(root, step.body)); break;
        case "role": add(roleQuery(root, step.body)); break;
        case "testid": add(attrQuery(root, ["data-testid", "data-test-id"], step.body)); break;
        case "aria": add(nameQuery(root, step.body, false)); break;
        case "label": add(nameQuery(root, step.body, true)); break;
        case "id": add(attrQuery(root, ["id"], step.body)); break;
        case "name": add(attrQuery(root, ["name"], step.body)); break;
        case "placeholder": add(attrQuery(root, ["placeholder"], step.body)); break;
        case "alt": add(attrQuery(root, ["alt"], step.body)); break;
        case "title": add(attrQuery(root, ["title"], step.body)); break;
        default: throw new Error("unknown selector engine " + step.engine);
      }
    }
    // Keep document order across roots.
    return out.sort((a, b) => (a === b ? 0 : a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1));
  };
  const find = (selector, root) => {
    if (selector == null || String(selector).trim() === "") throw new Error("selector is required");
    let roots = [root || document];
    for (const raw of splitChain(String(selector))) {
      roots = runStep(parseStep(raw), roots);
      if (roots.length === 0) return [];
    }
    return roots;
  };
  const one = (selector, root) => find(selector, root)[0] || null;
  const need = (selector, root) => {
    const el = one(selector, root);
    if (!el) throw new Error("no element matches " + JSON.stringify(String(selector)));
    return el;
  };
  // State checks shared by waits and actions.
  const isEnabled = (el) => !(el.disabled === true || el.getAttribute("aria-disabled") === "true" || (el.closest && el.closest("fieldset[disabled]")));
  const inState = (el, state) => {
    switch (state) {
      case "attached": case "present": case "ready": case "": return !!el;
      case "detached": case "notpresent": case "removed": return !el;
      case "visible": return !!el && isVisible(el);
      case "hidden": case "notvisible": return !el || !isVisible(el);
      case "enabled": return !!el && isEnabled(el);
      case "disabled": return !!el && !isEnabled(el);
      case "selected": return !!el && (el.selected === true || el.checked === true || el.getAttribute("aria-selected") === "true");
      case "checked": return !!el && (el.checked === true || el.getAttribute("aria-checked") === "true");
      case "unchecked": return !!el && !(el.checked === true || el.getAttribute("aria-checked") === "true");
      default: throw new Error("unknown element state " + JSON.stringify(state));
    }
  };
  // waitState resolves when the first element matching selector is in state,
  // or rejects after timeoutMs. Polls every 50ms plus an animation frame.
  const waitState = async (selector, state, timeoutMs, root) => {
    const deadline = Date.now() + (timeoutMs > 0 ? timeoutMs : 30000);
    for (;;) {
      let el = null;
      try { el = one(selector, root); } catch (e) { if (!/no element/.test(e.message)) throw e; }
      if (inState(el, state || "attached")) return el;
      if (Date.now() >= deadline) { const err = new Error("timed out waiting for " + JSON.stringify(String(selector)) + " to be " + (state || "attached")); err.name = "SurfmonkeyTimeout"; throw err; }
      await sleep(50);
    }
  };
  return { abs, isVisible, isEnabled, inState, rect, attrs, cssPath, xpath, evalXPath, text, serialize, sleep, find, one, need, waitState, norm };
})();
