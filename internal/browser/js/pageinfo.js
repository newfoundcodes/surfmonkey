(function () {
  const de = document.documentElement;
  let tz = "";
  try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone; } catch (e) {}
  return {
    url: location.href,
    title: document.title,
    readyState: document.readyState,
    lang: de.getAttribute("lang") || "",
    charset: document.characterSet,
    doctype: document.doctype ? document.doctype.name : "",
    referrer: document.referrer,
    viewport: { x: 0, y: 0, width: window.innerWidth, height: window.innerHeight },
    scrollSize: { x: 0, y: 0, width: Math.max(de.scrollWidth, document.body ? document.body.scrollWidth : 0), height: Math.max(de.scrollHeight, document.body ? document.body.scrollHeight : 0) },
    scrollOffset: { x: window.scrollX, y: window.scrollY, width: 0, height: 0 },
    devicePixelRatio: window.devicePixelRatio,
    userAgent: navigator.userAgent,
    language: navigator.language,
    online: navigator.onLine,
    cookieEnabled: navigator.cookieEnabled,
    elementCount: document.getElementsByTagName("*").length,
    frameCount: window.frames.length,
    linkCount: document.links.length,
    imageCount: document.images.length,
    scriptCount: document.scripts.length,
    timezone: tz,
    colorScheme: window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light",
  };
})
