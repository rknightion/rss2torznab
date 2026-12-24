"use client";

import { ListIcon, StackIcon, XIcon } from "@phosphor-icons/react";
import * as React from "react";
import { cn } from "@/lib/utils";

export interface AppShellNavItem {
  label: string;
  href: string;
  icon?: React.ReactNode;
  count?: number;
  active?: boolean;
}

export type AppShellSavedView = AppShellNavItem;

export interface AppShellProps extends React.ComponentProps<"div"> {
  /** Product artwork for a Deep teal background. */
  mark?: React.ReactNode;
  productName: string;
  version?: string;
  /** Global search trigger. Wire the same search to a keyboard shortcut. */
  search?: React.ReactNode;
  nav: AppShellNavItem[];
  navLabel?: string;
  savedViews?: AppShellSavedView[];
  savedViewsLabel?: string;
  sidebarFooter?: React.ReactNode;
  syncStatus?: React.ReactNode;
  /** Omit when the record supplies its own heading. */
  title?: string;
  /** Context for the working set, such as a saved view or parent collection. */
  context?: string;
  actions?: React.ReactNode;
  /** Pinned below the title, above the scrolling workspace. */
  subheader?: React.ReactNode;
  bulkBar?: React.ReactNode;
}

function Links({ items, close }: { items: AppShellNavItem[]; close: () => void }) {
  return (
    <ul className="space-y-1">
      {items.map((item) => (
        <li key={item.href}>
          <a
            href={item.href}
            onClick={close}
            aria-current={item.active ? "page" : undefined}
            className={cn(
              "flex min-h-(--row-table) items-center gap-3 rounded-md px-3 py-1 font-medium wrap-anywhere no-underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-on-nav",
              item.active
                ? "bg-nav-selected font-semibold text-on-nav-selected"
                : "text-on-nav hover:bg-on-nav/10",
            )}
          >
            {item.icon && (
              <span aria-hidden className="shrink-0">
                {item.icon}
              </span>
            )}
            {item.label}
            {item.count !== undefined && (
              <span className="ml-auto text-sm tabular-nums">{item.count}</span>
            )}
          </a>
        </li>
      ))}
    </ul>
  );
}

