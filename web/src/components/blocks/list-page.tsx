"use client";

import { ArrowRightIcon, MagnifyingGlassIcon } from "@phosphor-icons/react";
import * as React from "react";
import { Checkbox } from "@/components/ui/checkbox";
import { FactCell } from "@/components/ui/fact-cell";
import { Input } from "@/components/ui/input";
import { Meter } from "@/components/ui/meter";
import { StatusWord, type StatusWordStatus } from "@/components/ui/status-word";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { cn } from "@/lib/utils";

export interface StatCell {
  label: string;
  value: string;
  note?: string;
  href?: string;
}

/** A shared cause and its scope. The caller owns the underlying query. */
export interface CauseCell {
  status: StatusWordStatus;
  cause: string;
  summary: string;
  pressed?: boolean;
  onPressedChange?: (pressed: boolean) => void;
  href?: string;
}

const CELL = "min-w-0 flex-[1_1_15rem] px-4 py-3 text-left bg-canvas text-ink wrap-anywhere";
const CELL_ACTION =
  "hover:bg-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring";

function CauseStat({ status, cause, summary, pressed, onPressedChange, href }: CauseCell) {
  const body = (
    <>
      <span className="flex flex-wrap items-center gap-2">
        <StatusWord status={status} />
        <span className="text-lg font-semibold">{cause}</span>
      </span>
      <span className="mt-1 block text-md text-ink-soft">{summary}</span>
    </>
  );
  if (href)
    return (
      <a href={href} className={cn(CELL, CELL_ACTION)}>
        {body}
      </a>
    );
  if (!onPressedChange) return <div className={CELL}>{body}</div>;
  return (
    <button
      type="button"
      aria-pressed={pressed ?? false}
      onClick={() => onPressedChange(!pressed)}
      className={cn(
        CELL,
        CELL_ACTION,
        "aria-pressed:bg-selected aria-pressed:shadow-[inset_0_-2px_0_var(--color-bg-accent)]",
      )}
    >
      {body}
    </button>
  );
}

function FigureStat({ label, value, note, href }: StatCell) {
  const body = (
    <>
      <div className="text-sm font-medium text-ink-muted">{label}</div>
      <div className="text-2xl font-semibold tabular-nums">{value}</div>
      {note ? <div className="text-sm text-ink-muted">{note}</div> : null}
    </>
  );
  return href ? (
    <a href={href} className={cn(CELL, CELL_ACTION)}>
      {body}
    </a>
  ) : (
    <div className={CELL}>{body}</div>
  );
}

/** Use short causes above a work list or counts above a report. */
export function StatStrip({
  stats,
  className,
  ...props
}: React.ComponentProps<"div"> & { stats: (StatCell | CauseCell)[] }) {
  return (
    <div
      data-slot="stat-strip"
      className={cn("flex flex-wrap gap-px border-b border-border bg-border", className)}
      {...props}
    >
      {stats.map((stat) =>
        "cause" in stat ? (
          <CauseStat key={stat.cause} {...stat} />
        ) : (
          <FigureStat key={stat.label} {...stat} />
        ),
      )}
    </div>
  );
}

export interface FactColumn {
  key: string;
  label: string;
  align?: "left" | "right";
}

export interface ListFact {
  value: string;
  /** Set only when this fact is what is wrong. */
  status?: "warn" | "fail";
}

/** What the chosen action will do to each selected row, before it runs. */
export interface ListPlan {
  heading: string;
  lines: Record<string, { text: string; applies: boolean }>;
}

const QUIET: readonly StatusWordStatus[] = ["ok", "info", "retired"];

export interface ListRow {
  id: string;
  identifier: string;
  /** Supply a real destination to make the name a link into the record. */
  href?: string;
  icon?: React.ReactNode;
  online: boolean;
  owner: string;
  ownerDetail?: string;
  outdated?: number;
  outdatedMax?: number;
  lastSeen?: string;
  facts?: Record<string, ListFact>;
  status: StatusWordStatus;
  statusLabel?: string;
  warning?: "age" | "setup";
  statusNote?: string;
}

/** Keep this in the route when a record should return to the same working set. */
export interface ListFilter {
  query: string;
  segment: string;
}

export interface ListPageProps extends React.ComponentProps<"div"> {
  stats: (StatCell | CauseCell)[];
  /** Rows remain in caller order. */
  rows: ListRow[];
  identifierLabel?: string;
  ownerLabel?: string;
  /** Facts behind the status, replacing the Outdated and Last seen columns. */
  factColumns?: FactColumn[];
  quietRows?: boolean;
  plan?: ListPlan;
  searchPlaceholder?: string;
  /** The first segment always contains the entire set. */
  segments?: string[];
  /** Define the product's subsets. By default Issues means warnings and failures. */
  matchesSegment?: (row: ListRow, segment: string) => boolean;
  filter?: ListFilter;
  onFilterChange?: (filter: ListFilter) => void;
  /** Supply the first-load, recovery or empty state when there are no rows. */
  empty?: React.ReactNode;
  resultSummary?: string;
  /** Selection spans filters. A bulk action should name every affected item. */
  selected?: Set<string>;
  onSelectedChange?: (selected: Set<string>) => void;
}

