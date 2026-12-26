import assert from "node:assert/strict"
import { test } from "node:test"

import { ApiError } from "./api.ts"
import { createTorrentDownloader, explainTorrentError, type TorrentDownloadOutcome, type TorrentDownloadState } from "./torrent.ts"

test("explainTorrentError matches release-page messages", () => {
  assert.equal(explainTorrentError(new ApiError(404, "not found")), "The site no longer has this torrent.")
  assert.equal(explainTorrentError(new ApiError(429, "busy", 45)), "The site is being given a rest. Try again in 45s.")
  assert.equal(explainTorrentError(new ApiError(429, "busy")), "The site is being given a rest. Try again later.")
  assert.equal(explainTorrentError(new ApiError(503, "auth")), "The site refused the RSS key. Set a new key and restart.")
  assert.equal(explainTorrentError(new ApiError(0, "The server could not be reached. Try again.")), "The server could not be reached. Try again.")
  assert.equal(explainTorrentError(new ApiError(500, "err")), "The site did not send the torrent. Try again.")
  assert.equal(explainTorrentError(new Error("boom")), "The torrent could not be downloaded. Try again.")
})

test("createTorrentDownloader sends at most one request while busy and clears busy on settle", async () => {
  let resolveFetch!: (b: Blob) => void
  const calls: number[] = []
  const saved: string[] = []
  const states: TorrentDownloadState[] = []
  const outcomes: TorrentDownloadOutcome[] = []

  const dl = createTorrentDownloader({
    fetchTorrent: (id) => {
      calls.push(id)
      return new Promise((resolve) => {
        resolveFetch = resolve
      })
    },
    saveBlob: (_blob, filename) => saved.push(filename),
    onSettled: (o) => outcomes.push(o),
    onChange: (s) => states.push(s),
  })

  const first = dl.download(42, "Fictional pilot")
  const second = dl.download(42, "Fictional pilot")

  assert.deepEqual(calls, [42])
  assert.equal(states.at(-1)?.busyIds.has(42), true)

  resolveFetch(new Blob(["torrent"]))
  await Promise.all([first, second])

  assert.deepEqual(calls, [42])
  assert.deepEqual(saved, ["42.torrent"])
  assert.equal(states.at(-1)?.busyIds.size, 0)
  assert.equal(states.at(-1)?.errors.size, 0)
  assert.deepEqual(outcomes, [{ id: 42, status: 200 }])
})

test("createTorrentDownloader tracks concurrent rows independently and reports failures", async () => {
  let reject42!: (err: unknown) => void
  let resolve43!: (b: Blob) => void
  const saved: string[] = []
  const outcomes: TorrentDownloadOutcome[] = []
  let latest: TorrentDownloadState = { busyIds: new Set(), errors: new Map() }

  const dl = createTorrentDownloader({
    fetchTorrent: (id) =>
      new Promise((resolve, reject) => {
        if (id === 42) reject42 = reject
        else resolve43 = resolve
      }),
    saveBlob: (_blob, filename) => saved.push(filename),
    onSettled: (o) => outcomes.push(o),
    onChange: (s) => {
      latest = s
    },
  })

  const p42 = dl.download(42, "Fictional pilot")
  const p43 = dl.download(43, "Fictional finale")
  assert.deepEqual([...latest.busyIds].sort(), [42, 43])

  reject42(new ApiError(404, "not found"))
  await p42

  assert.deepEqual([...latest.busyIds], [43])
  assert.equal(latest.errors.get(42)?.message, "The site no longer has this torrent.")
  assert.deepEqual(outcomes, [{ id: 42, status: 404 }])
  assert.deepEqual(saved, [])

  dl.clearError(42)
  assert.equal(latest.errors.size, 0)
  assert.deepEqual([...latest.busyIds], [43])

  resolve43(new Blob(["ok"]))
  await p43
  assert.equal(latest.busyIds.size, 0)
  assert.deepEqual(saved, ["43.torrent"])
  assert.deepEqual(outcomes, [
    { id: 42, status: 404 },
    { id: 43, status: 200 },
  ])
})

test("starting another torrent download preserves the named failure", async () => {
  const states: { busyIds: ReadonlySet<number>; errors?: ReadonlyMap<number, { title: string; message: string }> }[] = []
  let finishSecond!: (b: Blob) => void
  const dl = createTorrentDownloader({
    fetchTorrent: (id) => id === 42
      ? Promise.reject(new ApiError(404, "not found"))
      : new Promise((resolve) => { finishSecond = resolve }),
    saveBlob: () => {},
    onChange: (state) => states.push(state),
  })
  const download: (id: number, title: string) => Promise<void> = dl.download
  const failure = { title: "Fictional pilot", message: "The site no longer has this torrent." }

  await download(42, failure.title)
  const pending = download(43, "Fictional finale")
  try {
    assert.equal(states.at(-1)?.busyIds.has(43), true)
    assert.deepEqual(states.at(-1)?.errors?.get(42), failure, "starting another download erased the named failure")
  } finally {
    finishSecond(new Blob(["torrent"]))
    await pending
  }
  assert.deepEqual(states.at(-1)?.errors?.get(42), failure, "another download settling erased the named failure")
})
