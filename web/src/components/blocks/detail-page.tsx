import type * as React from "react";
import { cn } from "@/lib/utils";

export interface DetailPageProps extends React.ComponentProps<"article"> {
  /** Identity, status and primary action on a Deep teal background. */
  header: React.ReactNode;
  facts?: React.ReactNode;
  stage?: React.ReactNode;
  tabs?: React.ReactNode;
  /** Supporting evidence, below the main content in a narrow pane. */
  aside?: React.ReactNode;
}

/** Keep the record and its actions outside the panel that changes with each tab. */
function DetailPage({
  header,
  facts,
  stage,
  tabs,
  aside,
  className,
  children,
  ...props
}: DetailPageProps) {
  return (
    <article
      data-slot="detail-page"
      className={cn(
        "@container/record mx-auto grid w-full max-w-7xl gap-4 text-md text-ink",
        className,
      )}
      {...props}
    >
      <header
        data-slot="detail-page-header"
        data-surface="nav"
        className="relative isolate overflow-hidden rounded-xl bg-nav px-4 py-5 text-on-nav @2xl/record:px-[4cqw]"
      >
        {header}
      </header>
      {facts && <div data-slot="detail-page-facts">{facts}</div>}
      {stage && <div data-slot="detail-page-stage">{stage}</div>}
      {tabs && (
        <div data-slot="detail-page-tabs" className="border-b border-border">
          {tabs}
        </div>
      )}
      <div
        className={cn(
          "grid min-w-0 gap-4",
          aside && "@3xl/record:grid-cols-[minmax(0,3fr)_minmax(0,2fr)] @3xl/record:gap-10",
        )}
      >
        <div data-slot="detail-page-content" className="min-w-0">
          {children}
        </div>
        {aside && (
          <aside
            data-slot="detail-page-aside"
            className="border-t border-border pt-4 @3xl/record:border-t-0 @3xl/record:border-l @3xl/record:pt-0 @3xl/record:pl-10"
          >
            {aside}
          </aside>
        )}
      </div>
    </article>
  );
}

export { DetailPage };
