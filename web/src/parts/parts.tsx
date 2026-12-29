import * as React from "react"
import { MagnifyingGlassIcon } from "@phosphor-icons/react"

import { HealthBanner } from "@/components/blocks/health-banner"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { clock, count } from "@/lib/format"
import { cn } from "@/lib/utils"

export const MICRO = "font-mono text-2xs font-medium tracking-label text-ink-muted uppercase"

/** Filter row: controls on the left, mono result count and freshness on the right. */
export function FilterRow({ children, summary }: { children?: React.ReactNode; summary?: React.ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-3 border-b border-border bg-surface px-6 py-2">
      {children}
      {summary ? <span className="ml-auto font-mono text-xs text-ink-muted tabular-nums">{summary}</span> : null}
    </div>
  )
}

export function freshness(at: number | undefined, refreshing: boolean): string {
  if (refreshing) return "refreshing…"
  return at ? `checked ${clock(at)}` : ""
}

/** Search box. It reports a value once typing pauses. */
export function SearchField({
  value,
  onSearch,
  label,
  inputRef,
}: {
  value: string
  onSearch: (v: string) => void
  label: string
  inputRef?: React.Ref<HTMLInputElement>
}) {
  const [text, setText] = React.useState(value)
  const latest = React.useRef(onSearch)
  React.useEffect(() => {
    latest.current = onSearch
  })
  React.useEffect(() => setText(value), [value])
  React.useEffect(() => {
    if (text === value) return
    const id = setTimeout(() => latest.current(text), 250)
    return () => clearTimeout(id)
  }, [text, value])
  return (
    <div className="relative w-64">
      <MagnifyingGlassIcon aria-hidden className="absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-ink-faint" />
      <Input
        ref={inputRef}
        type="search"
        aria-label={label}
        maxLength={200}
        className="pl-7 font-mono text-xs"
        placeholder={`${label}…`}
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
    </div>
  )
}

export interface Column {
  label: string
  /** Width class; the one column without a width takes the rest. */
  width?: string
  right?: boolean
  srOnly?: boolean
}

/**
 * A dense table. With `fill` it can scroll within a bounded pane, but keeps space for rows when
 * filters wrap and grows with its rows in an unbounded pane. The vendored container scrolls
 * sideways, which would make it the header's sticky ancestor, so it is told not to clip.
 */
