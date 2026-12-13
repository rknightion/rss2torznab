import type * as React from "react";

import { StatusWord, type StatusWordStatus } from "@/components/ui/status-word";
import { cn } from "@/lib/utils";

const STATUS_RULE = {
  ok: "border-l-ok",
  warn: "border-l-warn",
  fail: "border-l-fail",
  running: "border-l-running",
  queued: "border-l-queued",
  retired: "border-l-retired",
  info: "border-l-info",
} as const;

/** Show the issue and offer recovery beside it. */
function HealthBanner({
  status,
  actions,
  className,
  children,
  ...props
}: React.ComponentProps<"section"> & {
  status: StatusWordStatus;
  actions?: React.ReactNode;
}) {
  return (
    <section
      data-slot="health-banner"
      className={cn(
        "flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border-l-4 bg-hover px-4 py-2",
        STATUS_RULE[status],
        className,
      )}
      {...props}
    >
      <StatusWord status={status} />
      <div className="min-w-0 text-md font-medium text-ink wrap-anywhere">{children}</div>
      {actions ? <div className="ml-auto flex flex-wrap items-center gap-2">{actions}</div> : null}
    </section>
  );
}

export { HealthBanner };
