export interface Route {
  /** Path segments after "#/", decoded. */
  path: string[]
  params: URLSearchParams
}

export function normalizeHash(hash: string): string {
  return `#/${hash.replace(/^#\/?/, "")}`
}

export function parseHash(hash: string): Route {
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?", 2)
  const decode = (s: string) => {
    try {
      return decodeURIComponent(s)
    } catch {
      return s
    }
  }
  return { path: path.split("/").filter(Boolean).map(decode), params: new URLSearchParams(query) }
}

/** Builds a hash link, leaving out empty values so a default view has a clean address. */
export function link(path: string, params: Record<string, string | number | undefined> = {}): string {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") q.set(k, String(v))
  const s = q.toString()
  return `#/${path}${s ? "?" + s : ""}`
}

/** The current parameters with some replaced, as a link. Changing a filter starts again at page 1. */
export function withParams(path: string, current: URLSearchParams, changes: Record<string, string | number | undefined>): string {
  const all: Record<string, string | number | undefined> = Object.fromEntries(current)
  if (!("page" in changes)) delete all.page
  return link(path, { ...all, ...changes })
}

export function parsePage(value: string | null): number {
  const n = Number(value)
  return Number.isFinite(n) && n >= 1 ? Math.floor(n) : 1
}

export function clampPage(page: number, total: number, pageSize: number): number {
  const last = Math.max(1, Math.ceil(total / Math.max(1, pageSize)))
  return Math.min(Math.max(1, Math.floor(page) || 1), last)
}

/**
 * Returns a replacement hash when `page` in `params` is invalid or, once `total` and `pageSize`
 * are known, past the last valid page. Returns null when the current route is already valid.
 */
export function clampedPageLink(
  path: string,
  params: URLSearchParams,
  bounds?: { total: number; pageSize: number }
): string | null {
  const page = parsePage(params.get("page"))
  const raw = params.get("page")
  const invalid = raw !== null && raw !== String(page)
  const target = bounds ? clampPage(page, bounds.total, bounds.pageSize) : page
  if (!invalid && target === page) return null
  return withParams(path, params, { page: target > 1 ? target : undefined })
}

export interface HistoryEntry {
  appIndex: number
  appBack: string | null
}

export interface NavTracker {
  index: number
  current: string
  back: string | null
  replacing: string | null
}

function readHistoryEntry(state: unknown): HistoryEntry | null {
  if (!state || typeof state !== "object") return null
  const s = state as Record<string, unknown>
  if (typeof s.appIndex !== "number" || !Number.isInteger(s.appIndex) || s.appIndex < 0) return null
  if (s.appBack !== null && typeof s.appBack !== "string") return null
  return { appIndex: s.appIndex, appBack: s.appBack }
}

/** Initializes in-app history tracking without trusting `window.history.length` from prior sites. */
export function initNav(initialHash: string, historyState: unknown): { tracker: NavTracker; stamp: HistoryEntry } {
  const current = normalizeHash(initialHash)
  const entry = readHistoryEntry(historyState)
  const tracker: NavTracker = entry
    ? { index: entry.appIndex, current, back: entry.appBack, replacing: null }
    : { index: 0, current, back: null, replacing: null }
  return { tracker, stamp: { appIndex: tracker.index, appBack: tracker.back } }
}

export function prepareReplace(tracker: NavTracker, to: string): NavTracker {
  const next = normalizeHash(to)
  if (next === tracker.current) return tracker
  return { ...tracker, replacing: next }
}

export function onHashChange(
  tracker: NavTracker,
  nextHash: string,
  historyState: unknown
): { tracker: NavTracker; stamp: HistoryEntry | null } {
  const next = normalizeHash(nextHash)
  if (tracker.replacing !== null && tracker.replacing === next) {
    const nextTracker: NavTracker = { index: tracker.index, current: next, back: tracker.back, replacing: null }
    return { tracker: nextTracker, stamp: { appIndex: nextTracker.index, appBack: nextTracker.back } }
  }
  const entry = readHistoryEntry(historyState)
  if (entry) {
    return {
      tracker: { index: entry.appIndex, current: next, back: entry.appBack, replacing: null },
      stamp: null,
    }
  }
  if (next === tracker.current) {
    const nextTracker: NavTracker = { ...tracker, replacing: null }
    return { tracker: nextTracker, stamp: { appIndex: nextTracker.index, appBack: nextTracker.back } }
  }
  const nextIndex = tracker.index + 1
  const nextTracker: NavTracker = { index: nextIndex, current: next, back: tracker.current, replacing: null }
  return { tracker: nextTracker, stamp: { appIndex: nextIndex, appBack: tracker.current } }
}

export function backAction(
  tracker: NavTracker,
  fallback: string
): { type: "history-back" } | { type: "navigate"; to: string } {
  if (tracker.index > 0 && tracker.back !== null) return { type: "history-back" }
  return { type: "navigate", to: fallback }
}
