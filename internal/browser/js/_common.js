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
  return { abs, isVisible, rect, attrs, cssPath, xpath, evalXPath, text, serialize, sleep };
})();
