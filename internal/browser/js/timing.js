(function () {
  const nav = performance.getEntriesByType("navigation")[0];
  const paints = performance.getEntriesByType("paint");
  const res = performance.getEntriesByType("resource");
  const fp = paints.find((p) => p.name === "first-paint");
  const fcp = paints.find((p) => p.name === "first-contentful-paint");
  let lcp = 0;
  try { const l = performance.getEntriesByType("largest-contentful-paint"); if (l.length) lcp = l[l.length - 1].startTime; } catch (e) {}
  if (!lcp && window.__smLCP) lcp = window.__smLCP;
  const n = nav || {};
  const ms = (v) => (typeof v === "number" && isFinite(v) ? Math.round(v * 100) / 100 : 0);
  return {
    domainLookupMs: ms(n.domainLookupEnd - n.domainLookupStart),
    connectMs: ms(n.connectEnd - n.connectStart),
    ttfbMs: ms(n.responseStart - n.startTime),
    responseMs: ms(n.responseEnd - n.responseStart),
    domInteractiveMs: ms(n.domInteractive),
    domContentLoadedMs: ms(n.domContentLoadedEventEnd),
    domCompleteMs: ms(n.domComplete),
    loadEventMs: ms(n.loadEventEnd),
    firstPaintMs: fp ? ms(fp.startTime) : 0,
    firstContentfulPaintMs: fcp ? ms(fcp.startTime) : 0,
    largestContentfulPaintMs: ms(lcp),
    transferSize: n.transferSize || 0,
    resourceCount: res.length,
    resourceBytes: res.reduce((s, r) => s + (r.transferSize || 0), 0),
  };
})