export function DataTable({ columns, fill, minWidth, children }: { columns: Column[]; fill?: boolean; minWidth?: string; children: React.ReactNode }) {
  return (
    <div
      tabIndex={fill ? 0 : undefined}
      role={fill ? "region" : undefined}
      aria-label={fill ? "Results" : undefined}
      className={cn(
        "**:data-[slot=table-container]:overflow-visible",
        // Reserve the same space as the h-8 sticky header when scrolling a control into view.
        fill ? "min-h-32 flex-1 overflow-auto scroll-pt-8 outline-hidden focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-solid focus-visible:outline-ring" : "overflow-x-auto"
      )}
    >
      <Table className={cn("table-fixed", minWidth ?? "min-w-[860px]")}>
        <TableHeader className={cn("bg-surface", fill && "sticky top-0 z-10 shadow-[inset_0_-1px_0_var(--color-border-default)]")}>
          <TableRow className="hover:bg-transparent">
            {columns.map((c, i) => (
              <TableHead key={c.label} className={cn("h-8 text-xs text-ink-muted", i === 0 && "pl-6", i === columns.length - 1 && "pr-6", c.width, c.right && "text-right")}>
                {c.srOnly ? <span className="sr-only">{c.label}</span> : c.label}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>{children}</TableBody>
      </Table>
    </div>
  )
}

/** A table row. With `href` a click anywhere on it follows the link its first cell carries. */
export function Row({ href, children }: { href?: string; children: React.ReactNode }) {
  return (
    <TableRow
      className={cn("h-(--row-table) hover:bg-hover", href && "cursor-pointer")}
      onClick={(e) => {
        if (!href || e.defaultPrevented || (e.target as HTMLElement).closest("a, button")) return
        if (window.getSelection()?.toString()) return
        if (e.metaKey || e.ctrlKey) window.open(href, "_blank")
        else window.location.hash = href
      }}
    >
      {children}
    </TableRow>
  )
}

export function Cell({ className, ...props }: React.ComponentProps<"td">) {
  return <TableCell className={cn("truncate py-1 first:pl-6 last:pr-6", className)} {...props} />
}

/** The identifier cell's link: ink-coloured, underlined on hover and outlined on keyboard focus. */
export function IdLink({ href, children, title }: { href: string; children: React.ReactNode; title?: string }) {
  return (
    <a
      href={href}
      title={title}
      className="block w-fit max-w-full truncate rounded-sm font-mono text-sm font-medium text-ink outline-hidden hover:underline focus-visible:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-solid focus-visible:outline-ring"
    >
      {children}
    </a>
  )
}

export function TimeCell({ children, title }: { children: React.ReactNode; title?: string }) {
  return (
    <Cell className="font-mono text-xs text-ink-muted tabular-nums" title={title}>
      {children}
    </Cell>
  )
}

/** Centred sentence for a region with nothing in it, or that failed to load. */
export function Message({ children, action }: { children: React.ReactNode; action?: React.ReactNode }) {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 py-16 text-center text-ink-muted">
      <p className="max-w-prose">{children}</p>
      {action}
    </div>
  )
}

export function Failed({ error, onRetry }: { error: string; onRetry: () => void }) {
  return (
    <div role="alert" className="flex flex-1">
      <Message
        action={
          <Button variant="outline" onClick={onRetry}>
            Try again
          </Button>
        }
      >
        {error}
      </Message>
    </div>
  )
}

/** In-place alert shown above retained data when a background refresh fails. */
export function StaleAlert({ error, onRetry, className }: { error: string; onRetry: () => void; className?: string }) {
  return (
    <HealthBanner
      role="alert"
      status="warn"
      className={className}
      actions={
        <Button variant="outline" size="sm" onClick={onRetry}>
          Try again
        </Button>
      }
    >
      Refresh failed. Showing stale data. {error}
    </HealthBanner>
  )
}

/** Skeleton rows at the table's row height, held back 200ms so a fast answer never flashes. */
export function Loading({ rows = 8 }: { rows?: number }) {
  const [show, setShow] = React.useState(false)
  React.useEffect(() => {
    const id = setTimeout(() => setShow(true), 200)
    return () => clearTimeout(id)
  }, [])
  if (!show) return null
  return (
    <div role="status" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex h-(--row-table) items-center border-b border-border px-6">
          <Skeleton className="h-3 w-full" />
        </div>
      ))}
    </div>
  )
}

/** Return focus to the view if an update removes the pager altogether. */
function focusMainOnPagerRemoval(nav: HTMLElement | null) {
  if (!nav) return
  return () => {
    if (nav.contains(document.activeElement)) nav.closest("main")?.focus()
  }
}

/** Paging, shown only when there is more than one page. */
export function Pager({
  page,
  pageSize,
  total,
  href,
  loading = false,
}: {
  page: number
  pageSize: number
  total: number
  href: (page: number) => string
  loading?: boolean
}) {
  if (total <= pageSize) return null
  const first = (page - 1) * pageSize + 1
  const last = Math.min(total, page * pageSize)
  const range = first <= total ? `Showing ${count(first)}–${count(last)} of ${count(total)}` : `Past the last of ${count(total)}`
  return (
    <nav ref={focusMainOnPagerRemoval} aria-label="Pages" className="flex items-center gap-3 border-t border-border bg-surface px-6 py-2">
      <span className="font-mono text-xs text-ink-muted tabular-nums">{loading ? "Loading page…" : range}</span>
      <div className="ml-auto flex gap-2">
        <Button variant="outline" size="sm" disabled={loading || page <= 1} focusableWhenDisabled onClick={() => (window.location.hash = href(page - 1))}>
          Previous
        </Button>
        <Button variant="outline" size="sm" disabled={loading || last >= total} focusableWhenDisabled onClick={() => (window.location.hash = href(page + 1))}>
          Next
        </Button>
      </div>
    </nav>
  )
}

/** A titled run of content, separated by rules rather than put in a card. */
export function Section({ title, aside, children }: { title: string; aside?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section className="border-b border-border">
      <div className="flex items-baseline gap-3 border-b border-border bg-surface px-6 py-2">
        <h2 className={MICRO}>{title}</h2>
        {aside ? <div className="ml-auto text-xs text-ink-muted">{aside}</div> : null}
      </div>
      {children}
    </section>
  )
}

/** A plain accent text link. */
export function TextLink(props: React.ComponentProps<"a">) {
  return <a {...props} className="text-primary underline underline-offset-4 outline-hidden focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-solid focus-visible:outline-ring" />
}
