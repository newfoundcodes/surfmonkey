(function (args) {
  let count = 0;
  const mode = args.mode || "hide";
  for (const sel of args.selectors || []) {
    let nodes;
    try { nodes = document.querySelectorAll(sel); } catch (e) { continue; }
    for (const n of nodes) {
      count++;
      if (mode === "remove") n.remove();
      else if (mode === "highlight") { n.style.outline = (args.color || "3px solid #ff3b30"); n.style.outlineOffset = "2px"; }
      else if (mode === "show") { n.style.visibility = ""; n.style.display = ""; }
      else n.style.setProperty("visibility", "hidden", "important");
    }
  }
  return count;
})
