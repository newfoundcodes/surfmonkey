(function (args) {
  const el = document.querySelector(args.selector);
  if (!el) throw new Error("no element matches " + args.selector);
  if (el.localName !== "select") throw new Error("element is not a <select>");
  const values = args.values || [];
  const labels = args.labels || [];
  const indexes = args.indexes || [];
  const selected = [];
  if (!el.multiple) for (const o of el.options) o.selected = false;
  for (const o of Array.from(el.options)) {
    const idx = Array.prototype.indexOf.call(el.options, o);
    const match = values.includes(o.value) || labels.includes(o.label) || labels.includes(o.text) || indexes.includes(idx);
    if (match) { o.selected = true; selected.push(o.value); if (!el.multiple) break; }
  }
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
  return selected;
})
