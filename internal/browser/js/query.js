(function (q) {
  let nodes = q.xpath ? __sm.evalXPath(q.xpath) : Array.from(document.querySelectorAll(q.selector));
  if (q.visibleOnly) nodes = nodes.filter(__sm.isVisible);
  if (q.text) {
    const needle = q.text.toLowerCase();
    nodes = nodes.filter((n) => __sm.text(n).toLowerCase().includes(needle));
  }
  const total = nodes.length;
  const limit = q.limit > 0 ? q.limit : 100;
  const items = nodes.slice(0, limit).map((n, i) => __sm.serialize(n, i, { includeHtml: q.includeHtml, attributes: q.attributes }));
  return { total: total, count: items.length, elements: items };
})
