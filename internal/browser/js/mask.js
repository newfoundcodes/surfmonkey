(function (args) {
  args = args || {};
  const ATTR = "data-surfmonkey-mask";
  if (args.remove) {
    let n = 0;
    for (const el of document.querySelectorAll("[" + ATTR + "]")) { el.remove(); n++; }
    return n;
  }
  const color = args.color || "#FF00FF";
  let count = 0;
  const root = document.documentElement;
  for (const sel of args.selectors || []) {
    let nodes;
    try { nodes = __sm.find(sel); } catch (e) { continue; }
    for (const el of nodes) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 && r.height === 0) continue;
      const box = document.createElement("div");
      box.setAttribute(ATTR, "");
      box.style.cssText = "position:absolute;left:" + (r.left + window.scrollX) + "px;top:" + (r.top + window.scrollY) + "px;width:" + r.width + "px;height:" + r.height + "px;background:" + color + ";z-index:2147483647;pointer-events:none;box-sizing:border-box;";
      root.appendChild(box);
      count++;
    }
  }
  if (args.hideCaret) {
    const style = document.createElement("style");
    style.setAttribute(ATTR, "");
    style.textContent = "*, *::before, *::after { caret-color: transparent !important; }";
    root.appendChild(style);
  }
  return count;
})