(function (args) {
  const needle = args.caseSensitive ? args.text : String(args.text).toLowerCase();
  const root = args.selector ? document.querySelector(args.selector) : document.body;
  if (!root) return { count: 0, matches: [] };
  const matches = [];
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, { acceptNode: (n) => (n.parentElement && !["SCRIPT", "STYLE", "NOSCRIPT"].includes(n.parentElement.tagName) && n.nodeValue.trim()) ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_REJECT });
  let count = 0;
  let node;
  while ((node = walker.nextNode())) {
    const hay = args.caseSensitive ? node.nodeValue : node.nodeValue.toLowerCase();
    let idx = hay.indexOf(needle);
    while (idx !== -1) {
      count++;
      if (matches.length < (args.limit || 50)) {
        matches.push({ context: node.nodeValue.slice(Math.max(0, idx - 60), idx + needle.length + 60).trim(), selector: __sm.cssPath(node.parentElement), visible: __sm.isVisible(node.parentElement) });
      }
      idx = hay.indexOf(needle, idx + Math.max(1, needle.length));
    }
  }
  return { count: count, matches: matches };
})
