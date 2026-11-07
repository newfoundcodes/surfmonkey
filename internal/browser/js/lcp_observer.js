(function () {
  try {
    new PerformanceObserver((list) => { const entries = list.getEntries(); if (entries.length) window.__smLCP = entries[entries.length - 1].startTime; }).observe({ type: "largest-contentful-paint", buffered: true });
  } catch (e) {}
})()
