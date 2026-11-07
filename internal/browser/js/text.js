(function (args) {
  args = args || {};
  const root = args.selector ? document.querySelector(args.selector) : document.body;
  if (!root) return "";
  let t = args.textContent ? root.textContent : root.innerText;
  t = (t || "");
  if (args.collapse !== false) t = t.replace(/[ \t ]+/g, " ").replace(/\s*\n\s*/g, "\n").trim();
  return t;
})
