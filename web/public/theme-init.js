// Apply the remembered theme before first paint so the splash matches without flicker.
(function () {
  try {
    var t = localStorage.getItem("mailsail.theme");
    var dark = t === "dark" || (t !== "light" && window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
    document.documentElement.classList.toggle("dark", dark);
    document.documentElement.classList.toggle("light", t === "light");
  } catch (e) {
    // ignore storage errors
  }
})();
