import * as React from "react"

import type { StatusWordStatus } from "@/components/ui/status-word"

export interface Verdict {
  status: StatusWordStatus
  note: string
}

export interface Feed {
  name: string
  interval_seconds: number
  last_success_at: string | null
  last_attempt_at: string | null
  next_poll_at: string | null
  window: number
  status: Verdict
}

export interface Status {
  started_at: string
  version: string
  totals: { releases: number; served: number; raw: number; hidden: number; gone: number; new_24h: number; matched: number }
  gaps: number
  feeds: Feed[]
  gate: { status: Verdict; last_request_at: string | null; blocked_until: string | null; failures: number; reason: string; min_gap: string }
  catalogue: { on: boolean; series: number; refreshed_at: string | null; failed_at?: string | null }
  alerts: { status: StatusWordStatus; text: string }[]
}

export interface Release {
  id: number
  title: string
  raw_title: string
  type: string
  category: string
  size_bytes: number
  published_at: string | null
  source: string
  tvdb_id: number | null
  series: string
  freeleech: boolean | null
  double_upload: boolean | null
  status: Verdict
}

export interface ReleasePage {
  items: Release[]
  total: number
  page_size: number
  types: string[]
  sources: string[]
  series: string
}

export interface ReleaseDetail {
  release: Release
  forms: { form: string; title: string }[]
  parsed: {
    ok: boolean
    reason: string
    name: string
    episode_title: string
    country: string
    season: number | null
    episode_from: number | null
    episode_to: number | null
    air_date: string
    year: number | null
    is_pack: boolean
    resolution: string
    source: string
    codec: string
    group: string
    defaulted: string[]
  }
  category_id: number | null
  uploader: string | null
  info_url: string
  freeleech: boolean | null
  double_upload: boolean | null
  internal: boolean | null
  infohash: string | null
  tvdb_source: string
  tmdb_id: number | null
  first_seen_at: string | null
  last_seen_at: string | null
  seen_count: number
  gone_at?: string
  snapshot?: { seeders: number; leechers: number; completed: number; observed_at: string | null }
  umbrella?: { series: string; tvdb_id: number; season: number; episode: number; title: string }
}

export interface SearchPage {
  items: {
    id: number
    title: string
    form: string
    guid: string
    category: number
    size_bytes: number
    published_at: string | null
    tvdb_id: number | null
    internal: boolean | null
    freeleech: boolean | null
    double_upload: boolean | null
  }[]
  total: number
  offset: number
  page_size: number
}

export interface CatalogueData {
  on: boolean
  refreshed_at: string | null
  failed_at?: string | null
  series: { tvdb_id: number; title: string; type: string; titles: number; umbrella: boolean; releases: number; latest_at: string | null }[]
}

export interface Activity {
  gaps: { feed: string; from_id: number; to_id: number; detected_at: string | null }[]
  imports: {
    file: string
    lines: number
    new: number
    duplicate: number
    rejected: number
    started_at: string | null
    finished_at: string | null
  }[]
  backups: { file: string; size_bytes: number; written_at: string | null }[]
  backup_keep: number
}

export interface Settings {
  groups: { name: string; settings: { key: string; value: string }[] }[]
  indexer: { url: string; api_path: string; categories: number[] }
  version: string
  commit: string
  build_date: string
}

export class ApiError extends Error {
  readonly status: number
  /** Seconds the server asked to wait, when it said. */
  readonly retryAfter: number | undefined
  constructor(status: number, message: string, retryAfter?: number) {
    super(message)
    this.status = status
    this.retryAfter = retryAfter
  }
}

/** Called when the server says the session is over. */
let onSignedOut = () => {}
export function setSignedOutHandler(f: () => void) {
  onSignedOut = f
}

const OFFLINE = "The server could not be reached. Try again."

export async function request(path: string, init?: RequestInit): Promise<Response> {
  let res: Response
  try {
    res = await fetch(`ui/api/${path}`, init)
  } catch (e) {
    if (init?.signal?.aborted) throw e
    throw new ApiError(0, OFFLINE)
  }
  if (res.ok) return res
  if (res.status === 401 && path !== "login") onSignedOut()
  const body = (await res.json().catch(() => null)) as { error?: string } | null
  throw new ApiError(res.status, body?.error ?? "The server could not answer. Try again.", Number(res.headers.get("Retry-After")) || undefined)
}

export function postJSON(path: string, body?: unknown): Promise<Response> {
  return request(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

export interface Loaded<T> {
  data: T | undefined
  error: string | undefined
  errorStatus: number | undefined
  /** A request is in flight while older data stays on screen. */
  refreshing: boolean
  /** True while `data` came from a different request path than the current one. */
  stale: boolean
  /** When the data arrived. */
  at: number | undefined
  reload: () => void
}

/**
 * Loads JSON. A changed path or a refresh keeps the data on screen until the new answer arrives,
 * and an answer to an older request is dropped.
 */
export function useApi<T>(path: string | null, refreshMs?: number): Loaded<T> {
  const [state, setState] = React.useState<{ data?: T; error?: string; errorStatus?: number; at?: number; path?: string | null }>({})
  const [busy, setBusy] = React.useState(false)
  const [tick, setTick] = React.useState(0)

  React.useEffect(() => {
    if (path === null) return
    const ctl = new AbortController()
    setBusy(true)
    request(path, { signal: ctl.signal })
      .then((r) => r.json() as Promise<T>)
      .then(
        (data) => {
          if (ctl.signal.aborted) return
          setState({ data, at: Date.now(), path })
          setBusy(false)
        },
        (e: unknown) => {
          if (ctl.signal.aborted) return
          const failure = e instanceof ApiError ? { error: e.message, errorStatus: e.status } : { error: OFFLINE, errorStatus: undefined }
          // A failed refresh of the same view keeps its data; a failed new view has none to show.
          setState((s) => (s.path === path ? { ...s, ...failure } : { ...failure, path }))
          setBusy(false)
        }
      )
    return () => ctl.abort()
  }, [path, tick])

  React.useEffect(() => {
    if (!refreshMs || path === null) return
    const id = setInterval(() => {
      if (!document.hidden) setTick((t) => t + 1)
    }, refreshMs)
    return () => clearInterval(id)
  }, [path, refreshMs])

  const reload = React.useCallback(() => setTick((t) => t + 1), [])
  return { data: state.data, error: state.error, errorStatus: state.errorStatus, refreshing: busy && state.data !== undefined, stale: state.path !== path, at: state.at, reload }
}

/** The current time, ticking, for relative labels. */
export function useNow(everyMs = 10_000): number {
  const [now, setNow] = React.useState(Date.now)
  React.useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), everyMs)
    return () => clearInterval(id)
  }, [everyMs])
  return now
}
