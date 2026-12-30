import assert from "node:assert/strict"
import { test } from "node:test"
import { fileURLToPath } from "node:url"
import { chromium } from "playwright"
import { createServer } from "vite"

const statusNote = "The original title is served."
const release = {
  id: 1, title: "Fictional release", raw_title: "Fictional.Release", type: "Episode", category: "TV",
  size_bytes: 0, published_at: null, source: "Feed", tvdb_id: null, series: "",
  status: { status: "info", note: statusNote },
}
const detail = { release, forms: [], parsed: { ok: false, reason: "no-marker" } }

async function consolePage(t, respond) {
  const server = await createServer({
    root: fileURLToPath(new URL("../", import.meta.url)),
    logLevel: "error",
    server: { host: "127.0.0.1", port: 0, strictPort: true, hmr: false },
  })
  t.after(() => server.close())
  await server.listen()
  const origin = server.resolvedUrls.local[0]
  const browser = await chromium.launch()
  t.after(() => browser.close())
  const page = await browser.newPage({ viewport: { width: 1440, height: 720 } })
  page.setDefaultTimeout(5_000)
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url())
    if (url.origin !== new URL(origin).origin) return route.abort()
    if (url.pathname === "/ui/api/session") return route.fulfill({ json: { signed_in: true } })
    if (url.pathname === "/ui/api/status") return route.fulfill({ json: {
      totals: { releases: 1, served: 1, matched: 0, raw: 0, hidden: 0, gone: 0, new_24h: 1 },
      started_at: "2026-01-01T00:00:00Z", catalogue: { on: false }, feeds: [], alerts: [], gaps: 0,
      gate: { status: { status: "ok", note: "" }, min_gap: "2s", failures: 0, last_request_at: null },
    } })
    if (url.pathname.startsWith("/ui/api/")) return respond(route, url)
    return route.continue()
  })
  return { page, go: (hash) => page.goto(`${origin}#/${hash}`) }
}

