(function () {
  const fonts = [];
  try { for (const f of document.fonts) fonts.push({ family: f.family, style: f.style, weight: f.weight, status: f.status }); } catch (e) {}
  const used = new Set();
  for (const el of Array.from(document.querySelectorAll("body, body *")).slice(0, 3000)) used.add(window.getComputedStyle(el).fontFamily);
  return { declared: fonts, computedFamilies: Array.from(used) };
})
