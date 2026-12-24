import * as React from "react"
import { BookOpenIcon, BroadcastIcon, ClockCounterClockwiseIcon, GaugeIcon, GearIcon, MagnifyingGlassIcon } from "@phosphor-icons/react"

import mark from "@/assets/mark.svg"
import { AppShell } from "@/components/blocks/app-shell"
import { HealthBanner } from "@/components/blocks/health-banner"
import { Button } from "@/components/ui/button"
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select"
import { postJSON, request, setSignedOutHandler, useApi, useNow, type Status } from "@/lib/api"
import { relative } from "@/lib/format"
import { link } from "@/lib/route"
import { useTheme, type ThemeChoice } from "@/lib/theme"
import { useRoute } from "@/lib/use-route"
import { ActivityPage } from "@/pages/activity"
import { CataloguePage } from "@/pages/catalogue"
import { OverviewPage } from "@/pages/overview"
import { ReleasePage } from "@/pages/release"
import { ReleasesPage } from "@/pages/releases"
import { SearchPage } from "@/pages/search"
import { SettingsPage } from "@/pages/settings"
import { SignInPage } from "@/pages/sign-in"
import { Message, TextLink } from "@/parts/parts"

const PRODUCT = "rss2torznab"

export function Mark() {
  // Inherit the text colour on both the sign-in page and the deep teal navigation.
  return <span aria-hidden className="size-5 bg-current" style={{ mask: `url("${mark}") center / contain no-repeat` }} />
}

export function App() {
  const [signedIn, setSignedIn] = React.useState<boolean | "unknown" | "unreachable">("unknown")
  const check = React.useCallback(() => {
    request("session")
      .then((r) => r.json())
      .then((s: { signed_in: boolean }) => setSignedIn(s.signed_in))
      .catch(() => setSignedIn("unreachable"))
  }, [])
  React.useEffect(() => {
    setSignedOutHandler(() => setSignedIn(false))
    check()
  }, [check])

  if (signedIn === "unknown") return null
  if (signedIn === "unreachable")
    return (
      <main className="flex h-screen flex-col items-center justify-center gap-4 bg-canvas px-6 text-center">
        <div className="flex items-center gap-2">
          <Mark />
          <h1 className="text-lg font-semibold">{PRODUCT}</h1>
        </div>
        <div role="alert" className="flex flex-col items-center gap-3 text-ink-muted">
          <p className="max-w-prose">The server could not be reached. Try again.</p>
          <Button variant="outline" onClick={check}>
            Try again
          </Button>
        </div>
      </main>
    )
  if (!signedIn) return <SignInPage onSignedIn={() => setSignedIn(true)} />
  return <Console onSignedOut={() => setSignedIn(false)} />
}

const PAGES = [
  { path: "", label: "Overview", icon: GaugeIcon },
  { path: "releases", label: "Releases", icon: BroadcastIcon },
  { path: "search", label: "Search", icon: MagnifyingGlassIcon },
  { path: "catalogue", label: "Catalogue", icon: BookOpenIcon },
  { path: "activity", label: "Activity", icon: ClockCounterClockwiseIcon },
  { path: "settings", label: "Settings", icon: GearIcon },
]

function Console({ onSignedOut }: { onSignedOut: () => void }) {
  const route = useRoute()
  const now = useNow()
  const status = useApi<Status>("status", 30_000)
  const [theme, setTheme] = useTheme()
  const [signOutError, setSignOutError] = React.useState("")
  const shellRef = React.useRef<HTMLDivElement>(null)
  const section = route.path[0] ?? ""
  const page = PAGES.find((p) => p.path === section)
  const title = page?.label ?? "Not found"
  const detail = section === "releases" ? route.path[1] : undefined
  const destination = route.path.join("/")
  const prevDestination = React.useRef(destination)

  React.useEffect(() => {
    document.title = `${detail ? `${detail} · ` : ""}${title} · ${PRODUCT}`
  }, [title, detail])

  React.useEffect(() => {
    if (prevDestination.current === destination) return
    prevDestination.current = destination
    shellRef.current?.querySelector<HTMLElement>("main")?.focus()
  }, [destination])

  const s = status.data
  const counts: Record<string, number | undefined> = { releases: s?.totals.releases, catalogue: s?.catalogue.on ? s.catalogue.series : undefined }
  const lastPoll = s?.feeds.map((f) => f.last_success_at).filter((t) => t !== null).sort().at(-1)

  const signOut = () => {
    setSignOutError("")
    // Without an answer the session may still stand, so the page stays signed in.
    postJSON("logout").then(onSignedOut, () => setSignOutError("Sign-out was not confirmed. You are still signed in."))
  }

  return (
    <AppShell
      ref={shellRef}
      mark={<Mark />}
      productName={PRODUCT}
      nav={PAGES.map((p) => ({
        label: p.label,
        href: link(p.path),
        icon: <p.icon aria-hidden weight="duotone" className="size-4" />,
        count: counts[p.path],
        active: p === page,
      }))}
      sidebarFooter={
        <>
          {/* The shell pads each direct child, so the select needs a row of its own to sit in. */}
          <div>
            <NativeSelect aria-label="Appearance" value={theme} onChange={(e) => setTheme(e.target.value as ThemeChoice)} className="w-full">
              <NativeSelectOption value="light">Light</NativeSelectOption>
              <NativeSelectOption value="dark">Dark</NativeSelectOption>
              <NativeSelectOption value="system">Match system</NativeSelectOption>
            </NativeSelect>
          </div>
          <div>
            <Button variant="ghost" size="sm" className="-ml-2.5 text-on-nav hover:bg-nav-selected hover:text-on-nav-selected" onClick={signOut}>
              Sign out
            </Button>
            {signOutError ? (
              <p role="alert" className="mt-2 rounded-sm bg-fail-soft px-2 py-1.5 text-xs font-medium text-fail">
                {signOutError}
              </p>
            ) : null}
          </div>
        </>
      }
      syncStatus={
        <>
          <div className="truncate" title={s?.version}>
            {s ? s.version : "connecting"}
          </div>
          <div>{status.error ? "not connected" : s ? `polled ${relative(lastPoll, now)}` : ""}</div>
        </>
      }
      title={title}
      context={detail}
      subheader={
        s?.alerts.length ? (
          <div role="status">
            {s.alerts.map((a) => (
              <HealthBanner key={a.text} status={a.status}>
                {a.text}
              </HealthBanner>
            ))}
          </div>
        ) : undefined
      }
    >
      <Page section={section} route={route} status={status} now={now} />
    </AppShell>
  )
}

function Page({
  section,
  route,
  status,
  now,
}: {
  section: string
  route: ReturnType<typeof useRoute>
  status: ReturnType<typeof useApi<Status>>
  now: number
}) {
  switch (section) {
    case "":
      return <OverviewPage status={status} now={now} />
    case "releases":
      return route.path[1] ? (
        <ReleasePage key={route.path[1]} id={route.path[1]} />
      ) : (
        <ReleasesPage params={route.params} totals={status.data?.totals} now={now} />
      )
    case "search":
      return <SearchPage params={route.params} now={now} />
    case "catalogue":
      return <CataloguePage params={route.params} now={now} />
    case "activity":
      return <ActivityPage params={route.params} now={now} />
    case "settings":
      return <SettingsPage />
    default:
      return (
        <Message>
          There is no page at this address. Go to the <TextLink href={link("")}>overview</TextLink>.
        </Message>
      )
  }
}
