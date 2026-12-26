import * as React from "react"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select"
import { useApi, type SearchPage as Results } from "@/lib/api"
import { absolute, bytes, plural, relative } from "@/lib/format"
import { clampedPageLink, link, parsePage, withParams } from "@/lib/route"
import { useTorrentDownloads } from "@/lib/torrent"
import { navigate } from "@/lib/use-route"
import { Cell, DataTable, Failed, freshness, IdLink, Loading, Message, Pager, Row, TimeCell } from "@/parts/parts"
import { TORRENT_COLUMN, TorrentDownloadCell, TorrentDownloadFeedback } from "@/parts/torrent-download"

const CATEGORIES = [
  ["", "Any"],
  ["5030", "TV/SD (5030)"],
  ["5040", "TV/HD (5040)"],
  ["5045", "TV/UHD (5045)"],
] as const

const FIELDS = [
  { name: "q", label: "Query", width: "w-64", hint: "programme name" },
  { name: "tvdbid", label: "TVDB id", width: "w-28", hint: "81189" },
  { name: "season", label: "Season", width: "w-24", hint: "2 or 2026" },
  { name: "ep", label: "Episode", width: "w-28", hint: "3 or 11/29" },
]

function readFields(params: URLSearchParams): Record<string, string> {
  return Object.fromEntries(FIELDS.map((f) => [f.name, params.get(f.name) ?? ""]))
}

