(function (args) {
  const el = document.querySelector(args.selector);
  if (!el) return null;
  if (args.scrollIntoView !== false) el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  const r = el.getBoundingClientRect();
  return { x: r.left + window.scrollX, y: r.top + window.scrollY, width: r.width, height: r.height, viewportX: r.left, viewportY: r.top, visible: __sm.isVisible(el) };
})
