import * as React from "react"
import { MagnifyingGlassIcon } from "@phosphor-icons/react"

import { cn } from "@/lib/utils"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Meter } from "@/components/ui/meter"
import { StatusWord, type StatusWordStatus } from "@/components/ui/status-word"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"

// The workhorse operator screen (docs/patterns/list-page.md): stat strip,
// filter row, dense table with meters and one status word per row. Copy into
// the app, replace ListRow and the demo data with the real collection, and
// keep the anatomy: worst-first order, sticky header, no per-row actions. Rows render in
// the order given; ordering is the caller's, so this block never re-sorts them.

export interface StatCell {
  label: string
  value: string
  note?: string
  href?: string
}

export function StatStrip({
  stats,
  className,
  ...props
}: React.ComponentProps<"div"> & { stats: StatCell[] }) {
  return (
    <div
      data-slot="stat-strip"
      className={cn("flex divide-x divide-border border-b border-border bg-surface", className)}
      {...props}
    >
      {stats.map((stat) => (
        <a
          key={stat.label}
          href={stat.href}
          className="flex-1 px-6 py-3 hover:bg-hover"
        >
          <div className="font-mono text-2xs font-medium tracking-label text-ink-muted uppercase">
            {stat.label}
          </div>
          <div className="text-2xl font-semibold tabular-nums">{stat.value}</div>
          {stat.note ? (
            <div className="font-mono text-xs text-ink-muted">{stat.note}</div>
          ) : null}
        </a>
      ))}
    </div>
  )
}

export interface ListRow {
  id: string
  /** Mono identifier, e.g. a hostname. */
  identifier: string
  online: boolean
  /** Human column with inline secondary detail. */
  owner: string
  ownerDetail?: string
  /** Magnitude with an inline meter. */
  outdated: number
  outdatedMax: number
  /** Relative time, mono. */
  lastSeen: string
  /** Closed vocabulary, owned by StatusWord — not restated here. */
  status: StatusWordStatus
  /** Plain-language note beside a non-OK status ("FileVault off"). */
  statusNote?: string
}

export interface ListPageProps extends React.ComponentProps<"div"> {
  stats: StatCell[]
  rows: ListRow[]
  searchPlaceholder?: string
  /** Segmented state filter labels, 4–5 maximum, first is "All". */
  segments?: string[]
  /** Mono result count + freshness, e.g. "148 devices · polled 41s ago". */
  resultSummary?: string
  selected?: Set<string>
  onSelectedChange?: (selected: Set<string>) => void
}

export function ListPage({
  stats,
  rows,
  searchPlaceholder = "Search hostnames…  /",
  segments = ["All", "Issues"],
  resultSummary,
  selected,
  onSelectedChange,
  className,
  ...props
}: ListPageProps) {
  const [internalSelected, setInternalSelected] = React.useState<Set<string>>(new Set())
  const isControlled = selected !== undefined
  const selection = isControlled ? selected : internalSelected
  const setSelection = (next: Set<string>) => {
    if (!isControlled) setInternalSelected(next)
    onSelectedChange?.(next)
  }

  const toggle = (id: string, checked: boolean) => {
    const next = new Set(selection)
    if (checked) next.add(id)
    else next.delete(id)
    setSelection(next)
  }
  const allChecked = rows.length > 0 && rows.every((row) => selection.has(row.id))

  return (
    <div data-slot="list-page" className={cn("flex h-full flex-col", className)} {...props}>
      <StatStrip stats={stats} />

      <div className="flex items-center gap-3 border-b border-border bg-surface px-6 py-2">
        <div className="relative w-64">
          <MagnifyingGlassIcon className="absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-ink-faint" />
          <Input className="pl-7 font-mono text-xs" placeholder={searchPlaceholder} />
        </div>
        <Tabs defaultValue={segments[0]}>
          <TabsList>
            {segments.map((segment) => (
              <TabsTrigger key={segment} value={segment}>
                {segment}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
        {resultSummary ? (
          <span className="ml-auto font-mono text-xs text-ink-muted">{resultSummary}</span>
        ) : null}
      </div>

      {/* The table scrolls; header sticks; the page never scrolls sideways. */}
      <div className="min-h-0 flex-1 overflow-y-auto">
        <Table>
          <TableHeader className="sticky top-0 z-10 bg-surface">
            <TableRow>
              <TableHead className="w-10">
                <Checkbox
                  aria-label="Select all rows"
                  checked={allChecked}
                  onCheckedChange={(checked) =>
                    setSelection(checked ? new Set(rows.map((row) => row.id)) : new Set())
                  }
                />
              </TableHead>
              <TableHead>Device</TableHead>
              <TableHead>Owner</TableHead>
              <TableHead className="text-right">Outdated</TableHead>
              <TableHead>Last seen</TableHead>
              <TableHead>Status</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((row) => (
              <TableRow
                key={row.id}
                data-state={selection.has(row.id) ? "selected" : undefined}
                className={cn(
                  "h-(--row-table)",
                  selection.has(row.id) && "shadow-[inset_2px_0_0_var(--color-bg-accent)]"
                )}
              >
                <TableCell>
                  <Checkbox
                    aria-label={`Select ${row.identifier}`}
                    checked={selection.has(row.id)}
                    onCheckedChange={(checked) => toggle(row.id, checked === true)}
                  />
                </TableCell>
                <TableCell className="font-mono text-sm font-medium">
                  <span
                    aria-hidden
                    className={cn(
                      "mr-2 inline-block size-1.5 rounded-full align-middle",
                      row.online ? "bg-ok" : "bg-strong"
                    )}
                  />
                  {row.identifier}
                </TableCell>
                <TableCell>
                  {row.owner}
                  {row.ownerDetail ? (
                    <span className="ml-1.5 text-ink-faint">{row.ownerDetail}</span>
                  ) : null}
                </TableCell>
                <TableCell className="text-right">
                  {/* Meter renders its own count (and the dim 0 at zero). */}
                  <Meter
                    className="w-20 align-middle"
                    value={row.outdated}
                    max={row.outdatedMax}
                    failAt={Math.ceil(row.outdatedMax * 0.6)}
                  />
                </TableCell>
                <TableCell className="font-mono text-xs text-ink-muted">{row.lastSeen}</TableCell>
                <TableCell>
                  <StatusWord status={row.status} note={row.statusNote} />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </div>
  )
}
