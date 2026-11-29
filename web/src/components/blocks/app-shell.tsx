import * as React from "react"

import { cn } from "@/lib/utils"

// The one shell every web console uses (docs/patterns/app-shell.md).
// Fixed sidebar + one-row top bar + a content region that is the only thing
// that scrolls. Copy into the app and wire real nav/data; the shapes below
// are the contract, the sample values are not.
//
// The shell owns placement, spacing and hairlines. The app owns what goes in
// each slot. A console that needs a search palette, an appearance control or a
// session panel puts its own component in the matching slot rather than
// wrapping or forking this block - a wrapper reproduces the sidebar geometry in
// app code, which is what this block exists to prevent.

export interface AppShellNavItem {
  label: string
  href: string
  icon?: React.ReactNode
  count?: number
  active?: boolean
}

export interface AppShellSavedView {
  label: string
  href: string
}

export interface AppShellProps extends React.ComponentProps<"div"> {
  /** Product mark, rendered ~20px in the brand row. */
  mark?: React.ReactNode
  productName: string
  version?: string
  /**
   * Sidebar row directly under the brand row. Intended for a global search
   * trigger carrying its own keyboard hint; the shell supplies only the
   * position and horizontal padding.
   */
  search?: React.ReactNode
  nav: AppShellNavItem[]
  /** Micro-label above the nav. The word is the app's; the styling is not. */
  navLabel?: string
  savedViews?: AppShellSavedView[]
  /** Micro-label above the saved views. */
  savedViewsLabel?: string
  /**
   * Rows pinned to the sidebar's bottom edge, above `syncStatus`. Each direct
   * child becomes one row, hairline-separated and padded by the shell - pass
   * appearance controls, operator identity and sign-out here. Order is source
   * order.
   */
  sidebarFooter?: React.ReactNode
  /** The last pinned sidebar row - sync/health, mono. */
  syncStatus?: React.ReactNode
  /** Page title in the top bar. */
  title: string
  /** Mono breadcrumb/context beside the title. */
  context?: string
  /** Right side of the top bar: meta + actions. One accent button maximum. */
  actions?: React.ReactNode
  /**
   * Fixed strip between the top bar and the scrolling content - a platform
   * health banner, a section-tab strip, or both. It does not scroll with
   * `children`, which is the whole reason it is a slot and not the first child
   * of the content region.
   */
  subheader?: React.ReactNode
  /** Renders pinned to the bottom edge when rows are selected. */
  bulkBar?: React.ReactNode
}

const MICRO_LABEL =
  "px-4 pb-1 font-mono text-2xs font-medium tracking-label text-ink-muted uppercase"

export function AppShell({
  mark,
  productName,
  version,
  search,
  nav,
  navLabel = "Views",
  savedViews,
  savedViewsLabel = "Saved views",
  sidebarFooter,
  syncStatus,
  title,
  context,
  actions,
  subheader,
  bulkBar,
  className,
  children,
  ...props
}: AppShellProps) {
  return (
    <div
      data-slot="app-shell"
      className={cn("flex h-screen overflow-hidden bg-canvas text-ink", className)}
      {...props}
    >
      <aside className="flex w-[200px] shrink-0 flex-col border-r border-border bg-surface">
        <div className="flex items-center gap-2 px-4 py-3">
          {mark}
          <span className="text-md font-semibold">{productName}</span>
          {version ? (
            <span className="ml-auto font-mono text-2xs text-ink-faint">{version}</span>
          ) : null}
        </div>
        {search ? (
          <div data-slot="app-shell-search" className="px-4 pb-2">
            {search}
          </div>
        ) : null}
        <nav className="flex-1 overflow-y-auto py-2">
          <div className={MICRO_LABEL}>{navLabel}</div>
          <ul>
            {nav.map((item) => (
              <li key={item.href}>
                <a
                  href={item.href}
                  aria-current={item.active ? "page" : undefined}
                  className={cn(
                    "flex items-center gap-2 border-l-2 border-transparent px-4 py-1.5 text-sm text-ink-soft hover:bg-hover",
                    item.active && "border-primary bg-selected text-ink"
                  )}
                >
                  {item.icon}
                  <span>{item.label}</span>
                  {item.count !== undefined ? (
                    <span className="ml-auto font-mono text-xs tabular-nums text-ink-muted">
                      {item.count}
                    </span>
                  ) : null}
                </a>
              </li>
            ))}
          </ul>
          {savedViews?.length ? (
            <>
              <div className={cn(MICRO_LABEL, "pt-4")}>{savedViewsLabel}</div>
              <ul>
                {savedViews.map((view) => (
                  <li key={view.href}>
                    <a
                      href={view.href}
                      className="block border-l-2 border-transparent px-4 py-1.5 text-sm text-ink-soft hover:bg-hover"
                    >
                      {view.label}
                    </a>
                  </li>
                ))}
              </ul>
            </>
          ) : null}
        </nav>
        {sidebarFooter || syncStatus ? (
          <div
            data-slot="app-shell-sidebar-footer"
            className="divide-y divide-border border-t border-border [&>*]:px-4 [&>*]:py-2"
          >
            {sidebarFooter}
            {syncStatus ? (
              <div className="font-mono text-xs text-ink-muted">{syncStatus}</div>
            ) : null}
          </div>
        ) : null}
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex items-center gap-3 border-b border-border bg-surface px-6 py-3">
          <h1 className="text-lg font-semibold">{title}</h1>
          {context ? (
            <span className="font-mono text-xs text-ink-muted">{context}</span>
          ) : null}
          <div className="ml-auto flex items-center gap-3">{actions}</div>
        </header>

        {subheader ? (
          <div data-slot="app-shell-subheader" className="shrink-0">
            {subheader}
          </div>
        ) : null}

        {/* The only scrolling region: the shell itself never moves. */}
        <main className="min-h-0 flex-1 overflow-y-auto">{children}</main>

        {bulkBar}
      </div>
    </div>
  )
}

export interface BulkActionBarProps extends React.ComponentProps<"div"> {
  /** e.g. "3 devices selected" */
  count: string
  /** Plain-language consequence summary; say what is safe. */
  consequence?: string
}

export function BulkActionBar({
  count,
  consequence,
  className,
  children,
  ...props
}: BulkActionBarProps) {
  return (
    <div
      data-slot="bulk-action-bar"
      className={cn(
        "flex items-center gap-4 bg-inverse px-6 py-2.5 text-sm text-on-inverse",
        className
      )}
      {...props}
    >
      <span className="font-mono text-xs tabular-nums">{count}</span>
      {consequence ? <span className="text-on-inverse/80">{consequence}</span> : null}
      <div className="ml-auto flex items-center gap-2">{children}</div>
    </div>
  )
}
