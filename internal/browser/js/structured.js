(function () {
  const jsonld = [];
  for (const s of document.querySelectorAll('script[type="application/ld+json"]')) {
    try { jsonld.push(JSON.parse(s.textContent)); } catch (e) { jsonld.push({ "@error": "invalid JSON-LD", raw: (s.textContent || "").slice(0, 2000) }); }
  }
  const microdataItem = (el) => {
    const item = { type: el.getAttribute("itemtype") || undefined, id: el.getAttribute("itemid") || undefined, properties: {} };
    const props = Array.from(el.querySelectorAll("[itemprop]")).filter((p) => p.parentElement.closest("[itemscope]") === el);
    for (const p of props) {
      const name = p.getAttribute("itemprop");
      let value;
      if (p.hasAttribute("itemscope")) value = microdataItem(p);
      else if (p.localName === "meta") value = p.getAttribute("content");
      else if (p.localName === "a" || p.localName === "link" || p.localName === "area") value = __sm.abs(p.getAttribute("href"));
      else if (p.localName === "img" || p.localName === "audio" || p.localName === "video" || p.localName === "source" || p.localName === "embed" || p.localName === "iframe") value = __sm.abs(p.getAttribute("src"));
      else if (p.localName === "time") value = p.getAttribute("datetime") || __sm.text(p);
      else if (p.localName === "data" || p.localName === "meter") value = p.getAttribute("value");
      else value = __sm.text(p);
      if (item.properties[name] === undefined) item.properties[name] = value;
      else if (Array.isArray(item.properties[name])) item.properties[name].push(value);
      else item.properties[name] = [item.properties[name], value];
    }
    return item;
  };
  const microdata = Array.from(document.querySelectorAll("[itemscope]")).filter((el) => !el.parentElement || !el.parentElement.closest("[itemscope]")).map(microdataItem);
  const rdfa = Array.from(document.querySelectorAll("[typeof]")).slice(0, 200).map((el) => ({ type: el.getAttribute("typeof"), vocab: el.getAttribute("vocab") || undefined, properties: Object.fromEntries(Array.from(el.querySelectorAll("[property]")).slice(0, 100).map((p) => [p.getAttribute("property"), p.getAttribute("content") || __sm.text(p)])) }));
  return { jsonLd: jsonld, microdata: microdata, rdfa: rdfa };
})
