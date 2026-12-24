import * as React from "react"

import {
  backAction,
  initNav,
  normalizeHash,
  onHashChange,
  parseHash,
  prepareReplace,
  type HistoryEntry,
  type NavTracker,
  type Route,
} from "@/lib/route"

function stampHistory(entry: HistoryEntry) {
  try {
    const base = window.history.state && typeof window.history.state === "object" ? window.history.state : {}
    window.history.replaceState({ ...base, ...entry }, "")
  } catch {
    // Ignore history API restrictions in locked-down contexts.
  }
}

let tracker: NavTracker = { index: 0, current: "#/", back: null, replacing: null }

if (typeof window !== "undefined") {
  const initial = initNav(window.location.hash, window.history.state)
  tracker = initial.tracker
  stampHistory(initial.stamp)
  window.addEventListener("hashchange", () => {
    const next = onHashChange(tracker, window.location.hash, window.history.state)
    tracker = next.tracker
    if (next.stamp) stampHistory(next.stamp)
  })
}

const subscribe = (f: () => void) => {
  window.addEventListener("hashchange", f)
  return () => window.removeEventListener("hashchange", f)
}

export function useRoute(): Route {
  const hash = React.useSyncExternalStore(subscribe, () => window.location.hash)
  return React.useMemo(() => parseHash(hash), [hash])
}

export function navigate(to: string, replace = false) {
  if (replace) {
    if (normalizeHash(window.location.hash) === normalizeHash(to)) return
    tracker = prepareReplace(tracker, to)
    window.location.replace(to)
  } else {
    window.location.hash = to
  }
}

export function canGoBack(): boolean {
  return tracker.index > 0 && tracker.back !== null
}

export function goBack(fallback: string) {
  const action = backAction(tracker, fallback)
  if (action.type === "history-back") window.history.back()
  else navigate(action.to)
}
