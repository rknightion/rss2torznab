import * as React from "react"
import { ArrowLeftIcon, ArrowSquareOutIcon, DownloadSimpleIcon } from "@phosphor-icons/react"

import { DetailPage } from "@/components/blocks/detail-page"
import { FactStrip, type Fact } from "@/components/blocks/fact-strip"
import { Button } from "@/components/ui/button"
import { StatusWord } from "@/components/ui/status-word"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useApi, type ReleaseDetail } from "@/lib/api"
import { absolute, bytes, count } from "@/lib/format"
import { link } from "@/lib/route"
import { useTorrentDownloads } from "@/lib/torrent"
import { canGoBack, goBack } from "@/lib/use-route"
import { Cell, DataTable, Failed, Loading, MICRO, Row, TextLink } from "@/parts/parts"

export function ReleasePage({ id }: { id: string }) {
  const { data, error, reload } = useApi<ReleaseDetail>(`releases/${encodeURIComponent(id)}`)
  if (!data) return error ? <Failed error={error} onRetry={reload} /> : <Loading />
  const r = data.release
  const facts: Fact[] = [
    { label: "Type", value: r.type || "none", note: r.category },
    { label: "Size", value: bytes(r.size_bytes) },
    { label: "Published", value: absolute(r.published_at) },
    { label: "Series", value: r.series || (r.tvdb_id ? String(r.tvdb_id) : "none"), note: r.tvdb_id ? `TVDB ${r.tvdb_id}, from ${data.tvdb_source || "the feed"}` : "not matched" },
    { label: "Source", value: r.source, note: `seen ${count(data.seen_count)} ${data.seen_count === 1 ? "time" : "times"}` },
    { label: "Last seen", value: absolute(data.last_seen_at) },
  ]
  return (
    <Tabs defaultValue="titles" className="block">
      <DetailPage
        className="max-w-none"
        header={
          <div className="grid grid-cols-[auto_minmax(0,1fr)] items-start gap-4 @2xl/record:grid-cols-[auto_minmax(0,1fr)_auto]">
            <Button
              variant="ghost"
              size="icon-sm"
              className="text-on-nav hover:bg-nav-selected hover:text-on-nav-selected focus-visible:outline-solid focus-visible:outline-nav-selected"
              aria-label={canGoBack() ? "Back" : "Back to releases"}
              onClick={() => goBack(link("releases"))}
            >
              <ArrowLeftIcon />
            </Button>
            <div className="flex flex-col gap-1">
              <h2 className="font-mono text-lg font-medium break-all">{r.title}</h2>
              <StatusWord
                data-surface={r.status.note ? "workspace" : undefined}
                className={r.status.note ? "self-start rounded-md bg-surface py-1 pr-2 pl-1" : "self-start"}
                status={r.status.status}
                note={r.status.note}
              />
            </div>
            <TorrentButton data={data} onSettled={reload} />
          </div>
        }
        facts={<FactStrip facts={facts} />}
        tabs={
          <TabsList variant="line" aria-label="Release details">
            <TabsTrigger value="titles">Titles</TabsTrigger>
            <TabsTrigger value="parsed">Parsed</TabsTrigger>
            <TabsTrigger value="record">Record</TabsTrigger>
          </TabsList>
        }
      >
        <TabsContent value="titles">
          <Titles data={data} />
        </TabsContent>
        <TabsContent value="parsed">
          <Parsed data={data} />
        </TabsContent>
        <TabsContent value="record">
          <Record data={data} />
        </TabsContent>
      </DetailPage>
    </Tabs>
  )
}

function TorrentButton({ data, onSettled }: { data: ReleaseDetail; onSettled: () => void }) {
  const gone = Boolean(data.gone_at)
  const id = data.release.id
  const { busyIds, errors, download } = useTorrentDownloads(onSettled) // a fetch can record an infohash or find the release gone
  const busy = busyIds.has(id)
  const error = errors.get(id)?.message

  return (
    <div className="col-span-full flex max-w-80 flex-col items-end justify-self-end gap-1 @2xl/record:col-span-1">
      <Button
        className="focus-visible:outline-solid focus-visible:outline-nav-selected"
        onClick={() => download(id, data.release.title)}
        busy={busy}
        disabled={gone || busy}
        focusableWhenDisabled={busy || gone}
        tabIndex={gone ? -1 : undefined}
      >
        {busy ? null : <DownloadSimpleIcon data-icon="inline-start" />}
        {busy ? "Waiting for the site" : "Download torrent"}
      </Button>
      <p
        role={error ? "alert" : undefined}
        className={error ? "rounded-sm bg-fail-soft px-2 py-1 text-right text-xs text-fail" : "text-right text-xs text-on-nav"}
      >
        {error || (gone ? "The site no longer has this torrent." : "Sends at most one request to the site, within its request gap.")}
      </p>
    </div>
  )
}

