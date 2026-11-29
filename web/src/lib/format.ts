const number = new Intl.NumberFormat("en-GB")

export const count = (n: number) => number.format(n)

/** "1 release", "1,248 releases". */
export function plural(n: number, one: string, many = one + "s"): string {
  return `${count(n)} ${n === 1 ? one : many}`
}

export function bytes(n: number): string {
  if (n <= 0) return "0 B"
  const units = ["B", "KiB", "MiB", "GiB", "TiB"]
  let i = 0
  let v = n
  // 1023.95 and up would print as "1024.0" of the smaller unit.
  while (v >= (i === 0 ? 1024 : 1023.95) && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`
}

/** A length of time in its two largest units: "45s", "4m", "2h 05m", "3d 04h". */
export function span(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000))
  const pad = (n: number) => String(n).padStart(2, "0")
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m`
  const h = Math.floor(m / 60)
  if (h < 24) return `${h}h ${pad(m % 60)}m`
  return `${count(Math.floor(h / 24))}d ${pad(h % 24)}h`
}

/** Relative time for lists: "4m ago", "in 1h 20m". */
export function relative(at: string | null | undefined, now: number): string {
  if (!at) return "never"
  const d = now - Date.parse(at)
  return d >= 0 ? `${span(d)} ago` : `in ${span(-d)}`
}

/** Absolute local time for detail views: "29 Nov 2026, 20:17:05". */
export function absolute(at: string | null | undefined): string {
  if (!at) return "never"
  return new Intl.DateTimeFormat("en-GB", { dateStyle: "medium", timeStyle: "medium" }).format(new Date(at))
}

export const clock = (ms: number) => new Intl.DateTimeFormat("en-GB", { timeStyle: "medium" }).format(new Date(ms))
