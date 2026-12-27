// Paint the saved theme before the modules load. A new monitor starts dark.
let theme = "dark";
try {
  const choice = JSON.parse(localStorage.getItem("kaji-status"))?.theme;
  if (choice === "light" || choice === "auto") theme = choice;
} catch { /* Storage may be unavailable. */ }
if (theme !== "auto") document.documentElement.dataset.theme = theme;
