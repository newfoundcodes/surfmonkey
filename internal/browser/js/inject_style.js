(function (args) {
  const st = document.createElement("style");
  if (args.id) st.id = args.id;
  st.setAttribute("data-surfmonkey", "1");
  st.textContent = args.css;
  (document.head || document.documentElement).appendChild(st);
  return true;
})
