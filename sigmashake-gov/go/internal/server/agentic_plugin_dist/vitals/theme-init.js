(() => {
  const THEMES = ["dark", "light", "contrast"];
  let theme = "dark";
  try {
    const saved = window.localStorage.getItem("sigmashake-vitals-theme");
    if (THEMES.includes(saved)) theme = saved;
  } catch {}
  document.documentElement.setAttribute("data-theme", theme);
})();
