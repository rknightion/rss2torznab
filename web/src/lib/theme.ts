import * as React from "react"

export type ThemeChoice = "light" | "dark" | "system"

const KEY = "rss2torznab-theme"
const darkQuery = "(prefers-color-scheme: dark)"

function read(): ThemeChoice {
  try {
    const v = localStorage.getItem(KEY)
    return v === "dark" || v === "system" ? v : "light"
  } catch {
    return "light"
  }
}

function apply(choice: ThemeChoice) {
  const dark = choice === "dark" || (choice === "system" && matchMedia(darkQuery).matches)
  document.documentElement.dataset.theme = dark ? "dark" : "light"
}

/** Light is the default; "system" follows the operating system as it changes. */
export function useTheme(): [ThemeChoice, (c: ThemeChoice) => void] {
  const [choice, setChoice] = React.useState(read)
  React.useEffect(() => {
    apply(choice)
    if (choice !== "system") return
    const media = matchMedia(darkQuery)
    const follow = () => apply("system")
    media.addEventListener("change", follow)
    return () => media.removeEventListener("change", follow)
  }, [choice])
  return [
    choice,
    (c) => {
      try {
        localStorage.setItem(KEY, c)
      } catch {
        // Private windows may refuse storage; the choice then lasts for this page.
      }
      setChoice(c)
    },
  ]
}
