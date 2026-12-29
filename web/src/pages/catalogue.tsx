import * as React from "react"

import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useApi, type CatalogueData } from "@/lib/api"
import { absolute, count, plural, relative } from "@/lib/format"
import { clampedPageLink, link, parsePage, withParams } from "@/lib/route"
import { navigate } from "@/lib/use-route"
import { Cell, DataTable, Failed, FilterRow, freshness, IdLink, Loading, Message, Pager, Row, SearchField, StaleAlert, TimeCell } from "@/parts/parts"

const PAGE = 200

export function CataloguePage({ params, now }: { params: URLSearchParams; now: number }) {
  const res = useApi<CatalogueData>("catalogue", 60_000)
  const d = res.data
  const q = (params.get("q") ?? "").toLowerCase()
  const state = params.get("state") ?? ""
  const page = parsePage(params.get("page"))
  const series =
    d && d.on
      ? d.series.filter(
          (s) => (!q || s.title.toLowerCase().includes(q) || String(s.tvdb_id) === q) && (state === "" || (state === "with") === s.releases > 0)
        )
      : []
  const redirect = clampedPageLink("catalogue", params, d?.on ? { total: series.length, pageSize: PAGE } : undefined)
  React.useEffect(() => {
    if (redirect) navigate(redirect, true)
  }, [redirect])
  const set = (changes: Record<string, string>, replace = false) => navigate(withParams("catalogue", params, changes), replace)
  const liveSummary =
    !d || !d.on || redirect
      ? ""
      : series.length === 0
        ? d.series.length
          ? "No series match your filters."
          : d.failed_at
            ? "The last Sonarr catalogue read failed."
            : "The catalogue is empty."
        : plural(series.length, "series", "series")
  return (
    <div className="flex flex-col md:[@media(min-height:32rem)]:h-full">
      <span role="status" className="sr-only">
        {liveSummary}
      </span>
      {!d ? (
        res.error ? (
          <Failed error={res.error} onRetry={res.reload} />
        ) : (
          <Loading />
        )
      ) : !d.on ? (
        <>
          {res.error ? <StaleAlert error={res.error} onRetry={res.reload} className="mb-3 shrink-0" /> : null}
          <Message>Sonarr is not connected. Set sonarr.url and its API key to match releases to your series.</Message>
        </>
      ) : (
        <Tabs value={state} onValueChange={(v) => set({ state: String(v) })} className="min-h-0 flex-1 gap-0">
          <FilterRow
            summary={`${plural(series.length, "series", "series")} · ${d.failed_at && !d.refreshed_at ? `Sonarr read failed ${relative(d.failed_at, now)}` : `Sonarr read ${relative(d.refreshed_at, now)}`} · ${freshness(res.at, res.refreshing)}`}
          >
            <SearchField label="Search series" value={params.get("q") ?? ""} onSearch={(v) => set({ q: v }, true)} />
            <TabsList aria-label="Releases">
              <TabsTrigger value="">All</TabsTrigger>
              <TabsTrigger value="with">With releases</TabsTrigger>
              <TabsTrigger value="without">Without releases</TabsTrigger>
            </TabsList>
          </FilterRow>
          {res.error ? <StaleAlert error={res.error} onRetry={res.reload} className="my-2 shrink-0" /> : null}
          <TabsContent value={state} className="flex min-h-0 flex-col">
            {redirect ? (
              <Loading />
            ) : series.length ? (
              <DataTable
                fill
                columns={[
                  { label: "Series" },
                  { label: "TVDB id", width: "w-28" },
                  { label: "Type", width: "w-40" },
                  { label: "Known titles", width: "w-28", right: true },
                  { label: "Releases", width: "w-28", right: true },
                  { label: "Latest", width: "w-36" },
                ]}
              >
                {series.slice((page - 1) * PAGE, page * PAGE).map((s) => {
                  const href = link("releases", { tvdb: s.tvdb_id })
                  return (
                    <Row key={s.tvdb_id} href={href}>
                      <Cell>
                        <IdLink href={href}>{s.title}</IdLink>
                      </Cell>
                      <Cell className="font-mono text-xs tabular-nums">{s.tvdb_id}</Cell>
                      <Cell>{s.umbrella ? `${s.type}, umbrella` : s.type}</Cell>
                      <Cell className="text-right font-mono text-xs tabular-nums">{count(s.titles)}</Cell>
                      <Cell className={`text-right font-mono text-xs tabular-nums ${s.releases ? "" : "text-ink-muted"}`}>{count(s.releases)}</Cell>
                      <TimeCell title={absolute(s.latest_at)}>{s.latest_at ? relative(s.latest_at, now) : ""}</TimeCell>
                    </Row>
                  )
                })}
              </DataTable>
            ) : (
              <Message>
                {d.series.length
                  ? "No series match your filters."
                  : d.failed_at
                    ? `The last Sonarr catalogue read failed (${relative(d.failed_at, now)}). It will try again on the next refresh.`
                    : "The catalogue is empty. It is read from Sonarr a minute after the server starts."}
              </Message>
            )}
            {!redirect ? <Pager page={page} pageSize={PAGE} total={series.length} href={(p) => withParams("catalogue", params, { page: p })} /> : null}
          </TabsContent>
        </Tabs>
      )}
    </div>
  )
}
