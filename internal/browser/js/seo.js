(function () {
  const issues = [];
  const warn = (id, message, severity) => issues.push({ id: id, severity: severity || "warning", message: message });
  const title = document.title || "";
  const desc = (document.querySelector('meta[name="description"]') || {}).content || "";
  const canonical = document.querySelector('link[rel="canonical"]');
  const h1s = Array.from(document.querySelectorAll("h1")).map((h) => __sm.text(h));
  const imgs = Array.from(document.querySelectorAll("img"));
  const imgsNoAlt = imgs.filter((i) => !i.hasAttribute("alt"));
  const links = Array.from(document.querySelectorAll("a[href]"));
  const emptyLinks = links.filter((a) => !__sm.text(a) && !a.getAttribute("aria-label") && !a.querySelector("img[alt]"));
  const robots = (document.querySelector('meta[name="robots"]') || {}).content || "";
  const viewport = document.querySelector('meta[name="viewport"]');
  const lang = document.documentElement.getAttribute("lang");
  const words = (document.body ? document.body.innerText : "").split(/\s+/).filter(Boolean).length;
  if (!title) warn("missing-title", "The document has no <title>.", "error");
  else if (title.length < 10) warn("short-title", "Title is shorter than 10 characters.");
  else if (title.length > 60) warn("long-title", "Title is longer than 60 characters and may be truncated in search results.");
  if (!desc) warn("missing-description", "No meta description.", "error");
  else if (desc.length > 160) warn("long-description", "Meta description is longer than 160 characters.");
  else if (desc.length < 50) warn("short-description", "Meta description is shorter than 50 characters.");
  if (h1s.length === 0) warn("missing-h1", "No <h1> heading.", "error");
  if (h1s.length > 1) warn("multiple-h1", "Multiple <h1> headings (" + h1s.length + ").");
  if (!canonical) warn("missing-canonical", "No canonical link.");
  if (!viewport) warn("missing-viewport", "No viewport meta tag; the page may not be mobile friendly.", "error");
  if (!lang) warn("missing-lang", "The <html> element has no lang attribute.");
  if (imgsNoAlt.length) warn("images-without-alt", imgsNoAlt.length + " image(s) have no alt attribute.");
  if (emptyLinks.length) warn("links-without-text", emptyLinks.length + " link(s) have no discernible text.");
  if (/noindex/i.test(robots)) warn("noindex", "The page is marked noindex.", "info");
  if (words < 300) warn("thin-content", "Only " + words + " words of visible text.", "info");
  if (!document.querySelector('meta[property="og:title"]')) warn("missing-og", "No Open Graph title.", "info");
  if (!document.querySelector('script[type="application/ld+json"]')) warn("missing-structured-data", "No JSON-LD structured data.", "info");
  if (location.protocol !== "https:" && location.protocol !== "file:") warn("not-https", "The page is not served over HTTPS.", "error");
  const headings = Array.from(document.querySelectorAll("h1,h2,h3,h4,h5,h6")).map((h) => ({ level: Number(h.localName[1]), text: __sm.text(h).slice(0, 200) }));
  let skipped = false;
  for (let i = 1; i < headings.length; i++) if (headings[i].level > headings[i - 1].level + 1) { skipped = true; break; }
  if (skipped) warn("heading-skip", "Heading levels are skipped (e.g. h2 followed by h4).", "info");
  const internal = links.filter((a) => { try { return new URL(a.href).origin === location.origin; } catch (e) { return false; } }).length;
  const score = Math.max(0, 100 - issues.reduce((s, i) => s + (i.severity === "error" ? 15 : i.severity === "warning" ? 7 : 2), 0));
  return {
    url: location.href,
    score: score,
    title: title,
    titleLength: title.length,
    description: desc,
    descriptionLength: desc.length,
    canonical: canonical ? __sm.abs(canonical.getAttribute("href")) : "",
    robots: robots,
    lang: lang || "",
    hasViewport: !!viewport,
    h1: h1s,
    headings: headings.slice(0, 200),
    wordCount: words,
    images: { total: imgs.length, withoutAlt: imgsNoAlt.length },
    links: { total: links.length, internal: internal, external: links.length - internal, withoutText: emptyLinks.length, nofollow: links.filter((a) => /nofollow/i.test(a.rel)).length },
    hreflang: Array.from(document.querySelectorAll('link[rel="alternate"][hreflang]')).map((l) => ({ hreflang: l.getAttribute("hreflang"), href: __sm.abs(l.getAttribute("href")) })),
    openGraph: Object.fromEntries(Array.from(document.querySelectorAll('meta[property^="og:"]')).map((m) => [m.getAttribute("property").slice(3), m.content])),
    structuredDataBlocks: document.querySelectorAll('script[type="application/ld+json"]').length,
    issues: issues,
  };
})