/** Runs the query a Torznab client would, against the same code, and shows what it would be given. */
export function SearchPage({ params, now }: { params: URLSearchParams; now: number }) {
  const ran = params.has("t")
  const page = parsePage(params.get("page"))
  const cat = params.get("cat") ?? ""
  const paramsKey = params.toString()
  const [prevParamsKey, setPrevParamsKey] = React.useState(paramsKey)
  const [fn, setFn] = React.useState(() => params.get("t") ?? "tvsearch")
  const [fields, setFields] = React.useState(() => readFields(params))
  const [catValue, setCatValue] = React.useState(cat)
  if (paramsKey !== prevParamsKey) {
    setPrevParamsKey(paramsKey)
    setFn(params.get("t") ?? "tvsearch")
    setFields(readFields(params))
    setCatValue(cat)
  }

  const query = new URLSearchParams(params)
  query.delete("page")
  query.set("offset", String((page - 1) * 100))
  const res = useApi<Results>(ran ? `search?${query}` : null)
  const { busyIds, errors, download, clearError } = useTorrentDownloads(({ status }) => {
    if (status === 404) res.reload()
  })
  const d = res.data
  const dateEpisode = fields.ep?.includes("/")
  const redirect = clampedPageLink(
    "search",
    params,
    ran && d && !res.stale && !res.error ? { total: d.total, pageSize: d.page_size } : undefined
  )
  React.useEffect(() => {
    if (redirect) navigate(redirect, true)
  }, [redirect])
  const waitingForValidPage = Boolean(redirect || (ran && d && d.items.length === 0 && (res.stale || d.total > 0)))
  const showResults = Boolean(ran && d && !res.error && !res.stale && !waitingForValidPage)
  const liveSummary = !showResults || !d ? "" : d.items.length === 0 ? "No items match this search." : plural(d.total, "item")

  const submit = (e: React.SyntheticEvent<HTMLFormElement>) => {
    e.preventDefault()
    const trimmed: Record<string, string> = {}
    for (const f of FIELDS) trimmed[f.name] = (fields[f.name] ?? "").trim()
    setFields(trimmed)
    const to = link("search", { t: fn, ...trimmed, cat: catValue })
    if (to === window.location.hash) res.reload()
    else navigate(to)
  }

  return (
    <div className="flex h-full flex-col">
      <span role="status" className="sr-only">
        {liveSummary}
      </span>
      <form onSubmit={submit} className="flex flex-wrap items-end gap-3 border-b border-border bg-surface px-6 py-3">
        <div className="flex flex-col gap-2">
          <Label htmlFor="search-t">Function</Label>
          <NativeSelect id="search-t" name="t" className="w-32" value={fn} onChange={(e) => setFn(e.target.value)}>
            <NativeSelectOption value="tvsearch">tvsearch</NativeSelectOption>
            <NativeSelectOption value="search">search</NativeSelectOption>
          </NativeSelect>
        </div>
        {FIELDS.map((f) => (
          <div key={f.name} className={`flex flex-col gap-2 ${f.width}`}>
            <Label htmlFor={`search-${f.name}`}>{f.label}</Label>
            <Input
              id={`search-${f.name}`}
              name={f.name}
              className="font-mono text-xs"
              placeholder={f.hint}
              aria-describedby={dateEpisode && (f.name === "ep" || f.name === "season") ? "search-date-hint" : undefined}
              value={fields[f.name] ?? ""}
              onChange={(e) => setFields((prev) => ({ ...prev, [f.name]: e.target.value }))}
            />
          </div>
        ))}
        <div className="flex flex-col gap-2">
          <Label htmlFor="search-cat">Category</Label>
          <NativeSelect id="search-cat" name="cat" className="w-36" value={catValue} onChange={(e) => setCatValue(e.target.value)}>
            {CATEGORIES.map(([value, label]) => (
              <NativeSelectOption key={value} value={value}>
                {label}
              </NativeSelectOption>
            ))}
            {cat && !CATEGORIES.some(([v]) => v === cat) ? <NativeSelectOption value={cat}>{cat}</NativeSelectOption> : null}
          </NativeSelect>
        </div>
        <Button type="submit">Run search</Button>
        {showResults && d ? (
          <span className="ml-auto self-center font-mono text-xs text-ink-muted tabular-nums">
            {plural(d.total, "item")} · {freshness(res.at, res.refreshing)}
          </span>
        ) : null}
        {dateEpisode ? (
          <p id="search-date-hint" className="basis-full text-xs text-ink-muted">
            For a date episode, enter a four-digit year in Season, such as 2026.
          </p>
        ) : null}
      </form>
      <TorrentDownloadFeedback pending={busyIds.size} errors={errors} onDismiss={clearError} />
      {!ran ? (
        <Message>Run a search to see exactly what a Torznab client would be given. It reads the store and sends nothing to the site.</Message>
      ) : res.error && !res.stale ? (
        res.errorStatus === 400 ? (
          <p role="alert" className="border-b border-border bg-fail-soft px-6 py-2 text-sm text-fail">{res.error}</p>
        ) : (
          <Failed error={res.error} onRetry={res.reload} />
        )
      ) : !showResults || !d ? (
        <Loading />
      ) : d.items.length === 0 ? (
        <Message>No items match this search. Try fewer words, or leave out the season and episode.</Message>
      ) : (
        <DataTable
          fill
          minWidth="min-w-[924px]"
          columns={[
            { label: "Title" },
            { label: "Form", width: "w-28" },
            { label: "Category", width: "w-24" },
            { label: "TVDB id", width: "w-24" },
            { label: "Size", width: "w-24", right: true },
            { label: "Published", width: "w-32" },
            TORRENT_COLUMN,
          ]}
        >
          {d.items.map((it) => {
            const href = link(`releases/${it.id}`)
            return (
              <Row key={it.guid} href={href}>
                <Cell>
                  <div className="flex items-center gap-2">
                    <IdLink href={href} title={it.guid}>
                      {it.title}
                    </IdLink>
                    {it.internal ? <span className="shrink-0 rounded-sm bg-info-soft px-1.5 text-xs text-info">Internal</span> : null}
                  </div>
                </Cell>
                <Cell>{it.form}</Cell>
                <Cell className="font-mono text-xs tabular-nums">{it.category}</Cell>
                <Cell className="font-mono text-xs tabular-nums">{it.tvdb_id ?? <span className="text-ink-muted">none</span>}</Cell>
                <Cell className="text-right font-mono text-xs tabular-nums">{bytes(it.size_bytes)}</Cell>
                <TimeCell title={absolute(it.published_at)}>{relative(it.published_at, now)}</TimeCell>
                <TorrentDownloadCell id={it.id} title={it.title} busy={busyIds.has(it.id)} onDownload={download} />
              </Row>
            )
          })}
        </DataTable>
      )}
      {ran && d && (showResults || res.stale || waitingForValidPage) ? (
        <Pager page={page} pageSize={d.page_size} total={d.total} loading={!showResults} href={(p) => withParams("search", params, { page: p })} />
      ) : null}
    </div>
  )
}
