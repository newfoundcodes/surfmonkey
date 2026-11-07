(function (args) {
  if (args.selector) {
    const el = document.querySelector(args.selector);
    if (!el) throw new Error("no element matches " + args.selector);
    el.scrollIntoView({ block: args.block || "center", inline: args.inline || "nearest", behavior: "instant" });
  } else if (args.to === "bottom") {
    window.scrollTo(0, document.documentElement.scrollHeight);
  } else if (args.to === "top") {
    window.scrollTo(0, 0);
  } else if (typeof args.deltaX === "number" || typeof args.deltaY === "number") {
    window.scrollBy(args.deltaX || 0, args.deltaY || 0);
  } else {
    window.scrollTo(args.x || 0, args.y || 0);
  }
  return { x: window.scrollX, y: window.scrollY };
})
