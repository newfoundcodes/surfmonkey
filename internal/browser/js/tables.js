(function (opts) {
  opts = opts || {};
  const tables = __sm.find(opts.selector || "table").filter((t) => t.localName === "table");
  const out = [];
  for (const t of tables.slice(0, opts.limit || 50)) {
    const rows = Array.from(t.querySelectorAll("tr"));
    let headers = Array.from(t.querySelectorAll("thead th, thead td")).map((c) => __sm.text(c));
    let bodyRows = rows;
    if (headers.length === 0 && rows.length && rows[0].querySelectorAll("th").length) {
      headers = Array.from(rows[0].querySelectorAll("th, td")).map((c) => __sm.text(c));
      bodyRows = rows.slice(1);
    } else if (headers.length) {
      bodyRows = rows.filter((r) => !r.closest("thead"));
    }
    const data = bodyRows.slice(0, opts.maxRows || 5000).map((r) => Array.from(r.querySelectorAll("td, th")).map((c) => __sm.text(c)));
    const records = headers.length ? data.map((row) => { const o = {}; headers.forEach((hname, i) => { o[hname || "col" + i] = row[i] != null ? row[i] : ""; }); return o; }) : undefined;
    out.push({ caption: __sm.text(t.querySelector("caption") || { innerText: "" }), id: t.id || undefined, headers: headers, rows: data, records: records, rowCount: data.length, selector: __sm.cssPath(t) });
  }
  return { count: out.length, tables: out };
})
