// Applies the saved theme before the first paint. A file, not an inline script,
// because the CSP only allows scripts from this origin.
(function () {
  var KEY = "antline-theme";
  var media = window.matchMedia("(prefers-color-scheme: dark)");
  // Used when storage is blocked: the choice then lasts until reload.
  var fallback = "system";

  function read() {
    try {
      var saved = window.localStorage.getItem(KEY);
      return saved === "light" || saved === "dark" ? saved : "system";
    } catch (err) {
      console.warn("theme: storage is not available", err);
      return fallback;
    }
  }

  function apply() {
    var choice = read();
    var dark = choice === "dark" || (choice === "system" && media.matches);
    document.documentElement.classList.toggle("dark", dark);
  }

  function set(choice) {
    fallback = choice;
    try {
      window.localStorage.setItem(KEY, choice);
    } catch (err) {
      console.warn("theme: the choice could not be saved", err);
    }
    apply();
  }

  media.addEventListener("change", apply);
  window.addEventListener("storage", apply);
  window.antlineTheme = { get: read, set: set };
  apply();
})();