const PAIR = [{ label: "Field", width: "w-1/2 sm:w-56" }, { label: "Value" }]

function Pairs({ rows }: { rows: [string, React.ReactNode][] }) {
  return (
    <DataTable columns={PAIR} minWidth="min-w-0">
      {rows.map(([k, v]) => (
        <Row key={k}>
          <Cell className="text-ink-muted whitespace-normal">{k}</Cell>
          <Cell className="font-mono break-all whitespace-normal">{v}</Cell>
        </Row>
      ))}
    </DataTable>
  )
}

const FORM_WORDS: { [form: string]: string } = { standard: "Season and episode", daily: "Air date", pack: "Season pack", "one-off": "One-off" }

// Meanings of the parser's reason codes, as described in docs/title-normalisation.md.
const PARSE_REASONS: Record<string, string> = {
  "title-too-long": "The title exceeds the 1024-byte limit.",
  "pack-phrase": "The title describes a pack of different programmes.",
  "no-marker": "The title has no episode marker, date, year or bracket.",
  "empty-name": "There is no series name before the title marker.",
  "series-episode-no-date": "The title names a season and an episode title, but gives no episode number or air date and is not a season pack.",
  "no-form": "The title has a marker, but no usable episode number, season pack, air date or year.",
}

function Titles({ data }: { data: ReleaseDetail }) {
  const rows: [string, React.ReactNode][] = [["As the site wrote it", data.release.raw_title]]
  for (const f of data.forms) rows.push([FORM_WORDS[f.form] ?? f.form, f.title])
  if (data.umbrella)
    rows.push(["Umbrella episode", `${data.umbrella.series} S${data.umbrella.season}E${data.umbrella.episode} ${data.umbrella.title}`])
  const code = data.parsed.reason
  const reason = Object.hasOwn(PARSE_REASONS, code) ? PARSE_REASONS[code] : code && `Reason code: ${code}`
  return (
    <>
      <Pairs rows={rows} />
      {!data.parsed.ok ? (
        <p className="mt-5 text-sm text-ink-muted">This title was not recognised.{reason && ` ${reason}`}</p>
      ) : null}
    </>
  )
}

const text = (v: string | number | null | undefined) => (v === null || v === undefined || v === "" ? <span className="text-ink-muted">none</span> : String(v))
const flag = (v: boolean | null) => (v === null ? <span className="text-ink-muted">not known</span> : v ? "yes" : "no")

function Parsed({ data }: { data: ReleaseDetail }) {
  const p = data.parsed
  const episodes = p.episode_to !== null && p.episode_to !== p.episode_from ? `${p.episode_from} to ${p.episode_to}` : p.episode_from
  const guessed = (field: string, v: string) => (
    <>
      {text(v)}
      {p.defaulted.includes(field) ? <span className={`ml-3 ${MICRO}`}>assumed</span> : null}
    </>
  )
  return (
    <Pairs
      rows={[
        ["Recognised", p.ok ? "yes" : "no"],
        ["Name", text(p.name)],
        ["Episode title", text(p.episode_title)],
        ["Season", text(p.season)],
        ["Episode", text(episodes)],
        ["Season pack", p.is_pack ? "yes" : "no"],
        ["Air date", text(p.air_date)],
        ["Year", text(p.year)],
        ["Country", text(p.country)],
        ["Resolution", guessed("resolution", p.resolution)],
        ["Source", guessed("source", p.source)],
        ["Codec", guessed("codec", p.codec)],
        ["Group", text(p.group)],
      ]}
    />
  )
}

function Record({ data }: { data: ReleaseDetail }) {
  const r = data.release
  const n = data.snapshot
  return (
    <Pairs
      rows={[
        ["Torrent id", r.id],
        ["Infohash", text(data.infohash)],
        ["Category", `${r.category || "none"}${data.category_id === null ? "" : ` (${data.category_id})`}`],
        ["Uploader", data.uploader ?? <span className="text-ink-muted">anonymous</span>],
        ["Freeleech", flag(data.freeleech)],
        ["Double upload", flag(data.double_upload)],
        ["Internal", flag(data.internal)],
        ["TMDB id", text(data.tmdb_id)],
        ["First seen", absolute(data.first_seen_at)],
        ["Last seen", absolute(data.last_seen_at)],
        ["Gone since", data.gone_at ? absolute(data.gone_at) : <span className="text-ink-muted">still listed</span>],
        ["Imported counts", n ? `${count(n.seeders)} seeders, ${count(n.leechers)} leechers, ${count(n.completed)} completed on ${absolute(n.observed_at)}` : text(null)],
        [
          "Page on the site",
          data.info_url ? (
            <TextLink href={data.info_url} target="_blank" rel="noreferrer noopener">
              Open <ArrowSquareOutIcon aria-hidden className="inline size-3.5" />
            </TextLink>
          ) : (
            text(null)
          ),
        ],
      ]}
    />
  )
}
