import { StatusWord } from "@/components/ui/status-word"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useApi, type Activity } from "@/lib/api"
import { absolute, bytes, count, plural, relative } from "@/lib/format"
import { withParams } from "@/lib/route"
import { navigate } from "@/lib/use-route"
import { Cell, DataTable, Failed, FilterRow, freshness, Loading, Message, Row, StaleAlert, TimeCell } from "@/parts/parts"

export function ActivityPage({ params, now }: { params: URLSearchParams; now: number }) {
  const res = useApi<Activity>("activity", 60_000)
  const d = res.data
  if (!d) return res.error ? <Failed error={res.error} onRetry={res.reload} /> : <Loading />
  const tab = params.get("tab") ?? "gaps"
  const summary = { gaps: plural(d.gaps.length, "gap"), imports: plural(d.imports.length, "import"), backups: `${plural(d.backups.length, "backup")}, ${count(d.backup_keep)} kept` }[tab]
  return (
    <Tabs value={tab} onValueChange={(v) => navigate(withParams("activity", params, { tab: String(v) }))} className="h-full gap-0">
      <FilterRow summary={`${summary ?? ""} · ${freshness(res.at, res.refreshing)}`}>
        <TabsList aria-label="Activity">
          <TabsTrigger value="gaps">Gaps</TabsTrigger>
          <TabsTrigger value="imports">Imports</TabsTrigger>
          <TabsTrigger value="backups">Backups</TabsTrigger>
        </TabsList>
      </FilterRow>
      {res.error ? <StaleAlert error={res.error} onRetry={res.reload} className="my-2 shrink-0" /> : null}
      <TabsContent value="gaps" className="flex min-h-0 flex-col">
        {d.gaps.length ? (
          <DataTable fill minWidth="min-w-[44rem]" columns={[{ label: "Feed" }, { label: "After id", width: "w-28", right: true }, { label: "Before id", width: "w-28", right: true }, { label: "Found", width: "w-28" }, { label: "Status", width: "w-3/10" }]}>
            {d.gaps.map((g, i) => (
              <Row key={i}>
                <Cell className="font-mono font-medium" title={g.feed}>{g.feed}</Cell>
                <Cell className="text-right font-mono text-xs tabular-nums">{g.from_id}</Cell>
                <Cell className="text-right font-mono text-xs tabular-nums">{g.to_id}</Cell>
                <TimeCell title={absolute(g.detected_at)}>{relative(g.detected_at, now)}</TimeCell>
                <Cell className="whitespace-normal">
                  <StatusWord className="flex-wrap" status="warn" note="Releases between these ids may be missing" />
                </Cell>
              </Row>
            ))}
          </DataTable>
        ) : (
          <Message>No gaps are recorded. Every poll overlapped the one before it.</Message>
        )}
      </TabsContent>
      <TabsContent value="imports" className="flex min-h-0 flex-col">
        {d.imports.length ? (
          <DataTable fill columns={[{ label: "File" }, { label: "Lines", width: "w-24", right: true }, { label: "New", width: "w-24", right: true }, { label: "Duplicate", width: "w-24", right: true }, { label: "Rejected", width: "w-24", right: true }, { label: "Started", width: "w-32" }, { label: "Status", width: "w-1/5" }]}>
            {d.imports.map((r, i) => (
              <Row key={i}>
                <Cell className="font-mono font-medium" title={r.file}>{r.file}</Cell>
                {[r.lines, r.new, r.duplicate, r.rejected].map((n, j) => (
                  <Cell key={j} className="text-right font-mono text-xs tabular-nums">
                    {count(n)}
                  </Cell>
                ))}
                <TimeCell title={absolute(r.started_at)}>{relative(r.started_at, now)}</TimeCell>
                <Cell className="whitespace-normal">
                  {!r.finished_at ? (
                    <StatusWord className="flex-wrap" status="info" note="Not finished, or still running" />
                  ) : r.rejected ? (
                    <StatusWord className="flex-wrap" status="warn" note="Some rows were rejected" />
                  ) : (
                    <StatusWord status="ok" />
                  )}
                </Cell>
              </Row>
            ))}
          </DataTable>
        ) : (
          <Message>Nothing has been imported. Run rss2torznab import with a JSONL or CSV file to add history.</Message>
        )}
      </TabsContent>
      <TabsContent value="backups" className="flex min-h-0 flex-col">
        {d.backups.length ? (
          <DataTable fill columns={[{ label: "File" }, { label: "Size", width: "w-32", right: true }, { label: "Written", width: "w-40" }]}>
            {d.backups.map((b) => (
              <Row key={b.file}>
                <Cell className="font-mono font-medium">{b.file}</Cell>
                <Cell className="text-right font-mono text-xs tabular-nums">{bytes(b.size_bytes)}</Cell>
                <TimeCell title={absolute(b.written_at)}>{relative(b.written_at, now)}</TimeCell>
              </Row>
            ))}
          </DataTable>
        ) : (
          <Message>There are no backups yet. One is written when the server starts, then once a day.</Message>
        )}
      </TabsContent>
    </Tabs>
  )
}
