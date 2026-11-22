/* Runs before the page paints, so the theme and the sidebar width never flash. */
try {
  var t = localStorage.getItem("vmgen.theme");
  if (t === "light" || t === "dark") document.documentElement.setAttribute("data-theme", t);
  if (localStorage.getItem("vmgen.rail") === "1") document.documentElement.classList.add("rail");
} catch (_) {}
