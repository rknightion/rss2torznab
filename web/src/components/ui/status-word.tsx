import {
  ArchiveIcon,
  CheckCircleIcon,
  ClockIcon,
  HourglassSimpleIcon,
  MinusCircleIcon,
  PlayCircleIcon,
  WarningIcon,
  WarningOctagonIcon,
} from "@phosphor-icons/react";
import type * as React from "react";
import { cn } from "@/lib/utils";

type Status = "ok" | "warn" | "fail" | "running" | "queued" | "retired" | "info";

/** @deprecated Plain-text fallback for legacy exports. Render StatusWord in interfaces. */
const SHAPES: Record<Status, string> = {
  ok: "■",
  warn: "◆",
  fail: "●",
  running: "▶",
  queued: "◇",
  retired: "□",
  info: "○",
};

const WORDS: Record<Status, string> = {
  ok: "Success",
  warn: "Warning",
  fail: "Failure",
  running: "Running",
  queued: "Queued",
  retired: "Retired",
  info: "Information",
};

const icons = {
  ok: CheckCircleIcon,
  warn: WarningIcon,
  fail: WarningOctagonIcon,
  running: PlayCircleIcon,
  queued: HourglassSimpleIcon,
  retired: ArchiveIcon,
  info: MinusCircleIcon,
};

const tones = {
  ok: "bg-ok-soft text-ok",
  warn: "bg-warn-soft text-warn",
  fail: "bg-fail-soft text-fail",
  running: "bg-running-soft text-running",
  queued: "bg-queued-soft text-queued",
  retired: "bg-(color:--nav-retired-backing) text-retired",
  info: "bg-(color:--nav-info-backing) text-info",
};

/**
 * Give the reader a symbol, a visible verdict and an optional reason.
 * A warning about age can sit next to the last known verdict.
 */
function StatusWord({
  status,
  label = WORDS[status],
  warning = "setup",
  note,
  layout = "inline",
  quiet = false,
  className,
  ...props
}: React.ComponentProps<"span"> & {
  status: Status;
  /** Product wording such as "Compliant" or "Needs setup". */
  label?: string;
  /** Show a clock for an age warning. Other warnings use a triangle. */
  warning?: "age" | "setup";
  note?: string;
  layout?: "inline" | "stacked";
  /** Soften success in a list where most rows need no action. */
  quiet?: boolean;
}) {
  const Icon = status === "warn" && warning === "age" ? ClockIcon : icons[status];
  const subdued = quiet && status === "ok";
  return (
    <span
      data-slot="status-word"
      data-status={status}
      data-layout={layout}
      className={cn(
        "align-middle",
        layout === "stacked"
          ? "inline-flex flex-col items-start gap-1"
          : "inline-flex items-center gap-2",
        className,
      )}
      {...props}
    >
      <span
        className={cn(
          "inline-flex items-center gap-1.5 rounded-sm px-2 py-1 text-sm leading-[18px] font-semibold",
          subdued ? "text-ink-muted" : tones[status],
          !subdued &&
            status !== "info" &&
            status !== "retired" &&
            "ring-1 ring-current/12 ring-inset",
        )}
      >
        <Icon
          aria-hidden="true"
          data-family="phosphor"
          weight="duotone"
          size={17}
          className="shrink-0"
        />
        {label}
      </span>
      {note ? <span className="text-sm text-ink-muted">{note}</span> : null}
    </span>
  );
}

export type { Status as StatusWordStatus };
export { SHAPES as statusShapes, StatusWord, WORDS as statusWords };
