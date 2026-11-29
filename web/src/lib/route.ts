export interface Route {
  /** Path segments after "#/", decoded. */
  path: string[]
  params: URLSearchParams
}

export function parseHash(hash: string): Route {
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?", 2)
  const decode = (s: string) => {
    try {
      return decodeURIComponent(s)
    } catch {
      return s
    }
  }
  return { path: path.split("/").filter(Boolean).map(decode), params: new URLSearchParams(query) }
}

/** Builds a hash link, leaving out empty values so a default view has a clean address. */
export function link(path: string, params: Record<string, string | number | undefined> = {}): string {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") q.set(k, String(v))
  const s = q.toString()
  return `#/${path}${s ? "?" + s : ""}`
}

/** The current parameters with some replaced, as a link. Changing a filter starts again at page 1. */
export function withParams(path: string, current: URLSearchParams, changes: Record<string, string | number | undefined>): string {
  const all: Record<string, string | number | undefined> = Object.fromEntries(current)
  if (!("page" in changes)) delete all.page
  return link(path, { ...all, ...changes })
}
