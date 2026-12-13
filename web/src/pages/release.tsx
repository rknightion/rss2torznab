import * as React from "react"
import { ArrowLeftIcon, ArrowSquareOutIcon, DownloadSimpleIcon } from "@phosphor-icons/react"

import { DetailPage } from "@/components/blocks/detail-page"
import { FactStrip, type Fact } from "@/components/blocks/fact-strip"
import { Button } from "@/components/ui/button"
import { StatusWord } from "@/components/ui/status-word"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { ApiError, request, useApi, type ReleaseDetail } from "@/lib/api"
import { absolute, bytes, count, span } from "@/lib/format"
import { link } from "@/lib/route"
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
              aria-label="Back to releases"
              onClick={() => (window.history.length > 1 ? window.history.back() : (window.location.hash = link("releases")))}
            >
              <ArrowLeftIcon />
            </Button>
            <div className="flex flex-col gap-1">
              <h2 className="font-mono text-lg font-medium break-all">{r.title}</h2>
              <StatusWord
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
  const [busy, setBusy] = React.useState(false)
  const [error, setError] = React.useState("")
  const gone = Boolean(data.gone_at)
  const id = data.release.id

  const download = async () => {
    setBusy(true)
    setError("")
    try {
      const res = await request(`releases/${id}/torrent`, { method: "POST" })
      const url = URL.createObjectURL(await res.blob())
      const a = document.createElement("a")
      a.href = url
      a.download = `${id}.torrent`
      a.click()
      setTimeout(() => URL.revokeObjectURL(url), 10_000)
    } catch (e) {
      setError(explain(e))
    } finally {
      setBusy(false)
      onSettled() // a fetch can record an infohash or find the release gone
    }
  }

  return (
    <div className="col-span-full flex max-w-80 flex-col items-end justify-self-end gap-1 @2xl/record:col-span-1">
      <Button className="focus-visible:outline-solid focus-visible:outline-nav-selected" onClick={download} busy={busy} disabled={gone}>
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

function explain(e: unknown): string {
  if (!(e instanceof ApiError)) return "The torrent could not be downloaded. Try again."
  switch (e.status) {
    case 404:
      return "The site no longer has this torrent."
    case 429:
      return e.retryAfter ? `The site is being given a rest. Try again in ${span(e.retryAfter * 1000)}.` : "The site is being given a rest. Try again later."
    case 503:
      return "The site refused the RSS key. Set a new key and restart."
    case 0:
      return e.message
    default:
      return "The site did not send the torrent. Try again."
  }
}

const PAIR = [{ label: "Field", width: "w-56" }, { label: "Value" }]

function Pairs({ rows }: { rows: [string, React.ReactNode][] }) {
  return (
    <div className="-mx-6 -my-5">
      <DataTable columns={PAIR} minWidth="min-w-0">
        {rows.map(([k, v]) => (
          <Row key={k}>
            <Cell className="text-ink-muted">{k}</Cell>
            <Cell className="font-mono break-all whitespace-normal">{v}</Cell>
          </Row>
        ))}
      </DataTable>
    </div>
  )
}

const FORM_WORDS: { [form: string]: string } = { standard: "Season and episode", daily: "Air date", pack: "Season pack", oneoff: "One-off" }

function Titles({ data }: { data: ReleaseDetail }) {
  const rows: [string, React.ReactNode][] = [["As the site wrote it", data.release.raw_title]]
  for (const f of data.forms) rows.push([FORM_WORDS[f.form] ?? f.form, f.title])
  if (data.umbrella)
    rows.push(["Umbrella episode", `${data.umbrella.series} S${data.umbrella.season}E${data.umbrella.episode} ${data.umbrella.title}`])
  return (
    <>
      <Pairs rows={rows} />
      {data.forms.length === 0 ? (
        <p className="mt-10 text-sm text-ink-muted">This title was not recognised, so it is served exactly as the site wrote it.</p>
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
