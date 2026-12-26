import * as React from "react"

import { ApiError, request } from "./api.ts"
import { span } from "./format.ts"

export function explainTorrentError(e: unknown): string {
  if (!(e instanceof ApiError)) return "The torrent could not be downloaded. Try again."
  switch (e.status) {
    case 404:
      return "The site no longer has this torrent."
    case 429:
      return e.retryAfter ? `The site is being given a rest. Try again in ${span(e.retryAfter * 1000)}.` : "The site is being given a rest. Try again later."
    case 503:
      return "The site refused the RSS key. Set a new key and restart."
    case 0:
      return e.message
    default:
      return "The site did not send the torrent. Try again."
  }
}

export function saveBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement("a")
  a.href = url
  a.download = filename
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
}

export interface TorrentDownloadError {
  title: string
  message: string
}

export interface TorrentDownloadState {
  busyIds: ReadonlySet<number>
  errors: ReadonlyMap<number, TorrentDownloadError>
}

export interface TorrentDownloadOutcome {
  id: number
  status: number | null
}

export interface TorrentDownloadDeps {
  fetchTorrent: (id: number) => Promise<Blob>
  saveBlob: (blob: Blob, filename: string) => void
  onSettled?: (outcome: TorrentDownloadOutcome) => void
  onChange: (state: TorrentDownloadState) => void
}

export function createTorrentDownloader(deps: TorrentDownloadDeps) {
  const inFlight = new Set<number>()
  const errors = new Map<number, TorrentDownloadError>()

  const emit = () => {
    deps.onChange({ busyIds: new Set(inFlight), errors: new Map(errors) })
  }

  return {
    download: async (id: number, title: string) => {
      if (inFlight.has(id)) return
      inFlight.add(id)
      errors.delete(id)
      emit()
      let status: number | null = 200
      try {
        const blob = await deps.fetchTorrent(id)
        deps.saveBlob(blob, `${id}.torrent`)
      } catch (e) {
        status = e instanceof ApiError ? e.status : null
        errors.set(id, { title, message: explainTorrentError(e) })
      } finally {
        inFlight.delete(id)
        emit()
        deps.onSettled?.({ id, status })
      }
    },
    clearError: (id: number) => {
      if (errors.delete(id)) emit()
    },
  }
}

async function fetchReleaseTorrent(id: number): Promise<Blob> {
  const res = await request(`releases/${id}/torrent`, { method: "POST" })
  return res.blob()
}

export function useTorrentDownloads(onSettled?: (outcome: TorrentDownloadOutcome) => void) {
  const [state, setState] = React.useState<TorrentDownloadState>(() => ({ busyIds: new Set(), errors: new Map() }))
  const onSettledRef = React.useRef(onSettled)
  React.useEffect(() => {
    onSettledRef.current = onSettled
  })
  const downloader = React.useMemo(
    () =>
      createTorrentDownloader({
        fetchTorrent: fetchReleaseTorrent,
        saveBlob,
        onSettled: (outcome) => onSettledRef.current?.(outcome),
        onChange: setState,
      }),
    []
  )

  return {
    ...state,
    download: downloader.download,
    clearError: downloader.clearError,
  }
}
