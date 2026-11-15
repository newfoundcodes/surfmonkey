(async function (args) {
  args = args || {};
  if (!navigator.clipboard) throw new Error("clipboard API unavailable in this document");
  if (args.op === "write") {
    if (args.html != null) {
      const item = new ClipboardItem({ "text/plain": new Blob([args.text || ""], { type: "text/plain" }), "text/html": new Blob([args.html], { type: "text/html" }) });
      await navigator.clipboard.write([item]);
      return { ok: true, types: ["text/plain", "text/html"] };
    }
    await navigator.clipboard.writeText(args.text || "");
    return { ok: true, types: ["text/plain"] };
  }
  if (args.op === "clear") {
    await navigator.clipboard.writeText("");
    return { ok: true };
  }
  // read: text plus any html/image flavours
  const out = { text: "", types: [] };
  try {
    const items = await navigator.clipboard.read();
    for (const item of items) {
      for (const type of item.types) {
        out.types.push(type);
        const blob = await item.getType(type);
        if (type === "text/plain") out.text = await blob.text();
        else if (type === "text/html") out.html = await blob.text();
        else if (type.startsWith("image/")) {
          const buf = new Uint8Array(await blob.arrayBuffer());
          let bin = "";
          for (let i = 0; i < buf.length; i++) bin += String.fromCharCode(buf[i]);
          out.imageBase64 = btoa(bin);
          out.imageType = type;
        }
      }
    }
  } catch (e) {
    out.text = await navigator.clipboard.readText();
    if (!out.types.length) out.types.push("text/plain");
  }
  return out;
})
