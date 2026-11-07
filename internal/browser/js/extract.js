(function (spec) {
  const readValue = (el, f) => {
    if (!el) return null;
    const attr = (f.attribute || "").toLowerCase();
    let v;
    if (!attr || attr === "text") v = __sm.text(el);
    else if (attr === "html" || attr === "innerhtml") v = el.innerHTML;
    else if (attr === "outerhtml") v = el.outerHTML;
    else if (attr === "value") v = el.value != null ? String(el.value) : el.getAttribute("value");
    else if (attr === "href" || attr === "src") v = el.getAttribute(attr) ? __sm.abs(el.getAttribute(attr)) : null;
    else v = el.getAttribute(f.attribute);
    if (v == null) return null;
    v = String(v);
    if (f.trim !== false) v = v.trim();
    if (f.regex) {
      try {
        const m = v.match(new RegExp(f.regex));
        v = m ? (m[1] != null ? m[1] : m[0]) : null;
      } catch (e) { /* keep value */ }
    }
    return v;
  };
  const find = (root, f, all) => {
    if (f.xpath) {
      const nodes = __sm.evalXPath(f.xpath, root === document ? document : root);
      return all ? nodes : nodes[0] || null;
    }
    if (!f.selector) return all ? [root] : root;
    return all ? Array.from(root.querySelectorAll(f.selector)) : root.querySelector(f.selector);
  };
  const roots = spec.root ? Array.from(document.querySelectorAll(spec.root)) : [document];
  const limit = spec.limit > 0 ? spec.limit : 1000;
  const items = roots.slice(0, limit).map((root) => {
    const item = {};
    for (const f of spec.fields || []) {
      if (f.multiple) {
        item[f.name] = find(root, f, true).map((el) => readValue(el, f)).filter((v) => v != null);
        if (item[f.name].length === 0 && f.default != null) item[f.name] = [f.default];
      } else {
        const v = readValue(find(root, f, false), f);
        item[f.name] = v != null ? v : (f.default != null ? f.default : null);
      }
    }
    return item;
  });
  return { total: roots.length, count: items.length, items: items };
})
