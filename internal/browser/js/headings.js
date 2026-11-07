(function () {
  return Array.from(document.querySelectorAll("h1,h2,h3,h4,h5,h6")).map((h) => ({ level: Number(h.localName[1]), text: __sm.text(h), id: h.id || undefined }));
})
