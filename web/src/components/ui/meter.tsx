import * as React from "react"

import { cn } from "@/lib/utils"

/**
 * Inline magnitude meter for table cells (outdated packages, queue depth).
 *
 * System rules (FOUNDATIONS.md):
 * - The track derives from ink via color-mix so it survives hover/selected
 *   row backgrounds. Never a fixed grey.
 * - Zero renders as a dim figure with no track at all.
 * - The fill uses the warn colour, escalating to fail at `failAt`.
 */
function Meter({
  value,
  max = 32,
  failAt = 20,
  className,
  ...props
}: React.ComponentProps<"span"> & {
  value: number
  max?: number
  failAt?: number
}) {
  if (value <= 0) {
    return (
      <span data-slot="meter" className={cn("tabular-nums text-ink-muted", className)} {...props}>
        0
      </span>
    )
  }
  const pct = Math.min(100, Math.round((value / max) * 100))
  const failed = value >= failAt
  return (
    <span
      data-slot="meter"
      className={cn("inline-flex items-center justify-end gap-2", className)}
      {...props}
    >
      <span
        aria-hidden="true"
        className="h-1 w-13 overflow-hidden rounded-full bg-[color-mix(in_oklab,var(--color-fg-default)_14%,var(--color-bg-surface))]"
      >
        <span
          className={cn("block h-full", failed ? "bg-fail" : "bg-warn")}
          style={{ width: `${pct}%` }}
        />
      </span>
      <span className={cn("font-semibold tabular-nums", failed ? "text-fail" : "text-warn")}>
        {value}
      </span>
    </span>
  )
}

export { Meter }
