(() => {
  try {
    const theme = localStorage.getItem("kura:theme:v1");
    if (theme === "dark" || theme === "light") {
      document.documentElement.dataset.theme = theme;
    } else {
      document.documentElement.dataset.theme = window.matchMedia("(prefers-color-scheme: dark)")
        .matches
        ? "dark"
        : "light";
    }
  } catch {
    return;
  }
})();
