(function (opts) {
  opts = opts || {};
  const origin = location.origin;
  const seen = new Set();
  const out = [];
  for (const a of document.querySelectorAll("a[href], area[href]")) {
    const raw = a.getAttribute("href");
    if (!raw) continue;
    const href = __sm.abs(raw);
    if (opts.unique && seen.has(href)) continue;
    seen.add(href);
    let scheme = "";
    let host = "";
    try { const u = new URL(href); scheme = u.protocol.replace(":", ""); host = u.hostname; } catch (e) {}
    out.push({
      href: href,
      text: __sm.text(a).slice(0, 500),
      title: a.getAttribute("title") || undefined,
      rel: a.getAttribute("rel") || undefined,
      target: a.getAttribute("target") || undefined,
      scheme: scheme,
      host: host,
      internal: href.startsWith(origin),
      nofollow: /\bnofollow\b/i.test(a.getAttribute("rel") || ""),
      visible: __sm.isVisible(a),
    });
    if (opts.limit && out.length >= opts.limit) break;
  }
  return { count: out.length, links: out };
})
