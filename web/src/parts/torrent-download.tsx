import { DownloadSimpleIcon } from "@phosphor-icons/react"

import { HealthBanner } from "@/components/blocks/health-banner"
import { Button } from "@/components/ui/button"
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
  onDownload: (id: number) => void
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
        onClick={(e) => {
          e.stopPropagation()
          onDownload(id)
        }}
      >
        {busy ? null : <DownloadSimpleIcon aria-hidden weight="duotone" />}
      </Button>
    </Cell>
  )
}

export function TorrentDownloadAlert({
  error,
  onDismiss,
  className,
}: {
  error: string
  onDismiss: () => void
  className?: string
}) {
  if (!error) return null
  return (
    <HealthBanner
      role="alert"
      status="fail"
      className={className}
      actions={
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={(e) => {
            e.currentTarget.closest("main")?.focus()
            onDismiss()
          }}
        >
          Dismiss
        </Button>
      }
    >
      {error}
    </HealthBanner>
  )
}
