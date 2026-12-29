import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { dirname, join } from "node:path"
import { test } from "node:test"

function write(path: string, body: string) {
  mkdirSync(dirname(path), { recursive: true })
  writeFileSync(path, body)
}

test("design sync prunes files dropped from the previous lock", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "vendor-design-"))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const source = join(dir, "source")
  const registry = join(source, "packages/ui/public/r")
  for (const name of [
    "theme", "app-shell", "detail-page", "fact-strip", "health-banner", "list-page",
    "button", "input", "label", "native-select", "skeleton", "status-word", "table", "tabs",
  ]) {
    write(join(registry, `${name}.json`), "{}")
  }
  for (const path of [
    "packages/ui/src/fonts.css", "packages/ui/src/fonts/space-grotesk-LICENCE.txt",
    "packages/ui/src/fonts/space-grotesk-latin-ext.woff2", "packages/ui/src/fonts/space-grotesk-latin.woff2",
    "packages/ui/src/fonts/space-grotesk-vietnamese.woff2", "brand/m7kni/mark-small.svg",
    "DESIGN.md", ".claude/skills/design-system/SKILL.md",
  ]) {
    write(join(source, path), "fixture")
  }
  execFileSync("git", ["init", "-q", "--template=", source])
  execFileSync("git", ["-C", source, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
    "-c", "commit.gpgSign=false", "commit", "--allow-empty", "-qm", "fixture"])

  const web = join(dir, "app/web")
  mkdirSync(web, { recursive: true })
  const script = join(web, "vendor-design.mjs")
  copyFileSync(new URL("../../vendor-design.mjs", import.meta.url), script)
  const sync = (arg: string) => execFileSync(process.execPath, [script, arg])
  const theme = join(registry, "theme.json")
  write(theme, JSON.stringify({ files: [{ path: "src/obsolete.css", content: "obsolete" }] }))
  sync(source)
  const obsolete = join(web, "src/obsolete.css")
  assert.equal(readFileSync(obsolete, "utf8"), "obsolete")

  const local = join(web, "src/local.css")
  write(local, "local")
  write(theme, "{}")
  sync(source)
  assert.equal(existsSync(obsolete), false, "obsolete vendored file was not pruned")
  assert.equal(readFileSync(local, "utf8"), "local")
  assert.equal(readFileSync(join(web, "src/fonts.css"), "utf8"), "fixture")
  sync("--check")
})
