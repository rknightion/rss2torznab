import assert from "node:assert/strict"
import { test } from "node:test"

import {
  backAction,
  clampedPageLink,
  clampPage,
  initNav,
  link,
  normalizeHash,
  onHashChange,
  parseHash,
  parsePage,
  prepareReplace,
  withParams,
} from "./route.ts"

test("hashes parse into a path and parameters", () => {
  const r = parseHash("#/releases/42?state=raw&q=a%20b")
  assert.deepEqual(r.path, ["releases", "42"])
  assert.equal(r.params.get("q"), "a b")
  assert.deepEqual(parseHash("").path, [])
  assert.deepEqual(parseHash("#/%E0%A4%A").path, ["%E0%A4%A"])
})

test("links leave out empty values and round-trip", () => {
  assert.equal(link("releases", { q: "", page: undefined }), "#/releases")
  assert.equal(parseHash(link("releases", { q: "a&b=c?d" })).params.get("q"), "a&b=c?d")
})

test("changing a filter starts again at page 1, and paging keeps the filters", () => {
  const now = new URLSearchParams("q=x&page=3")
  assert.equal(withParams("releases", now, { state: "gone" }), "#/releases?q=x&state=gone")
  assert.equal(withParams("releases", now, { page: 4 }), "#/releases?q=x&page=4")
})

test("search category round-trips through links and survives paging", () => {
  const anyCat = link("search", { t: "tvsearch", q: "alpha", cat: "" })
  assert.equal(anyCat, "#/search?t=tvsearch&q=alpha")
  const hd = link("search", { t: "tvsearch", q: "alpha", cat: "5040" })
  assert.equal(hd, "#/search?t=tvsearch&q=alpha&cat=5040")
  const parsed = parseHash(hd)
  assert.equal(parsed.params.get("cat"), "5040")
  assert.equal(withParams("search", parsed.params, { page: 2 }), "#/search?t=tvsearch&q=alpha&cat=5040&page=2")
})

test("page parsing and clamping recover invalid and past-end pages", () => {
  assert.equal(parsePage(null), 1)
  assert.equal(parsePage("0"), 1)
  assert.equal(parsePage("-3"), 1)
  assert.equal(parsePage("nope"), 1)
  assert.equal(parsePage("2.9"), 2)

  assert.equal(clampPage(5, 250, 100), 3)
  assert.equal(clampPage(5, 0, 100), 1)
  assert.equal(clampPage(0, 250, 100), 1)

  assert.equal(clampedPageLink("releases", new URLSearchParams("")), null)
  assert.equal(clampedPageLink("releases", new URLSearchParams("page=1"), { total: 0, pageSize: 100 }), null)
  assert.equal(clampedPageLink("releases", new URLSearchParams("page=0")), "#/releases")
  assert.equal(clampedPageLink("releases", new URLSearchParams("state=raw&page=-2"), { total: 250, pageSize: 100 }), "#/releases?state=raw")
  assert.equal(clampedPageLink("releases", new URLSearchParams("state=raw&page=9"), { total: 250, pageSize: 100 }), "#/releases?state=raw&page=3")
  assert.equal(clampedPageLink("catalogue", new URLSearchParams("q=show&page=4"), { total: 50, pageSize: 200 }), "#/catalogue?q=show")
  assert.equal(
    clampedPageLink("search", new URLSearchParams("t=tvsearch&cat=5045&page=9"), { total: 150, pageSize: 100 }),
    "#/search?t=tvsearch&cat=5045&page=2"
  )
  assert.equal(
    clampedPageLink("search", new URLSearchParams("t=tvsearch&cat=5045&page=2"), { total: 150, pageSize: 100 }),
    null
  )
})

test("in-app navigation history keeps direct opens inside the app and preserves filters on Back", () => {
  assert.equal(normalizeHash(""), "#/")
  assert.equal(normalizeHash("#releases"), "#/releases")

  // Direct open of a release (even when external history exists) falls back to Releases.
  const direct = initNav("#/releases/42", null)
  assert.deepEqual(backAction(direct.tracker, "#/releases"), { type: "navigate", to: "#/releases" })

  // In-app navigation from a filtered list records the previous entry so Back returns to it.
  const listInit = initNav("#/releases?state=raw&page=2", null)
  const detailStep = onHashChange(listInit.tracker, "#/releases/42", null)
  assert.equal(detailStep.tracker.index, 1)
  assert.equal(detailStep.tracker.back, "#/releases?state=raw&page=2")
  assert.deepEqual(backAction(detailStep.tracker, "#/releases"), { type: "history-back" })

  // Browser back/forward restores stamped history entries without creating extra stack depth.
  const browserBack = onHashChange(detailStep.tracker, "#/releases?state=raw&page=2", listInit.stamp)
  assert.equal(browserBack.tracker.index, 0)
  assert.equal(browserBack.tracker.back, null)
  assert.equal(browserBack.stamp, null)
  const browserFwd = onHashChange(browserBack.tracker, "#/releases/42", detailStep.stamp)
  assert.equal(browserFwd.tracker.index, 1)
  assert.equal(browserFwd.tracker.back, "#/releases?state=raw&page=2")

  // Replace navigation (e.g. clamping an out-of-range page) preserves index and back even if history.state is cleared.
  const searchOut = onHashChange(listInit.tracker, "#/search?t=tvsearch&cat=5040&page=9", null)
  const armed = prepareReplace(searchOut.tracker, "#/search?t=tvsearch&cat=5040&page=2")
  const clamped = onHashChange(armed, "#/search?t=tvsearch&cat=5040&page=2", null)
  assert.equal(clamped.tracker.index, 1)
  assert.equal(clamped.tracker.back, "#/releases?state=raw&page=2")
  const afterClampedDetail = onHashChange(clamped.tracker, "#/releases/99", null)
  assert.equal(afterClampedDetail.tracker.back, "#/search?t=tvsearch&cat=5040&page=2")
  assert.deepEqual(backAction(afterClampedDetail.tracker, "#/releases"), { type: "history-back" })
})
