(() => {
  const THEMES = ["dark", "light", "contrast"];
  let theme = "dark";
  try {
    const saved = localStorage.getItem("traffic:ui:theme");
    if (THEMES.includes(saved)) theme = saved;
  } catch {}
  document.documentElement.setAttribute("data-theme", theme);
})();
