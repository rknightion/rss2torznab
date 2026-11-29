import assert from "node:assert/strict"
import { test } from "node:test"

import { bytes, plural, relative, span } from "./format.ts"

test("spans show the two largest units", () => {
  assert.equal(span(45_000), "45s")
  assert.equal(span(4 * 60_000 + 59_000), "4m")
  assert.equal(span(125 * 60_000), "2h 05m")
  assert.equal(span((3 * 24 + 4) * 3_600_000), "3d 04h")
})

test("relative time says never, past and future", () => {
  const now = Date.parse("2026-11-29T12:00:00Z")
  assert.equal(relative(null, now), "never")
  assert.equal(relative("2026-11-29T11:56:00Z", now), "4m ago")
  assert.equal(relative("2026-11-29T13:20:00Z", now), "in 1h 20m")
})

test("sizes never print 1024 of a unit", () => {
  assert.equal(bytes(0), "0 B")
  assert.equal(bytes(1023), "1023 B")
  assert.equal(bytes(1024), "1.0 KiB")
  assert.equal(bytes(1024 * 1024 - 1), "1.0 MiB")
  assert.equal(bytes(1.5 * 1024 ** 3), "1.5 GiB")
})

test("counts agree with their noun", () => {
  assert.equal(plural(1, "release"), "1 release")
  assert.equal(plural(1248, "release"), "1,248 releases")
  assert.equal(plural(2, "series", "series"), "2 series")
})
