(() => {
  const THEMES = ["dark", "light", "contrast"];
  let theme = "dark";
  try {
    const saved = localStorage.getItem("worktrees:ui:theme");
    if (THEMES.includes(saved)) theme = saved;
  } catch {
  }
  document.documentElement.setAttribute("data-theme", theme);
})();