function PlanCell({ line }: { line?: ListPlan["lines"][string] }) {
  return (
    <TableCell
      data-slot="plan-cell"
      data-applies={line?.applies ? "" : undefined}
      className={cn("border-l border-strong", line && "bg-accent-soft")}
    >
      {line ? (
        <span className={line.applies ? "font-semibold text-ink" : "text-ink-muted"}>
          {line.applies && (
            <ArrowRightIcon weight="bold" aria-hidden className="mr-2 inline-block text-primary" />
          )}
          {line.text}
        </span>
      ) : null}
    </TableCell>
  );
}

function matchesDefaultSegment(row: ListRow, segment: string) {
  if (segment === "Issues") return row.status === "warn" || row.status === "fail";
  if (segment === "Outdated") return (row.outdated ?? 0) > 0;
  return [row.status, row.statusLabel].some(
    (value) => value?.toLowerCase() === segment.toLowerCase(),
  );
}

export function ListPage({
  stats,
  rows,
  identifierLabel = "Device",
  ownerLabel = "Owner",
  factColumns,
  quietRows = false,
  plan,
  searchPlaceholder = "Search this list",
  segments = ["All", "Issues"],
  matchesSegment = matchesDefaultSegment,
  filter,
  onFilterChange,
  empty,
  resultSummary,
  selected,
  onSelectedChange,
  className,
  ...props
}: ListPageProps) {
  const [internalSelected, setInternalSelected] = React.useState<Set<string>>(new Set());
  const selection = selected ?? internalSelected;
  const toggle = (targets: ListRow[], checked: boolean) => {
    const next = new Set(selection);
    for (const row of targets) {
      if (checked) next.add(row.id);
      else next.delete(row.id);
    }
    if (!selected) setInternalSelected(next);
    onSelectedChange?.(next);
  };
  const first = segments[0] ?? "";
  const [internalFilter, setInternalFilter] = React.useState<ListFilter>({
    query: "",
    segment: first,
  });
  const { query, segment } = filter ?? internalFilter;
  const active = segments.includes(segment) ? segment : first;
  const update = (next: ListFilter) => {
    if (!filter) setInternalFilter(next);
    onFilterChange?.(next);
  };
  const search = React.useRef<HTMLInputElement>(null);
  const term = query.trim().toLowerCase();
  const visible = rows.filter((row) => {
    if (active !== first && !matchesSegment(row, active)) return false;
    return (
      !term ||
      [
        row.identifier,
        row.owner,
        row.ownerDetail,
        row.statusLabel,
        row.statusNote,
        ...Object.values(row.facts ?? {}).map((fact) => fact.value),
      ].some((field) => field?.toLowerCase().includes(term))
    );
  });
  const allChecked = visible.length > 0 && visible.every((row) => selection.has(row.id));
  const someChecked = !allChecked && visible.some((row) => selection.has(row.id));

  return (
    <div
      data-slot="list-page"
      className={cn(
        "@container/list flex h-full flex-col gap-3 overflow-y-auto text-ink",
        className,
      )}
      {...props}
    >
      {stats.length > 0 && <StatStrip stats={stats} />}
      <Tabs
        value={active}
        onValueChange={(value) => {
          if (typeof value === "string") update({ segment: value, query });
        }}
        className="flex-1"
      >
        <div className="flex flex-wrap items-center gap-2">
          {segments.length > 0 && (
            <TabsList
              aria-label="Filter rows"
              className="grid w-full grid-cols-2 @lg/list:flex @lg/list:w-fit"
            >
              {segments.map((name) => (
                <TabsTrigger key={name} value={name} className="whitespace-normal">
                  {name}
                </TabsTrigger>
              ))}
            </TabsList>
          )}
          <div className="relative ml-auto w-full @lg/list:w-64">
            <MagnifyingGlassIcon
              aria-hidden
              weight="duotone"
              className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-muted"
            />
            <Input
              type="search"
              ref={search}
              value={query}
              aria-label={searchPlaceholder}
              placeholder={searchPlaceholder}
              className="pl-9"
              onChange={(event) => update({ query: event.currentTarget.value, segment: active })}
            />
          </div>
          <span
            role="status"
            aria-atomic="true"
            className={cn("text-sm tabular-nums text-ink-muted", !resultSummary && "sr-only")}
          >
            {resultSummary}
          </span>
        </div>
        <TabsContent
          key={active}
          value={active}
          className="min-h-32 [&>[data-slot=table-container]]:h-full"
        >
          {!visible.length ? (
            !rows.length && empty ? (
              empty
            ) : (
              <div className="grid justify-items-center gap-3 border-y border-border py-12">
                <p role="status">
                  {rows.length ? "No rows match your filters." : "There are no rows to show."}
                </p>
                {rows.length > 0 && (
                  <button
                    type="button"
                    className="font-semibold text-primary underline"
                    onClick={() => {
                      update({ query: "", segment: first });
                      search.current?.focus();
                    }}
                  >
                    Clear filters
                  </button>
                )}
              </div>
            )
          ) : (
            <Table className="text-md tabular-nums">
              <TableHeader className="sticky top-0 z-10 bg-hover [&_th]:h-8 [&_th]:text-sm [&_th]:text-ink-muted">
                <TableRow>
                  <TableHead className="w-10 rounded-l-md">
                    <Checkbox
                      aria-label="Select all visible rows"
                      checked={allChecked}
                      indeterminate={someChecked}
                      onCheckedChange={(checked) => toggle(visible, checked)}
                    />
                  </TableHead>
                  <TableHead>{identifierLabel}</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead>{ownerLabel}</TableHead>
                  {factColumns ? (
                    factColumns.map((column) => (
                      <TableHead
                        key={column.key}
                        className={cn(column.align === "right" && "text-right")}
                      >
                        {column.label}
                      </TableHead>
                    ))
                  ) : (
                    <>
                      <TableHead className="text-right">Outdated</TableHead>
                      <TableHead>Last seen</TableHead>
                    </>
                  )}
                  {plan && <TableHead className="border-l border-strong">{plan.heading}</TableHead>}
                </TableRow>
              </TableHeader>
              <TableBody>
                {visible.map((row) => (
                  <TableRow
                    key={row.id}
                    data-state={selection.has(row.id) ? "selected" : undefined}
                    aria-selected={selection.has(row.id)}
                    className={cn(
                      quietRows && QUIET.includes(row.status)
                        ? "h-(--row-quiet) [&>td]:py-0"
                        : "h-(--row-table) [&>td]:py-1",
                      "@max-lg/list:h-(--row-narrow)",
                      selection.has(row.id) && "shadow-[inset_3px_0_0_var(--color-bg-accent)]",
                    )}
                  >
                    <TableCell>
                      <Checkbox
                        aria-label={`Select ${row.identifier}`}
                        checked={selection.has(row.id)}
                        onCheckedChange={(checked) => toggle([row], checked)}
                      />
                    </TableCell>
                    <TableCell className="text-lg font-semibold text-ink @max-lg/list:text-sm">
                      <span className="flex items-center gap-2">
                        {row.icon ? (
                          <span className="text-ink-muted @max-lg/list:hidden" aria-hidden>
                            {row.icon}
                          </span>
                        ) : (
                          <span
                            className={cn(
                              "size-1.5 rounded-full",
                              row.online ? "bg-ok" : "bg-strong",
                            )}
                          >
                            <span className="sr-only">{row.online ? "Online" : "Offline"}</span>
                          </span>
                        )}
                        {row.href ? (
                          <a
                            href={row.href}
                            className="rounded-sm hover:underline focus-visible:outline-2 focus-visible:outline-ring"
                          >
                            {row.identifier}
                          </a>
                        ) : (
                          row.identifier
                        )}
                      </span>
                    </TableCell>
                    <TableCell>
                      <StatusWord
                        status={row.status}
                        label={row.statusLabel}
                        warning={row.warning}
                        note={row.statusNote}
                        quiet={quietRows}
                        className="align-middle"
                      />
                    </TableCell>
                    <TableCell className="text-ink-soft">
                      {row.owner}
                      {row.ownerDetail && (
                        <span className="ml-2 text-ink-muted">{row.ownerDetail}</span>
                      )}
                    </TableCell>
                    {factColumns ? (
                      factColumns.map((column) => {
                        const fact = row.facts?.[column.key];
                        return (
                          <TableCell
                            key={column.key}
                            className={cn(column.align === "right" && "text-right")}
                          >
                            {fact && <FactCell status={fact.status}>{fact.value}</FactCell>}
                          </TableCell>
                        );
                      })
                    ) : (
                      <>
                        <TableCell className="text-right">
                          {row.outdated !== undefined && (
                            <Meter
                              aria-label="Outdated packages"
                              className="min-w-20 align-middle"
                              value={row.outdated}
                              max={row.outdatedMax}
                              failAt={
                                row.outdatedMax === undefined
                                  ? undefined
                                  : Math.ceil(row.outdatedMax * 0.6)
                              }
                            />
                          )}
                        </TableCell>
                        <TableCell className="text-ink-muted">{row.lastSeen}</TableCell>
                      </>
                    )}
                    {plan && (
                      <PlanCell line={selection.has(row.id) ? plan.lines[row.id] : undefined} />
                    )}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
