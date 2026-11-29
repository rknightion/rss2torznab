import { StatusWord } from "@/components/ui/status-word"
import type { Release } from "@/lib/api"
import { absolute, bytes, relative } from "@/lib/format"
import { link } from "@/lib/route"
import { Cell, DataTable, IdLink, Row, TimeCell } from "@/parts/parts"

const COLUMNS = [
  { label: "Title" },
  { label: "Series", width: "w-44" },
  { label: "Type", width: "w-28" },
  { label: "Size", width: "w-24", right: true },
  { label: "Published", width: "w-28" },
  { label: "Status", width: "w-72" },
]

export function ReleaseTable({ items, now, fill }: { items: Release[]; now: number; fill?: boolean }) {
  return (
    <DataTable columns={COLUMNS} fill={fill} minWidth="min-w-[1040px]">
      {items.map((r) => {
        const href = link(`releases/${r.id}`)
        return (
          <Row key={r.id} href={href}>
            <Cell>
              <IdLink href={href} title={r.raw_title}>
                {r.title}
              </IdLink>
            </Cell>
            <Cell title={r.series}>{r.series || <span className="text-ink-muted">{r.tvdb_id ?? "none"}</span>}</Cell>
            <Cell>{r.type}</Cell>
            <Cell className="text-right font-mono text-xs tabular-nums">{bytes(r.size_bytes)}</Cell>
            <TimeCell title={absolute(r.published_at)}>{relative(r.published_at, now)}</TimeCell>
            <Cell title={r.status.note}>
              <StatusWord status={r.status.status} note={r.status.note} />
            </Cell>
          </Row>
        )
      })}
    </DataTable>
  )
}
