// Runs before the first paint, so a dark page never flashes light. src/lib/theme.ts owns the rule.
;(function () {
  var choice = "light"
  try {
    choice = localStorage.getItem("rss2torznab-theme") || "light"
  } catch (e) {}
  var dark = choice === "dark" || (choice === "system" && matchMedia("(prefers-color-scheme: dark)").matches)
  document.documentElement.dataset.theme = dark ? "dark" : "light"
})()
