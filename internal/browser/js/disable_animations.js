(function () {
  if (document.getElementById("__sm-no-anim")) return true;
  const st = document.createElement("style");
  st.id = "__sm-no-anim";
  st.textContent = "*, *::before, *::after { animation-duration: 0s !important; animation-delay: 0s !important; transition-duration: 0s !important; transition-delay: 0s !important; caret-color: transparent !important; scroll-behavior: auto !important; }";
  (document.head || document.documentElement).appendChild(st);
  return true;
})
