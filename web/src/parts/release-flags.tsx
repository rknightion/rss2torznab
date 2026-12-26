interface Flags {
  freeleech: boolean | null
  double_upload: boolean | null
  internal?: boolean | null
}

const MARKER = "shrink-0 rounded-sm bg-info-soft px-1.5 text-xs text-info"

export function ReleaseFlags({ flags }: { flags: Flags }) {
  return (
    <>
      {flags.internal ? <span className={MARKER}>Internal</span> : null}
      {flags.freeleech ? <span className={MARKER}>Freeleech</span> : null}
      {flags.double_upload ? <span className={MARKER}>Double upload</span> : null}
    </>
  )
}
