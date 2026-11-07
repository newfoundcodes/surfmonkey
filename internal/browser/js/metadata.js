(function () {
  const meta = {};
  const og = {};
  const twitter = {};
  const other = [];
  for (const m of document.querySelectorAll("meta")) {
    const name = m.getAttribute("name") || m.getAttribute("property") || m.getAttribute("itemprop") || m.getAttribute("http-equiv");
    const content = m.getAttribute("content");
    if (!name || content == null) { if (m.getAttribute("charset")) other.push({ charset: m.getAttribute("charset") }); continue; }
    if (name.startsWith("og:")) og[name.slice(3)] = content;
    else if (name.startsWith("twitter:")) twitter[name.slice(8)] = content;
    else meta[name] = content;
  }
  const links = {};
  const icons = [];
  const alternates = [];
  for (const l of document.querySelectorAll("link[rel]")) {
    const rel = (l.getAttribute("rel") || "").toLowerCase();
    const href = l.getAttribute("href") ? __sm.abs(l.getAttribute("href")) : "";
    if (!href) continue;
    if (rel.includes("icon")) icons.push({ rel: rel, href: href, sizes: l.getAttribute("sizes") || undefined, type: l.getAttribute("type") || undefined });
    else if (rel === "alternate") alternates.push({ href: href, hreflang: l.getAttribute("hreflang") || undefined, type: l.getAttribute("type") || undefined, title: l.getAttribute("title") || undefined });
    else if (rel === "canonical" || rel === "manifest" || rel === "amphtml" || rel === "next" || rel === "prev" || rel === "author" || rel === "license") links[rel] = href;
  }
  const jsonld = [];
  for (const s of document.querySelectorAll('script[type="application/ld+json"]')) {
    try { jsonld.push(JSON.parse(s.textContent)); } catch (e) { jsonld.push({ "@error": "invalid JSON-LD", raw: (s.textContent || "").slice(0, 2000) }); }
  }
  const h = (sel) => Array.from(document.querySelectorAll(sel)).map((e) => __sm.text(e)).filter(Boolean);
  return {
    url: location.href,
    title: document.title,
    description: meta["description"] || og["description"] || twitter["description"] || "",
    lang: document.documentElement.getAttribute("lang") || "",
    charset: document.characterSet,
    canonical: links["canonical"] || "",
    robots: meta["robots"] || "",
    viewport: meta["viewport"] || "",
    themeColor: meta["theme-color"] || "",
    generator: meta["generator"] || "",
    author: meta["author"] || "",
    keywords: meta["keywords"] || "",
    meta: meta,
    openGraph: og,
    twitter: twitter,
    links: links,
    icons: icons,
    alternates: alternates,
    jsonLd: jsonld,
    headings: { h1: h("h1"), h2: h("h2").slice(0, 50), h3: h("h3").slice(0, 100) },
    feeds: Array.from(document.querySelectorAll('link[type="application/rss+xml"], link[type="application/atom+xml"], link[type="application/feed+json"]')).map((l) => ({ href: __sm.abs(l.getAttribute("href")), type: l.getAttribute("type"), title: l.getAttribute("title") || undefined })),
  };
})
