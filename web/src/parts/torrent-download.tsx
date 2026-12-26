import { DownloadSimpleIcon } from "@phosphor-icons/react"

import { HealthBanner } from "@/components/blocks/health-banner"
import { Button } from "@/components/ui/button"
import { plural } from "@/lib/format"
import type { TorrentDownloadError } from "@/lib/torrent"
import { Cell } from "@/parts/parts"

export const TORRENT_COLUMN = { label: "Download", width: "w-16", right: true, srOnly: true } as const

export function TorrentDownloadCell({
  id,
  title,
  gone = false,
  busy,
  onDownload,
}: {
  id: number
  title: string
  gone?: boolean
  busy: boolean
  onDownload: (id: number, title: string) => void
}) {
  return (
    <Cell className="text-right" onClick={(e) => e.stopPropagation()}>
      <Button
        type="button"
        variant="outline"
        size="icon-sm"
        aria-label={`Download torrent for ${title}`}
        title={gone ? "The site no longer has this torrent." : "Download torrent"}
        busy={busy}
        disabled={gone || busy}
        // Keep existing focus on a 404 without adding unavailable rows to the Tab order.
        focusableWhenDisabled={busy || gone}
        tabIndex={gone ? -1 : undefined}
        onClick={(e) => {
          e.stopPropagation()
          onDownload(id, title)
        }}
      >
        {busy ? null : <DownloadSimpleIcon aria-hidden weight="duotone" />}
      </Button>
    </Cell>
  )
}

export function TorrentDownloadFeedback({
  pending,
  errors,
  onDismiss,
}: {
  pending: number
  errors: ReadonlyMap<number, TorrentDownloadError>
  onDismiss: (id: number) => void
}) {
  return (
    <>
      <div role="status" className={pending > 0 ? "shrink-0 px-6 py-2 text-sm text-ink-muted" : undefined}>
        {pending > 0 ? `Waiting for the site. ${plural(pending, "download")} pending within its request gap.` : null}
      </div>
      {Array.from(errors, ([id, error]) => (
        <HealthBanner
          key={id}
          role="alert"
          status="fail"
          className="my-2 shrink-0"
          actions={
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={(e) => {
                e.currentTarget.closest("main")?.focus()
                onDismiss(id)
              }}
            >
              Dismiss
            </Button>
          }
        >
          <span className="font-semibold">{error.title}</span>: {error.message}
        </HealthBanner>
      ))}
    </>
  )
}
