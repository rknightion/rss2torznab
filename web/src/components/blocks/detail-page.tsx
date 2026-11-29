import * as React from "react"

import { cn } from "@/lib/utils"

export interface DetailPageProps extends React.ComponentProps<"article"> {
  /** Header row: back affordance, identifier, rolled-up StatusWord, and actions. */
  header: React.ReactNode
  /** Usually FactStrip; the caller owns fact semantics and values. */
  facts?: React.ReactNode
  /** Usually StageTrack; it is optional editorial lifecycle context. */
  stage?: React.ReactNode
  /** Detail sub-collection tabs. */
  tabs?: React.ReactNode
  /** Attention list, shown beside content on xl screens and above. */
  aside?: React.ReactNode
}

/** Header, facts, optional lifecycle/tabs, content, and an optional attention aside. */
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
    <article data-slot="detail-page" className={cn("mx-auto w-full max-w-7xl", className)} {...props}>
      <header data-slot="detail-page-header" className="border-b border-border bg-surface px-6 py-3">
        {header}
      </header>
      {facts ? <div data-slot="detail-page-facts">{facts}</div> : null}
      {stage ? <div data-slot="detail-page-stage" className="border-b border-border bg-surface px-6 py-3">{stage}</div> : null}
      {tabs ? <div data-slot="detail-page-tabs" className="border-b border-border bg-surface px-6">{tabs}</div> : null}
      <div className={cn("grid", aside && "xl:grid-cols-[minmax(0,1fr)_280px]")}>
        <div data-slot="detail-page-content" className="min-w-0 px-6 py-5">{children}</div>
        {aside ? <aside data-slot="detail-page-aside" className="border-t border-border px-5 py-5 xl:border-t-0 xl:border-l">{aside}</aside> : null}
      </div>
    </article>
  )
}

export { DetailPage }
