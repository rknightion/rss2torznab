import assert from "node:assert/strict"
import { test } from "node:test"

import { link, parseHash, withParams } from "./route.ts"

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
