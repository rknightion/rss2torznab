import { WarningIcon, WarningOctagonIcon } from "@phosphor-icons/react";
import type * as React from "react";
import { statusWords } from "@/components/ui/status-word";
import { cn } from "@/lib/utils";

/**
 * One fact behind a row's status (FileVault, macOS, agent).
 *
 * System rules (docs/patterns/list-page.md):
 * - A normal value is muted. A failed value carries its shape, semibold ink and
 *   a status-coloured underline; the word is there for screen readers.
 * - Mark every failed fact in a row, not only the worst.
 */
function FactCell({
  status,
  className,
  children,
  ...props
}: React.ComponentProps<"span"> & {
  /** Set only when this fact is what is wrong. */
  status?: "warn" | "fail";
}) {
  if (!status) {
    return (
      <span
        data-slot="fact-cell"
        className={cn("tabular-nums text-ink-muted", className)}
        {...props}
      >
        {children}
      </span>
    );
  }
  const Icon = status === "fail" ? WarningOctagonIcon : WarningIcon;
  return (
    <span
      data-slot="fact-cell"
      data-status={status}
      className={cn(
        "inline-flex items-center gap-1 leading-5 font-semibold tabular-nums text-ink",
        status === "fail"
          ? "shadow-[inset_0_-2px_0_var(--color-status-fail)]"
          : "shadow-[inset_0_-2px_0_var(--color-status-warn)]",
        className,
      )}
      {...props}
    >
      <Icon
        aria-hidden="true"
        data-family="phosphor"
        weight="duotone"
        size={17}
        className={status === "fail" ? "text-fail" : "text-warn"}
      />
      <span className="sr-only">{statusWords[status]} </span>
      {children}
    </span>
  );
}

export { FactCell };
