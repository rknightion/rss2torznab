import { WarningOctagonIcon } from "@phosphor-icons/react";
import type * as React from "react";

import { statusWords } from "@/components/ui/status-word";
import { cn } from "@/lib/utils";

/**
 * Inline magnitude meter for table cells (outdated packages, queue depth).
 *
 * System rules (FOUNDATIONS.md):
 * - The tested track stays visible on hovered and selected rows.
 * - Zero renders as a dim figure with no track at all.
 * - The fill uses the warn colour, escalating to fail at `failAt` with an icon
 *   and spoken failure status.
 */
function Meter({
  value,
  max = 32,
  failAt = 20,
  className,
  ...props
}: React.ComponentProps<"span"> & {
  value: number;
  max?: number;
  failAt?: number;
}) {
  const safeMax = max > 0 ? max : 1;
  const clamped = Math.min(safeMax, Math.max(0, value));
  if (value <= 0) {
    return (
      <span
        role="meter"
        aria-valuemin={0}
        aria-valuemax={safeMax}
        aria-valuenow={0}
        aria-valuetext={`0 of ${safeMax}`}
        data-slot="meter"
        className={cn("tabular-nums text-ink-muted", className)}
        {...props}
      >
        0
      </span>
    );
  }
  const pct = Math.min(100, Math.round((clamped / safeMax) * 100));
  const failed = value >= failAt;
  return (
    <span
      role="meter"
      aria-valuemin={0}
      aria-valuemax={safeMax}
      aria-valuenow={clamped}
      aria-valuetext={
        failed ? `${value} of ${safeMax}, ${statusWords.fail}` : `${value} of ${safeMax}`
      }
      data-slot="meter"
      data-status={failed ? "fail" : "warn"}
      className={cn("inline-flex items-center justify-end gap-2 whitespace-nowrap", className)}
      {...props}
    >
      <span
        aria-hidden="true"
        data-slot="meter-track"
        className="h-1.5 w-14 overflow-hidden rounded-full bg-track ring-1 ring-strong"
      >
        <span
          className={cn("block h-full rounded-full", failed ? "bg-fail" : "bg-warn")}
          style={{ width: `${pct}%` }}
        />
      </span>
      <span
        className={cn(
          "inline-flex items-center gap-1 font-semibold tabular-nums",
          failed ? "text-fail" : "text-warn",
        )}
      >
        {failed && (
          <WarningOctagonIcon
            aria-hidden="true"
            data-family="phosphor"
            weight="duotone"
            size={17}
            className="shrink-0"
          />
        )}
        {failed && <span className="sr-only">{statusWords.fail} </span>}
        {value}
      </span>
    </span>
  );
}

export { Meter };
