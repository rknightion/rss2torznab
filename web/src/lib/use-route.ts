import * as React from "react"

import { parseHash, type Route } from "@/lib/route"

const subscribe = (f: () => void) => {
  window.addEventListener("hashchange", f)
  return () => window.removeEventListener("hashchange", f)
}

export function useRoute(): Route {
  const hash = React.useSyncExternalStore(subscribe, () => window.location.hash)
  return React.useMemo(() => parseHash(hash), [hash])
}

export function navigate(to: string, replace = false) {
  if (replace) window.location.replace(to)
  else window.location.hash = to
}