function luminance(rgb) {
  const weights = [0.2126, 0.7152, 0.0722]
  return rgb.match(/\d+/g).reduce((sum, value, channel) => {
    const c = Number(value) / 255
    return sum + weights[channel] * (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
  }, 0)
}

test("release status note has AA contrast in both themes", { timeout: 30_000 }, async (t) => {
  const { page, go } = await consolePage(t, (route) => route.fulfill({ json: detail }))
  await go("releases/1")
  const note = page.getByText(statusNote, { exact: true })
  const appearance = page.getByRole("combobox", { name: "Appearance" })
  for (const theme of ["dark", "light"]) {
    await appearance.selectOption(theme)
    await page.waitForFunction((theme) => document.documentElement.dataset.theme === theme, theme)
    const [ink, backing] = await note.evaluate((el) => {
      for (let panel = el; panel; panel = panel.parentElement) {
        const { backgroundColor } = getComputedStyle(panel)
        if (backgroundColor !== "rgba(0, 0, 0, 0)") return [getComputedStyle(el).color, backgroundColor]
      }
      throw new Error("No background behind the status note")
    })
    const luminances = [luminance(ink), luminance(backing)].sort((a, b) => b - a)
    const contrast = (luminances[0] + 0.05) / (luminances[1] + 0.05)
    t.diagnostic(`${theme} contrast: ${contrast.toFixed(2)}:1`)
    assert.ok(contrast >= 4.5, `${theme} status note contrast must be at least 4.5:1`)
  }
})

test("Release detail labels the one-off form", { timeout: 30_000 }, async (t) => {
  const form = { form: "one-off", title: "Fictional.Release.2026" }
  const { page, go } = await consolePage(t, (route, url) => url.pathname === "/ui/api/releases/1"
    ? route.fulfill({ json: { ...detail, forms: [form], parsed: { ok: true } } })
    : route.abort())
  await go("releases/1")
  const row = page.getByRole("row").filter({ has: page.getByRole("cell", { name: form.title, exact: true }) })
  await row.waitFor()
  assert.deepEqual(await row.getByRole("cell").allTextContents(), ["One-off", form.title])
})

for (const [reason, expected] of [
  ["title-too-long", /1024-byte limit/],
  ["constructor", /Reason code: constructor\b/],
]) {
  test(`Release detail explains unrecognised titles: ${reason}`, { timeout: 30_000 }, async (t) => {
    const { page, go } = await consolePage(t, (route, url) => url.pathname === "/ui/api/releases/1"
      ? route.fulfill({ json: { ...detail, parsed: { ok: false, reason } } })
      : route.abort())
    await go("releases/1")
    const explanation = page.getByRole("tabpanel", { name: "Titles" }).getByText(/^This title was not recognised\./)
    await explanation.waitFor()
    assert.match(await explanation.innerText(), expected, `missing explanation for ${reason}`)
  })
}

test("forced colours keep outlines on links, copy buttons and tables", { timeout: 30_000 }, async (t) => {
  const { page, go } = await consolePage(t, (route) => route.fulfill({ json: { items: [release], total: 1, page_size: 100 } }))
  await page.setViewportSize({ width: 800, height: 900 })
  await page.emulateMedia({ forcedColors: "active" })
  const missing = []
  const checkOutline = async (control, label) => {
    await control.focus()
    const visible = await control.evaluate((el) => {
      const { outlineStyle, outlineWidth } = getComputedStyle(el)
      return el.matches(":focus-visible") && outlineStyle !== "none" && parseFloat(outlineWidth) > 0
    })
    if (!visible) missing.push(label)
  }

  await go("")
  const link = page.getByRole("link", { name: "All releases", exact: true })
  await link.waitFor()
  await page.keyboard.press("Tab")
  await checkOutline(link, "All releases link")
  await checkOutline(page.getByRole("button", { name: /^Copy Minimum gap:/ }), "copy button")

  await go("releases")
  const results = page.getByRole("region", { name: "Results" })
  await checkOutline(results, "results scroll region")
  await checkOutline(results.locator('[data-slot="table-container"][tabindex="0"]'), "overflowing table container")
  assert.deepEqual(missing, [], "controls without a visible focus outline in forced colours")
})

test("Shift+Tab scrolls a row control clear of the sticky header", { timeout: 30_000 }, async (t) => {
  const items = Array.from({ length: 40 }, (_, i) => ({ ...release, id: i + 1, title: `Sample ${i + 1}` }))
  const { page, go } = await consolePage(t, (route) => route.fulfill({ json: { items, page_size: 100, total: items.length } }))
  await go("releases")
  const region = page.getByRole("region", { name: "Results" })
  const previous = region.getByRole("button", { name: "Download torrent for Sample 10", exact: true })
  await region.getByRole("link", { name: "Sample 11", exact: true }).focus()
  await previous.evaluate((button) => {
    const region = button.closest('[role="region"]')
    region.scrollTop += button.getBoundingClientRect().top - region.getBoundingClientRect().top - 4
  })
  await page.keyboard.press("Shift+Tab")
  assert.equal(await previous.evaluate((button) => button === document.activeElement), true)
  const header = await region.locator("thead").boundingBox()
  const control = await previous.boundingBox()
  const viewport = await region.boundingBox()
  assert.ok(control.y >= header.y + header.height, "focused download is covered by the sticky header")
  assert.ok(control.y + control.height <= viewport.y + viewport.height, "focused download is cut off at the bottom")
})

test("results stay usable on short, narrow and text-zoomed pages", { timeout: 45_000 }, async (t) => {
  const items = Array.from({ length: 8 }, (_, i) => ({ ...release, id: i + 1, title: `Sample ${i + 1}`, guid: `urn:sample:${i + 1}` }))
  const series = Array.from({ length: 201 }, (_, i) => ({ tvdb_id: i + 1, title: `Series ${i + 1}`, type: "Standard", titles: 1, releases: 1 }))
  const { page, go } = await consolePage(t, (route, url) => url.pathname.endsWith("/catalogue")
    ? route.fulfill({ json: { on: true, series, refreshed_at: null } })
    : route.fulfill({ json: { items, total: 16, page_size: 8, offset: 0 } }))

  for (const [width, height, fontSize] of [[320, 256, ""], [640, 400, ""], [390, 844, ""], [1280, 800, "32px"]]) {
    await page.setViewportSize({ width, height })
    for (const view of ["releases", "search?t=tvsearch&q=Sample", "catalogue"]) {
      await go(view)
      await page.evaluate((size) => { document.documentElement.style.fontSize = size }, fontSize)
      const results = page.getByRole("region", { name: "Results" })
      const [pane, header, row] = await results.evaluate((el) => [
        el.clientHeight, el.querySelector("thead").offsetHeight, el.querySelector("tbody tr").offsetHeight,
      ])
      assert.ok(row > 0 && pane >= header + row, `${view} at ${width}x${height} ${fontSize}: results must show a whole row`)
      await results.getByRole("link", { name: view === "catalogue" ? "Series 200" : "Sample 8", exact: true }).scrollIntoViewIfNeeded()
      await page.getByRole("navigation", { name: "Pages" }).getByRole("button", { name: "Next", exact: true }).scrollIntoViewIfNeeded()
    }
  }
})

async function pressEnter(page, control) {
  await control.focus()
  await page.keyboard.press("Enter")
}

test("Search pagination keeps focus through loading and page boundaries", { timeout: 30_000 }, async (t) => {
  let finishLastPage
  const lastPage = new Promise((resolve) => { finishLastPage = resolve })
  let failNextPage = false
  const { page, go } = await consolePage(t, async (route, url) => {
    const offset = Number(url.searchParams.get("offset"))
    if (offset === 200) await lastPage
    if (failNextPage) return route.fulfill({ status: 500, json: { error: "Search failed" } })
    return route.fulfill({ json: {
      offset, total: 201, page_size: 100,
      items: [{ ...release, id: offset + 1, title: `Result at ${offset}`, guid: `urn:sample:${offset}` }],
    } })
  })
  const next = page.getByRole("button", { name: "Next", exact: true })
  const previous = page.getByRole("button", { name: "Previous", exact: true })
  await go("search?t=tvsearch&page=2")
  await page.getByRole("link", { name: "Result at 100", exact: true }).waitFor()
  await pressEnter(page, next)
  try {
    await page.getByRole("status", { name: "Loading", exact: true }).waitFor()
    const focusedButton = await page.evaluate(() => document.activeElement.closest("button")?.textContent.trim() ?? document.activeElement.tagName)
    assert.equal(focusedButton, "Next", "Search pagination lost focus while loading")
  } finally {
    finishLastPage()
  }
  await page.getByRole("link", { name: "Result at 200", exact: true }).waitFor()
  assert.equal(await next.evaluate((button) => button === document.activeElement), true, "Next lost focus at the last page")
  assert.equal(await next.getAttribute("aria-disabled"), "true")
  await page.keyboard.press("Enter")
  assert.equal(new URL(page.url()).hash, "#/search?t=tvsearch&page=3")

  await pressEnter(page, previous)
  await page.getByRole("link", { name: "Result at 100", exact: true }).waitFor()
  await page.keyboard.press("Enter")
  await page.getByRole("link", { name: "Result at 0", exact: true }).waitFor()
  assert.equal(await previous.evaluate((button) => button === document.activeElement), true, "Previous lost focus at the first page")
  assert.equal(await previous.getAttribute("aria-disabled"), "true")

  failNextPage = true
  await pressEnter(page, next)
  await page.getByRole("alert").filter({ hasText: "Search failed" }).waitFor()
  assert.equal(await page.getByRole("main").evaluate((main) => main === document.activeElement), true, "a failed page load lost focus")
})

test("Releases returns focus after dismissing a download alert", { timeout: 30_000 }, async (t) => {
  const { page, go } = await consolePage(t, (route, url) => url.pathname.endsWith("/torrent")
    ? route.fulfill({ status: 429, json: { error: "Busy" } })
    : route.fulfill({ json: { items: [release], total: 1, page_size: 100 } }))
  await go("releases")
  await pressEnter(page, page.getByRole("button", { name: `Download torrent for ${release.title}` }))
  const dismiss = page.getByRole("button", { name: "Dismiss", exact: true })
  await pressEnter(page, dismiss)
  await dismiss.waitFor({ state: "detached" })
  assert.equal(await page.getByRole("main").evaluate((main) => main === document.activeElement), true, "dismissal lost focus")
})

for (const [query, label] of [["tvdb=1", "Clear series Sample series"], ["q=empty", "Clear filters"]]) {
  test(`Releases returns focus to Search titles after ${label}`, { timeout: 30_000 }, async (t) => {
    const { page, go } = await consolePage(t, (route, url) => {
      const items = url.searchParams.has("q") ? [] : [release]
      return route.fulfill({ json: { items, total: items.length, page_size: 100, series: "Sample series" } })
    })
    await go(`releases?${query}`)
    const reset = page.getByRole("button", { name: label, exact: true })
    await pressEnter(page, reset)
    await reset.waitFor({ state: "detached" })
    const input = page.getByRole("searchbox", { name: "Search titles" })
    assert.equal(await input.evaluate((el) => el === document.activeElement), true, `${label} lost focus`)
  })
}

for (const view of ["releases", "search?t=tvsearch"]) {
  test(`${view} row downloads announce the wait and keep named failures`, { timeout: 30_000 }, async (t) => {
    const items = [
      { ...release, title: "Fictional pilot", guid: "urn:sample:1" },
      { ...release, id: 2, title: "Fictional finale", guid: "urn:sample:2" },
    ]
    let finishFirst, finishSecond
    const first = new Promise((resolve) => { finishFirst = resolve })
    const second = new Promise((resolve) => { finishSecond = resolve })
    const { page, go } = await consolePage(t, async (route, url) => {
      if (!url.pathname.endsWith("/torrent")) return route.fulfill({ json: { items, total: 2, page_size: 100 } })
      await (url.pathname.includes("/1/") ? first : second)
      return route.fulfill({ status: 429, json: { error: "Busy" } })
    })
    const waiting = page.getByRole("status").filter({ hasText: "Waiting for the site" })
    const alerts = page.getByRole("alert")
    const firstAlert = alerts.filter({ hasText: items[0].title })
    const secondAlert = alerts.filter({ hasText: items[1].title })
    await go(view)
    try {
      await pressEnter(page, page.getByRole("button", { name: `Download torrent for ${items[0].title}` }))
      await page.locator('button[aria-busy="true"]').waitFor()
      assert.equal(await waiting.isVisible(), true, "a pending row download has no visible live waiting status")
      finishFirst()
      await firstAlert.waitFor()

      await pressEnter(page, page.getByRole("button", { name: `Download torrent for ${items[1].title}` }))
      await page.locator('button[aria-busy="true"]').waitFor()
      assert.equal(await firstAlert.isVisible(), true, "starting another row cleared the first failure")
      assert.equal(await waiting.isVisible(), true)
      finishSecond()
      await secondAlert.waitFor()
      await waiting.waitFor({ state: "hidden" })
      assert.equal(await firstAlert.isVisible(), true, "another row failing cleared the first failure")

      await pressEnter(page, firstAlert.getByRole("button", { name: "Dismiss", exact: true }))
      await firstAlert.waitFor({ state: "detached" })
      assert.equal(await secondAlert.isVisible(), true, "dismissing one failure cleared another")
      assert.equal(await page.getByRole("main").evaluate((main) => main === document.activeElement), true, "dismissal lost focus")
    } finally {
      finishFirst()
      finishSecond()
    }
  })
}

test("a gone release download keeps focus without adding a Tab stop", { timeout: 30_000 }, async (t) => {
  const retiredNote = "The release was removed."
  let gone = false
  const { page, go } = await consolePage(t, (route, url) => {
    if (url.pathname.endsWith("/torrent")) {
      gone = true
      return route.fulfill({ status: 404, json: { error: "Gone" } })
    }
    return route.fulfill({ json: gone ? {
      ...detail, gone_at: "2026-01-01T00:00:00Z", release: { ...release, status: { status: "retired", note: retiredNote } },
    } : detail })
  })
  await go("releases/1")
  const button = page.getByRole("button", { name: "Download torrent", exact: true })
  await pressEnter(page, button)
  await page.getByText(retiredNote, { exact: true }).waitFor()
  assert.equal(await button.isDisabled(), true)
  assert.equal(await button.evaluate((el) => el === document.activeElement), true, "the now-unavailable release download lost focus")

  await page.keyboard.press("Shift+Tab")
  await page.keyboard.press("Tab")
  const firstFact = page.getByRole("button", { name: /^Copy Type:/ })
  assert.equal(await firstFact.evaluate((el) => el === document.activeElement), true, "Tab did not skip the gone release download")
})

test("a gone row download keeps focus without adding a Tab stop", { timeout: 30_000 }, async (t) => {
  let gone = false
  const { page, go } = await consolePage(t, (route, url) => {
    if (url.pathname.endsWith("/torrent")) {
      gone = true
      return route.fulfill({ status: 404, json: { error: "Gone" } })
    }
    const item = gone ? { ...release, status: { status: "retired", note: "Gone" } } : release
    return route.fulfill({ json: { items: [item], total: 1, page_size: 100 } })
  })
  await go("releases")
  const button = page.getByRole("button", { name: `Download torrent for ${release.title}` })
  await pressEnter(page, button)
  const unavailable = button.and(page.getByTitle("The site no longer has this torrent."))
  await unavailable.waitFor()
  assert.equal(await unavailable.isDisabled(), true)
  assert.equal(await unavailable.evaluate((el) => el === document.activeElement), true, "the now-unavailable row lost focus")

  await page.keyboard.press("Shift+Tab")
  const title = page.getByRole("link", { name: release.title, exact: true })
  assert.equal(await title.evaluate((el) => el === document.activeElement), true)
  await page.keyboard.press("Tab")
  assert.equal(await unavailable.evaluate((el) => el === document.activeElement), false, "a gone download became a Tab stop")
})
