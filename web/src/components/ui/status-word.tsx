import * as React from "react"

import { cn } from "@/lib/utils"

/**
 * Row status: shape + mono word + optional plain-language note.
 *
 * System rules (FOUNDATIONS.md, docs/patterns/list-page.md):
 * - Colour never carries meaning alone — the shape and the word do.
 * - One status per row; roll sub-statuses into the worst state.
 * - A non-OK status should say why in a note ("FileVault off").
 *
 * The vocabulary is closed and the glyphs are systematic, not decorative.
 * Filled shapes carry a verdict; the hollow twin of a filled shape carries
 * none. `running` is the only glyph implying motion.
 *
 *   ■ OK       ● FAIL      ◆ WARN      ▶ RUNNING
 *   □ RETIRED  ○ INFO      ◇ QUEUED
 *
 * Adding a status means adding it here, in both semantic token files, as a
 * `--color-<status>` utility alias in src/theme.css, and in the status rows of
 * tools/contrast_check.py. Without the alias the word renders uncoloured; with
 * no contrast row it ships unchecked.
 */
const SHAPES = {
  ok: "■",
  warn: "◆",
  fail: "●",
  running: "▶",
  queued: "◇",
  retired: "□",
  info: "○",
} as const

const WORDS = {
  ok: "OK",
  warn: "WARN",
  fail: "FAIL",
  running: "RUNNING",
  queued: "QUEUED",
  retired: "RETIRED",
  info: "INFO",
} as const

const TONES = {
  ok: "text-ok",
  warn: "text-warn",
  fail: "text-fail",
  running: "text-running",
  queued: "text-queued",
  retired: "text-retired",
  info: "text-info",
} as const

type Status = keyof typeof SHAPES

function StatusWord({
  status,
  note,
  layout = "inline",
  className,
  ...props
}: React.ComponentProps<"span"> & {
  status: Status
  note?: string
  /** Keep status cells compact, or put their plain-language note on a second line. */
  layout?: "inline" | "stacked"
}) {
  return (
    <span
      data-slot="status-word"
      data-layout={layout}
      className={cn(layout === "stacked" ? "inline-flex flex-col gap-0.5" : "inline-flex items-baseline gap-2", className)}
      {...props}
    >
      <span className={cn("font-mono text-[11.5px] font-semibold tracking-[0.04em]", TONES[status])}>
        {SHAPES[status]} {WORDS[status]}
      </span>
      {note ? <span className={cn("text-ink-muted", layout === "stacked" ? "text-2xs leading-[1.2]" : "text-xs")}>{note}</span> : null}
    </span>
  )
}

export { StatusWord }
export type { Status as StatusWordStatus }
