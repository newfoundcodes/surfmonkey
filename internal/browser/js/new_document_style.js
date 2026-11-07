(function (css) {
  const add = () => {
    try {
      const st = document.createElement("style");
      st.setAttribute("data-surfmonkey", "1");
      st.textContent = css;
      (document.head || document.documentElement).appendChild(st);
    } catch (e) {}
  };
  if (document.head || document.documentElement) add(); else document.addEventListener("DOMContentLoaded", add, { once: true });
})
