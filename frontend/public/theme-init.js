(() => {
  try {
    const theme = localStorage.getItem("kura:theme:v1");
    if (theme === "dark" || theme === "light") {
      document.documentElement.dataset.theme = theme;
    }
  } catch {
    return;
  }
})();
