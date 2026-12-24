import { FactStrip } from "@/components/blocks/fact-strip"
import { StatStrip } from "@/components/blocks/list-page"
import { StatusWord } from "@/components/ui/status-word"
import { useApi, type Loaded, type ReleasePage, type Status } from "@/lib/api"
import { absolute, count, plural, relative, span } from "@/lib/format"
import { link } from "@/lib/route"
import { Cell, DataTable, Failed, Loading, Message, Row, Section, StaleAlert, TextLink, TimeCell } from "@/parts/parts"
import { ReleaseTable } from "@/parts/release-table"

export function OverviewPage({ status, now }: { status: Loaded<Status>; now: number }) {
  const latest = useApi<ReleasePage>("releases", 30_000)
  const s = status.data
  if (!s) return status.error ? <Failed error={status.error} onRetry={status.reload} /> : <Loading />
  const t = s.totals
  return (
    <div>
      {status.error ? (
        <StaleAlert
          error={status.error}
          onRetry={() => {
            status.reload()
            if (latest.error) latest.reload()
          }}
          className="mb-3"
        />
      ) : null}
      <StatStrip
        stats={[
          { label: "Stored releases", value: count(t.releases), note: `${count(t.served)} served`, href: link("releases") },
          { label: "New in 24 hours", value: count(t.new_24h), note: "first seen" },
          { label: "Not recognised", value: count(t.raw), note: "served as raw titles", href: link("releases", { state: "raw" }) },
          { label: "Possible gaps", value: count(s.gaps), note: "recorded so far", href: link("activity") },
        ]}
      />
      <Section title="Feeds">
        <DataTable
          minWidth="min-w-[44rem]"
          columns={[
            { label: "Feed" },
            { label: "Interval", width: "w-20" },
            { label: "Items", width: "w-16", right: true },
            { label: "Last poll", width: "w-28" },
            { label: "Next poll", width: "w-24" },
            { label: "Status", width: "w-3/10" },
          ]}
        >
          {s.feeds.map((f) => (
            <Row key={f.name}>
              <Cell className="font-mono font-medium" title={f.name}>{f.name}</Cell>
              <Cell className="font-mono text-xs tabular-nums">{span(f.interval_seconds * 1000)}</Cell>
              <Cell className="text-right font-mono text-xs tabular-nums">{count(f.window)}</Cell>
              <TimeCell title={absolute(f.last_success_at)}>{relative(f.last_success_at, now)}</TimeCell>
              <TimeCell title={absolute(f.next_poll_at)}>{nextPoll(f.next_poll_at, s.gate.status.status === "fail", now)}</TimeCell>
              <Cell className="whitespace-normal" title={f.status.note}>
                <StatusWord className="flex-wrap" status={f.status.status} note={f.status.note} />
              </Cell>
            </Row>
          ))}
        </DataTable>
      </Section>
      <Section title="Requests to the site" aside={<StatusWord status={s.gate.status.status} note={s.gate.status.note} />}>
        <FactStrip
          className="border-y-0"
          facts={[
            { label: "Last request", value: relative(s.gate.last_request_at, now) },
            { label: "Minimum gap", value: s.gate.min_gap },
            { label: "Paused until", value: s.gate.blocked_until ? absolute(s.gate.blocked_until) : "not paused" },
            { label: "Failures", value: count(s.gate.failures), note: s.gate.reason ? s.gate.reason.replaceAll("_", " ") : "in a row" },
            {
              label: "Catalogue",
              value: s.catalogue.on ? plural(s.catalogue.series, "series", "series") : "off",
              note: s.catalogue.on
                ? s.catalogue.failed_at && !s.catalogue.refreshed_at
                  ? `read failed ${relative(s.catalogue.failed_at, now)}`
                  : `refreshed ${relative(s.catalogue.refreshed_at, now)}`
                : "Sonarr is not connected",
            },
            { label: "Running for", value: span(now - Date.parse(s.started_at)) },
          ]}
        />
      </Section>
      <Section title="Latest releases" aside={<TextLink href={link("releases")}>All releases</TextLink>}>
        {latest.data ? (
          <>
            {!status.error && latest.error ? <StaleAlert error={latest.error} onRetry={latest.reload} className="mx-6 my-3" /> : null}
            {latest.data.items.length ? (
              <ReleaseTable items={latest.data.items.slice(0, 12)} now={now} />
            ) : (
              <Message>Nothing is stored yet. The first poll starts 2 to 10 minutes after the server does.</Message>
            )}
          </>
        ) : latest.error ? (
          <Failed error={latest.error} onRetry={latest.reload} />
        ) : (
          <Loading />
        )}
      </Section>
    </div>
  )
}

function nextPoll(at: string | null, stopped: boolean, now: number): string {
  if (stopped) return "stopped"
  if (!at) return "not set"
  return Date.parse(at) <= now ? "due" : relative(at, now)
}
