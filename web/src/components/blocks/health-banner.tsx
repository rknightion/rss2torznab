import * as React from "react"

import { StatusWord, type StatusWordStatus } from "@/components/ui/status-word"
import { cn } from "@/lib/utils"

const STATUS_RULE = {
  ok: "border-l-ok",
  warn: "border-l-warn",
  fail: "border-l-fail",
  running: "border-l-running",
  queued: "border-l-queued",
  retired: "border-l-retired",
  info: "border-l-info",
} as const

/** Untinted AppShell-subheader health surface; behaviour belongs to the action slot. */
function HealthBanner({
  status,
  actions,
  className,
  children,
  ...props
}: React.ComponentProps<"section"> & {
  status: StatusWordStatus
  actions?: React.ReactNode
}) {
  return (
    <section
      data-slot="health-banner"
      className={cn("flex min-w-0 items-center gap-3 border-b border-l-2 border-border bg-surface px-4 py-2", STATUS_RULE[status], className)}
      {...props}
    >
      <StatusWord status={status} />
      <div className="min-w-0 text-sm text-ink-soft">{children}</div>
      {actions ? <div className="ml-auto flex shrink-0 items-center gap-2">{actions}</div> : null}
    </section>
  )
}

export { HealthBanner }
