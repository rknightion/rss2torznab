import * as React from "react";

import { cn } from "@/lib/utils";

// useLayoutEffect warns during server rendering; the overflow check only
// matters in a browser, so fall back to useEffect where there is no DOM.
const useIsomorphicLayoutEffect =
  typeof window === "undefined" ? React.useEffect : React.useLayoutEffect;

function useHorizontalScroll(ref: React.RefObject<HTMLDivElement | null>) {
  const [state, setState] = React.useState({
    overflowing: false,
    left: false,
    right: false,
    scrollbar: 0,
  });
  useIsomorphicLayoutEffect(() => {
    const el = ref.current;
    const table = el?.firstElementChild;
    if (!el || !table) return;
    let frame: number | null = null;
    const measure = () => {
      const max = el.scrollWidth - el.clientWidth;
      const scrolling = el.scrollLeft;
      const fromLeft = getComputedStyle(el).direction === "rtl" ? max + scrolling : scrolling;
      const next = {
        overflowing: max > 0,
        // scrollLeft can be fractional, unlike scrollWidth and clientWidth.
        left: max > 0 && fromLeft >= 1,
        right: max > 0 && max - fromLeft >= 1,
        scrollbar: el.offsetHeight - el.clientHeight,
      };
      setState((prev) =>
        prev.overflowing === next.overflowing &&
        prev.left === next.left &&
        prev.right === next.right &&
        prev.scrollbar === next.scrollbar
          ? prev
          : next,
      );
    };
    const schedule = () => {
      if (frame !== null) return;
      frame = requestAnimationFrame(() => {
        frame = null;
        measure();
      });
    };
    measure();
    el.addEventListener("scroll", schedule, { passive: true });
    const resize = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(schedule);
    resize?.observe(el);
    resize?.observe(table);
    // Content can overflow a fixed-width table without resizing its box.
    const content = new MutationObserver(schedule);
    content.observe(table, {
      attributes: true,
      childList: true,
      characterData: true,
      subtree: true,
    });
    return () => {
      if (frame !== null) cancelAnimationFrame(frame);
      el.removeEventListener("scroll", schedule);
      resize?.disconnect();
      content.disconnect();
    };
  }, [ref]);
  return state;
}

function Table({ className, ...props }: React.ComponentProps<"table">) {
  const containerRef = React.useRef<HTMLDivElement>(null);
  const { overflowing, left, right, scrollbar } = useHorizontalScroll(containerRef);
  return (
    // Keep the cues fixed to the scrollport, above the rows but clear of the scrollbar.
    <div
      className={cn(
        "relative w-full",
        left &&
          "before:pointer-events-none before:absolute before:top-0 before:bottom-(--table-scrollbar) before:left-0 before:z-[1] before:w-2 before:bg-[linear-gradient(to_right,color-mix(in_srgb,var(--color-fg-default)_16%,transparent),transparent)]",
        right &&
          "after:pointer-events-none after:absolute after:top-0 after:right-0 after:bottom-(--table-scrollbar) after:z-[1] after:w-2 after:bg-[linear-gradient(to_left,color-mix(in_srgb,var(--color-fg-default)_16%,transparent),transparent)]",
      )}
      style={{ "--table-scrollbar": `${scrollbar}px` } as React.CSSProperties}
    >
      <div
        ref={containerRef}
        data-slot="table-container"
        data-overflowing={overflowing ? "" : undefined}
        // Keep scrollable regions keyboard-reachable (axe scrollable-region-focusable).
        tabIndex={overflowing ? 0 : undefined}
        className="@container relative w-full overflow-x-auto focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-solid focus-visible:outline-ring"
      >
        <table
          data-slot="table"
          className={cn("w-full caption-bottom text-base tabular-nums text-ink", className)}
          {...props}
        />
      </div>
    </div>
  );
}

function TableHeader({ className, ...props }: React.ComponentProps<"thead">) {
  return (
    <thead
      data-slot="table-header"
      className={cn("[&_tr]:h-8 [&_tr]:border-b [&_tr]:border-border", className)}
      {...props}
    />
  );
}

function TableBody({ className, ...props }: React.ComponentProps<"tbody">) {
  return (
    <tbody
      data-slot="table-body"
      className={cn("[&_tr:last-child]:border-0", className)}
      {...props}
    />
  );
}

function TableFooter({ className, ...props }: React.ComponentProps<"tfoot">) {
  return (
    <tfoot
      data-slot="table-footer"
      className={cn(
        "border-t border-border bg-hover font-semibold [&>tr]:last:border-b-0",
        className,
      )}
      {...props}
    />
  );
}

function TableRow({ className, ...props }: React.ComponentProps<"tr">) {
  return (
    <tr
      data-slot="table-row"
      className={cn(
        "h-(--row-table) @max-lg:h-(--row-narrow) border-b border-border hover:bg-hover focus-within:bg-hover has-aria-expanded:bg-hover data-[state=selected]:bg-selected aria-selected:bg-selected",
        className,
      )}
      {...props}
    />
  );
}

function TableHead({ className, ...props }: React.ComponentProps<"th">) {
  return (
    <th
      data-slot="table-head"
      className={cn(
        "h-8 bg-hover px-3 text-left align-middle text-sm font-semibold whitespace-nowrap text-ink-soft first:rounded-l-md last:rounded-r-md [&:has([role=checkbox])]:pr-0",
        className,
      )}
      {...props}
    />
  );
}

function TableCell({
  className,
  colSpan,
  "data-wrap": wrap,
  ...props
}: React.ComponentProps<"td"> & {
  /** Opt in to wrapping prose in a single-column cell. */
  "data-wrap"?: boolean | "";
}) {
  const shouldWrap = (colSpan ?? 1) > 1 || wrap === true || wrap === "";
  return (
    <td
      data-slot="table-cell"
      colSpan={colSpan}
      data-wrap={wrap}
      className={cn(
        "px-3 py-1 align-middle [&:has([role=checkbox])]:pr-0",
        shouldWrap ? "break-normal wrap-normal whitespace-normal" : "whitespace-nowrap",
        className,
      )}
      {...props}
    />
  );
}

function TableCaption({ className, ...props }: React.ComponentProps<"caption">) {
  return (
    <caption
      data-slot="table-caption"
      className={cn("mt-4 text-sm text-muted-foreground", className)}
      {...props}
    />
  );
}

export { Table, TableBody, TableCaption, TableCell, TableFooter, TableHead, TableHeader, TableRow };
