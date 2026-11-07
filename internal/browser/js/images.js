(function (opts) {
  opts = opts || {};
  const out = [];
  for (const img of document.querySelectorAll("img, picture source, [style*='background-image']")) {
    let src = "";
    if (img.localName === "img") src = img.currentSrc || img.src || __sm.abs(img.getAttribute("src") || img.getAttribute("data-src") || "");
    else if (img.localName === "source") src = __sm.abs((img.getAttribute("srcset") || "").split(/\s|,/)[0] || "");
    else {
      const m = (img.getAttribute("style") || "").match(/url\((['"]?)(.*?)\1\)/);
      if (m) src = __sm.abs(m[2]);
    }
    if (!src) continue;
    out.push({
      src: src,
      alt: img.getAttribute("alt"),
      title: img.getAttribute("title") || undefined,
      width: img.naturalWidth || img.width || undefined,
      height: img.naturalHeight || img.height || undefined,
      displayWidth: img.clientWidth || undefined,
      displayHeight: img.clientHeight || undefined,
      loading: img.getAttribute("loading") || undefined,
      lazy: !!(img.getAttribute("loading") === "lazy" || img.getAttribute("data-src")),
      visible: __sm.isVisible(img),
      kind: img.localName === "img" ? "img" : img.localName === "source" ? "source" : "background",
    });
    if (opts.limit && out.length >= opts.limit) break;
  }
  return { count: out.length, images: out };
})
