import * as React from "react"

import { Mark } from "@/app"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { ApiError, postJSON } from "@/lib/api"

export function SignInPage({ onSignedIn }: { onSignedIn: () => void }) {
  const [key, setKey] = React.useState("")
  const [error, setError] = React.useState("")
  const [busy, setBusy] = React.useState(false)

  React.useEffect(() => {
    document.title = "Sign in · rss2torznab"
  }, [])

  const submit = async (e: React.SyntheticEvent) => {
    e.preventDefault()
    if (busy) return
    setBusy(true)
    setError("")
    try {
      await postJSON("login", { api_key: key.trim() })
      onSignedIn()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "The server could not be reached. Try again.")
      setBusy(false)
    }
  }

  return (
    <main className="flex h-screen flex-col items-center justify-center bg-canvas px-6">
      <form onSubmit={submit} className="flex w-full max-w-80 flex-col gap-4">
        <div className="flex items-center gap-2">
          <Mark />
          <h1 className="text-lg font-semibold">rss2torznab</h1>
        </div>
        <div className="flex flex-col gap-2">
          <Label htmlFor="api-key">API key</Label>
          <Input
            id="api-key"
            type="password"
            autoComplete="current-password"
            autoFocus
            required
            className="font-mono"
            value={key}
            aria-invalid={error ? true : undefined}
            aria-describedby={error ? "api-key-error" : "api-key-help"}
            onChange={(e) => setKey(e.target.value)}
          />
          {error ? (
            <p id="api-key-error" role="alert" className="text-sm text-fail">
              {error}
            </p>
          ) : (
            <p id="api-key-help" className="text-sm text-ink-muted">
              Use the key your indexer manager uses, set as <span className="font-mono">api_key</span>.
            </p>
          )}
        </div>
        <Button type="submit" busy={busy}>
          {busy ? "Signing in" : "Sign in"}
        </Button>
      </form>
    </main>
  )
}
