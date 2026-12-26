import * as React from "react"

import { StatStrip } from "@/components/blocks/list-page"
import { Button } from "@/components/ui/button"
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useApi, type ReleasePage, type Status } from "@/lib/api"
import { count, plural } from "@/lib/format"
import { clampedPageLink, link, parsePage, withParams } from "@/lib/route"
import { useTorrentDownloads } from "@/lib/torrent"
import { navigate } from "@/lib/use-route"
import { Failed, FilterRow, freshness, Loading, Message, Pager, SearchField, StaleAlert } from "@/parts/parts"
import { ReleaseTable } from "@/parts/release-table"
import { TorrentDownloadAlert } from "@/parts/torrent-download"

const STATES = [
  ["", "All"],
  ["served", "Served"],
  ["raw", "Not recognised"],
  ["hidden", "Not served"],
  ["gone", "Gone"],
] as const

export function ReleasesPage({ params, totals, now }: { params: URLSearchParams; totals?: Status["totals"]; now: number }) {
  const searchInput = React.useRef<HTMLInputElement>(null)
  const page = parsePage(params.get("page"))
  const state = params.get("state") ?? ""
  const query = new URLSearchParams(params)
  if (page === 1) query.delete("page")
  else query.set("page", String(page))
  const list = useApi<ReleasePage>(`releases?${query}`, 60_000)
  const { busyIds, error: downloadError, download, clearError } = useTorrentDownloads(({ status }) => {
    if (status === 200 || status === 404) list.reload()
  })
  const set = (changes: Record<string, string | undefined>, replace = false) => {
    clearError()
    navigate(withParams("releases", params, changes), replace)
  }
  const filtered = [...params.keys()].some((k) => k !== "page")
  const d = list.data
  const redirect = clampedPageLink("releases", params, d && !list.stale && !list.error ? { total: d.total, pageSize: d.page_size } : undefined)
  React.useEffect(() => {
    if (redirect) navigate(redirect, true)
  }, [redirect])
  const waitingForValidPage = Boolean(redirect || (d && d.items.length === 0 && (list.stale || d.total > 0)))
  const tvdb = params.get("tvdb")
  const liveSummary =
    !d || waitingForValidPage
      ? ""
      : d.total === 0
        ? filtered
          ? "No releases match your filters."
          : "Nothing is stored yet."
        : plural(d.total, "release")
  return (
    <Tabs value={state} onValueChange={(v) => set({ state: String(v) })} className="h-full gap-0">
      <span role="status" className="sr-only">
        {liveSummary}
      </span>
      {totals ? (
        <StatStrip
          stats={[
            { label: "Stored", value: count(totals.releases), note: `${count(totals.matched)} matched to a series`, href: link("releases") },
            { label: "Served", value: count(totals.served), note: "to Torznab clients", href: link("releases", { state: "served" }) },
            { label: "Not recognised", value: count(totals.raw), note: "served as raw titles", href: link("releases", { state: "raw" }) },
            { label: "Not served", value: count(totals.hidden), note: `and ${count(totals.gone)} gone`, href: link("releases", { state: "hidden" }) },
          ]}
        />
      ) : null}
      <FilterRow summary={d && !waitingForValidPage ? `${plural(d.total, "release")} · ${freshness(list.at, list.refreshing)}` : undefined}>
        <SearchField inputRef={searchInput} label="Search titles" value={params.get("q") ?? ""} onSearch={(q) => set({ q }, true)} />
        <TabsList aria-label="State">
          {STATES.map(([value, label]) => (
            <TabsTrigger key={value} value={value}>
              {label}
            </TabsTrigger>
          ))}
        </TabsList>
        <NativeSelect aria-label="Type" className="w-36" value={params.get("type") ?? ""} onChange={(e) => set({ type: e.target.value })}>
          <NativeSelectOption value="">All types</NativeSelectOption>
          {options(d?.types, params.get("type"))}
        </NativeSelect>
        <NativeSelect aria-label="Source" className="w-36" value={params.get("source") ?? ""} onChange={(e) => set({ source: e.target.value })}>
          <NativeSelectOption value="">All sources</NativeSelectOption>
          {options(d?.sources, params.get("source"))}
        </NativeSelect>
        {tvdb ? (
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              searchInput.current?.focus()
              set({ tvdb: undefined })
            }}
          >
            Clear series {d?.series || tvdb}
          </Button>
        ) : null}
      </FilterRow>
      <TabsContent value={state} className="flex min-h-0 flex-col">
        {d && list.error && !list.stale && !waitingForValidPage ? <StaleAlert error={list.error} onRetry={list.reload} className="my-2 shrink-0" /> : null}
        <TorrentDownloadAlert error={downloadError} onDismiss={clearError} className="my-2 shrink-0" />
        {waitingForValidPage ? (
          <Loading />
        ) : !d ? (
          list.error ? (
            <Failed error={list.error} onRetry={list.reload} />
          ) : (
            <Loading />
          )
        ) : d.items.length > 0 ? (
          <ReleaseTable items={d.items} now={now} fill busyIds={busyIds} onDownload={download} />
        ) : filtered ? (
          <Message
            action={
              <Button
                variant="outline"
                onClick={() => {
                  searchInput.current?.focus()
                  navigate(link("releases"))
                }}
              >
                Clear filters
              </Button>
            }
          >
            No releases match your filters.
          </Message>
        ) : (
          <Message>Nothing is stored yet. The first poll starts 2 to 10 minutes after the server does.</Message>
        )}
        {d && !waitingForValidPage ? <Pager page={page} pageSize={d.page_size} total={d.total} href={(p) => withParams("releases", params, { page: p })} /> : null}
      </TabsContent>
    </Tabs>
  )
}

/** Options for a filter, keeping the chosen value listed while the list loads. */
function options(values: string[] | undefined, chosen: string | null) {
  const all = new Set(values)
  if (chosen) all.add(chosen)
  return [...all].map((v) => (
    <NativeSelectOption key={v} value={v}>
      {v}
    </NativeSelectOption>
  ))
}
