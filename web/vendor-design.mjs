// Copies the design system's published files into this app, or checks that nobody edited the copies.
//
//   node vendor-design.mjs <design-system checkout>   copy, and rewrite design-system.lock.json
//   node vendor-design.mjs --check                    compare the copies with the lock
//
// Components come from the built registry items (packages/ui/public/r), the same files
// "npx shadcn add" installs, so their dependencies are followed the same way.
import { execFileSync } from "node:child_process"
import { createHash } from "node:crypto"
import { mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const web = dirname(fileURLToPath(import.meta.url))
const root = dirname(web)
const lockPath = join(web, "design-system.lock.json")

// What the app uses. Add a name here to vendor another component.
const ITEMS = [
  "theme", "app-shell", "detail-page", "fact-strip", "health-banner", "list-page",
  "button", "input", "label", "native-select", "skeleton", "status-word", "table", "tabs",
]

// Files outside the registry: fonts with their licences, the mark, and the rules agents read.
const EXTRAS = {
  "claude-design-seed/fonts.css": "web/src/fonts.css",
  "claude-design-seed/fonts/OFL-hanken-grotesk.txt": "web/src/fonts/OFL-hanken-grotesk.txt",
  "claude-design-seed/fonts/OFL-jetbrains-mono.txt": "web/src/fonts/OFL-jetbrains-mono.txt",
  "claude-design-seed/fonts/hanken-grotesk-latin.woff2": "web/src/fonts/hanken-grotesk-latin.woff2",
  "claude-design-seed/fonts/hanken-grotesk-latin-ext.woff2": "web/src/fonts/hanken-grotesk-latin-ext.woff2",
  "claude-design-seed/fonts/jetbrains-mono-latin.woff2": "web/src/fonts/jetbrains-mono-latin.woff2",
  "claude-design-seed/fonts/jetbrains-mono-latin-ext.woff2": "web/src/fonts/jetbrains-mono-latin-ext.woff2",
  "brand/m7kni/mark-small.svg": "web/src/assets/mark.svg",
  "DESIGN.md": "DESIGN.md",
  ".claude/skills/design-system/SKILL.md": ".claude/skills/design-system/SKILL.md",
}

const sha = (b) => createHash("sha256").update(b).digest("hex")

function check() {
  const lock = JSON.parse(readFileSync(lockPath, "utf8"))
  const bad = Object.entries(lock.files).filter(([path, want]) => {
    try {
      return sha(readFileSync(join(root, path))) !== want
    } catch {
      return true
    }
  })
  for (const [path] of bad) console.error(`design-system: ${path} differs from the vendored copy`)
  if (bad.length) process.exit(1)
  console.log(`design-system: ${Object.keys(lock.files).length} vendored files match ${lock.commit.slice(0, 12)}`)
}

function vendor(source) {
  const files = new Map()
  const seen = new Set()
  const visit = (name) => {
    if (seen.has(name)) return
    seen.add(name)
    const item = JSON.parse(readFileSync(join(source, "packages/ui/public/r", `${name}.json`), "utf8"))
    for (const f of item.files ?? []) files.set(join("web", f.target ?? f.path), Buffer.from(f.content))
    for (const dep of item.registryDependencies ?? []) visit(dep.split("/").pop().replace(/\.json$/, ""))
  }
  ITEMS.forEach(visit)
  for (const [from, to] of Object.entries(EXTRAS)) files.set(to, readFileSync(join(source, from)))

  const lock = { commit: execFileSync("git", ["-C", source, "rev-parse", "HEAD"], { encoding: "utf8" }).trim(), files: {} }
  for (const [path, body] of [...files].sort(([a], [b]) => (a < b ? -1 : 1))) {
    mkdirSync(dirname(join(root, path)), { recursive: true })
    writeFileSync(join(root, path), body)
    lock.files[path] = sha(body)
  }
  writeFileSync(lockPath, JSON.stringify(lock, null, 2) + "\n")
  console.log(`design-system: vendored ${files.size} files from ${lock.commit.slice(0, 12)}`)
}

const arg = process.argv[2]
if (arg === "--check") check()
else if (arg) vendor(arg)
else {
  console.error("usage: node vendor-design.mjs <design-system checkout> | --check")
  process.exit(2)
}
