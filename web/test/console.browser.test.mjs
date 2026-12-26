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
    if (url.pathname === "/ui/api/status") return route.fulfill({ json: { totals: {}, catalogue: {}, feeds: [], alerts: [] } })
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
  const { page, go } = await consolePage(t, (route) => route.fulfill({ json: { release, forms: [] } }))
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