/** Eclipse places the same destinations in a rail or a disclosure as the pane narrows. */
export function AppShell({
  mark,
  productName,
  version,
  search,
  nav,
  navLabel = "Sections",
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
  const [expanded, setExpanded] = React.useState(false);
  const menu = React.useRef<HTMLButtonElement>(null);
  const mainRef = React.useRef<HTMLElement>(null);
  const navigation = React.useId();
  const mainId = React.useId();
  const close = () => {
    if (!expanded) return;
    setExpanded(false);
    menu.current?.focus();
  };
  return (
    <div
      data-slot="app-shell"
      className={cn(
        "relative @container/shell h-dvh overflow-hidden bg-canvas text-md text-ink",
        className,
      )}
      {...props}
    >
      <a
        href={`#${mainId}`}
        onClick={(event) => {
          event.preventDefault();
          event.stopPropagation();
          mainRef.current?.focus();
        }}
        className="sr-only focus:not-sr-only focus:absolute focus:top-3 focus:left-3 focus:z-50 focus:inline-flex focus:min-h-(--row-table) focus:items-center focus:rounded-md focus:border focus:border-strong focus:bg-canvas focus:px-3 focus:py-1 focus:text-sm focus:font-semibold focus:text-ink focus:no-underline focus:shadow-sm focus:outline-2 focus:outline-offset-2 focus:outline-ring @4xl/shell:focus:outline-nav-selected"
      >
        Skip to main content
      </a>
      <div className="grid h-full grid-cols-[minmax(0,1fr)] grid-rows-[auto_auto_minmax(0,1fr)] @4xl/shell:grid-cols-[15.25rem_minmax(0,1fr)] @4xl/shell:grid-rows-[auto_minmax(0,1fr)]">
        <header className="flex min-h-13 items-center gap-3 border-b border-border px-4 py-1 text-ink-muted @4xl/shell:col-start-2 @4xl/shell:px-[3cqw]">
          <button
            ref={menu}
            type="button"
            aria-label="Navigation"
            aria-expanded={expanded}
            aria-controls={navigation}
            className="grid size-9 shrink-0 place-items-center rounded-md hover:bg-hover focus-visible:outline-2 focus-visible:outline-ring @4xl/shell:hidden"
            onClick={() => setExpanded(!expanded)}
          >
            {expanded ? (
              <XIcon weight="bold" size={20} aria-hidden />
            ) : (
              <ListIcon weight="bold" size={20} aria-hidden />
            )}
          </button>
          <StackIcon
            weight="duotone"
            size={20}
            aria-hidden
            className="hidden shrink-0 @4xl/shell:block"
          />
          <span className="font-medium wrap-anywhere">{context ?? productName}</span>
          {search && (
            <div data-slot="app-shell-search" className="ml-auto">
              {search}
            </div>
          )}
        </header>
        <aside
          id={navigation}
          data-surface="nav"
          onKeyDown={(event) => {
            if (event.key === "Escape" && !event.defaultPrevented) close();
          }}
          className={cn(
            "max-h-[55dvh] flex-col gap-3 overflow-y-auto bg-nav px-4 text-on-nav @4xl/shell:col-start-1 @4xl/shell:row-span-2 @4xl/shell:row-start-1 @4xl/shell:flex @4xl/shell:max-h-full",
            expanded ? "flex" : "hidden",
          )}
        >
          <div className="flex min-h-13 items-center gap-2 px-2">
            {mark}
            <span className="text-2xl font-bold tracking-tight wrap-anywhere">{productName}</span>
            {version && <span className="ml-auto text-xs">{version}</span>}
          </div>
          <nav aria-label={navLabel} className="flex-1 pb-3">
            <div className="text-lg">
              <Links items={nav} close={close} />
            </div>
            {savedViews?.length ? (
              <details open className="mt-3 border-t border-on-nav/25">
                <summary className="cursor-pointer px-3 py-3 text-sm font-semibold focus-visible:outline-2 focus-visible:outline-on-nav">
                  {savedViewsLabel}
                </summary>
                <Links items={savedViews} close={close} />
              </details>
            ) : null}
          </nav>
          {(sidebarFooter || syncStatus) && (
            <div
              data-slot="app-shell-sidebar-footer"
              className="divide-y divide-on-nav/25 border-t border-on-nav/25 [&>*]:px-3 [&>*]:py-3"
            >
              {sidebarFooter}
              {syncStatus && <div className="text-sm">{syncStatus}</div>}
            </div>
          )}
        </aside>
        <main
          ref={mainRef}
          id={mainId}
          tabIndex={-1}
          className="row-start-3 flex min-h-0 flex-col overflow-y-auto focus:outline-none @4xl/shell:col-start-2 @4xl/shell:row-start-2"
        >
          {(title || actions) && (
            <div className="flex shrink-0 flex-wrap items-center gap-2 px-4 pt-3 @4xl/shell:px-[3cqw]">
              {title && (
                <h1 className="text-[clamp(1.75rem,3cqw,2.375rem)] leading-[1.15] font-bold tracking-tight wrap-anywhere">
                  {title}
                </h1>
              )}
              {actions && (
                <div className="ml-auto flex flex-wrap items-center gap-2">{actions}</div>
              )}
            </div>
          )}
          {subheader && (
            <div
              data-slot="app-shell-subheader"
              className="mt-3 shrink-0 px-4 @4xl/shell:px-[3cqw]"
            >
              {subheader}
            </div>
          )}
          <div className="min-h-32 flex-1 overflow-y-auto px-4 py-3 @4xl/shell:px-[3cqw]">
            {children}
          </div>
          {bulkBar}
        </main>
      </div>
    </div>
  );
}

export interface BulkActionBarProps extends React.ComponentProps<"div"> {
  count: string;
  consequence?: string;
  safe?: string;
}

/** Keep the complete selection count and impact beside the action, including filtered-out rows. */
export function BulkActionBar({
  count,
  consequence,
  safe,
  className,
  children,
  ...props
}: BulkActionBarProps) {
  return (
    <div
      data-slot="bulk-action-bar"
      className={cn(
        "flex shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-t border-border bg-hover px-4 py-3 text-md text-ink @4xl/shell:px-[3cqw]",
        className,
      )}
      {...props}
    >
      <span role="status" className="font-bold tabular-nums">
        {count}
      </span>
      {(consequence || safe) && (
        <span className="min-w-0 text-ink-soft">
          {consequence}
          {safe && <span className="block text-sm">{safe}</span>}
        </span>
      )}
      <div className="ml-auto flex flex-wrap items-center gap-2">{children}</div>
    </div>
  );
}
