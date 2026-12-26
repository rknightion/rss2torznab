import { StatusWord } from "@/components/ui/status-word"
import type { Release } from "@/lib/api"
import { absolute, bytes, relative } from "@/lib/format"
import { link } from "@/lib/route"
import { Cell, DataTable, IdLink, Row, TimeCell } from "@/parts/parts"
import { ReleaseFlags } from "@/parts/release-flags"
import { TORRENT_COLUMN, TorrentDownloadCell } from "@/parts/torrent-download"

const COLUMNS = [
  { label: "Title" },
  { label: "Series", width: "w-44" },
  { label: "Type", width: "w-28" },
  { label: "Size", width: "w-24", right: true },
  { label: "Published", width: "w-28" },
  { label: "Status", width: "w-72" },
]

export function ReleaseTable({
  items,
  now,
  fill,
  busyIds,
  onDownload,
}: {
  items: Release[]
  now: number
  fill?: boolean
  busyIds?: ReadonlySet<number>
  onDownload?: (id: number, title: string) => void
}) {
  const columns = onDownload ? [...COLUMNS, TORRENT_COLUMN] : COLUMNS
  return (
    <DataTable columns={columns} fill={fill} minWidth={onDownload ? "min-w-[1104px]" : "min-w-[1040px]"}>
      {items.map((r) => {
        const href = link(`releases/${r.id}`)
        return (
          <Row key={r.id} href={href}>
            <Cell>
              <div className="flex items-center gap-2">
                <IdLink href={href} title={r.raw_title}>
                  {r.title}
                </IdLink>
                <ReleaseFlags flags={r} />
              </div>
            </Cell>
            <Cell title={r.series}>{r.series || <span className="text-ink-muted">{r.tvdb_id ?? "none"}</span>}</Cell>
            <Cell>{r.type}</Cell>
            <Cell className="text-right font-mono text-xs tabular-nums">{bytes(r.size_bytes)}</Cell>
            <TimeCell title={absolute(r.published_at)}>{relative(r.published_at, now)}</TimeCell>
            <Cell title={r.status.note}>
              <StatusWord status={r.status.status} note={r.status.note} />
            </Cell>
            {onDownload ? (
              <TorrentDownloadCell
                id={r.id}
                title={r.title}
                gone={r.status.status === "retired"}
                busy={busyIds?.has(r.id) ?? false}
                onDownload={onDownload}
              />
            ) : null}
          </Row>
        )
      })}
    </DataTable>
  )
}
