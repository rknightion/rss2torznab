# rss2torznab

A self-hosted cache that turns one tracker's RSS feed into a searchable Torznab indexer. It polls the
feed slowly, stores every item in SQLite, rewrites titles into scene-style names Sonarr parses, and
answers Torznab queries from the store. It is the only thing that sends requests to the tracker.

## Rules for changes

- `just` is the task surface: `just test`, `just lint`, `just build`, `just vuln`, `just image`.
  No Makefile and no `scripts/*.sh` runner.
- Land every change by pull request. The required checks are `ci-success` and `pr-metadata-success`.
- Every GitHub Action is pinned by commit SHA and must be on the fleet allowlist.
- **Nothing private in this repository.** No tracker name, host, feed id, key, passkey, cookie,
  username, private hostname or path, private issue number, or page captured from a logged-in
  site. Fixtures are synthetic: hosts are `*.example.invalid`, keys are `PLACEHOLDERKEY`.
  `just hygiene` checks the tree against a private pattern list kept outside the repository.
- **No code sends a request to a tracker except `internal/tracker`.** Every tracker request goes
  through its gate (minimum gap, persisted block-until, backoff). Never add a crawler, a detail-page
  fetch or an API call to a tracker.
- `internal/qbit` calls the configured qBittorrent and nothing else, only to read torrents in the
  configured category, rename them and, when configured, lift their inactive-seeding limit. It never adds, stops, moves between categories or deletes one.
- The request-rate floors (feed interval at least 30 minutes, request gap at least 2 seconds) are
  enforced in code and must stay enforced.
- Site-specific values (category map, title rules, release group) live in the deployment's config
  file, never in code or examples.
- The web interface is a React app in `web/`, served by `internal/webui` from an embedded build.
  Read `DESIGN.md` and the `design-system` skill before changing it. The files listed in
  `web/design-system.lock.json` are vendored: never edit them here (`just web-check` fails); change
  the design system, then run `just design-sync`. Colour comes from tokens only.
- Every `/ui/api` route except sign-in, sign-out and the session check goes in `private()`, so it
  needs a session. Settings are an allow-list and never show a secret. The interface never triggers
  a poll or any other tracker request except a torrent download through `ServeTorrent`.
- Telemetry is schema-first. Every custom metric and attribute is defined in the Weaver registry
  in `telemetry/registry`; code uses the generated names in `internal/telemetry/semconv`, never a
  string literal. Edit the registry, run `just semconv` (needs Docker) and commit the generated
  files; CI runs `just semconv-check`. Metric attributes stay bounded enums or configured names.
- Tracker requests are traced without the URL (it carries the RSS key), without error messages
  (they can quote it) and without injecting trace context: the site must see a plain feed reader.
  `TestSpansKeepTheURLAndTraceContextFromTheSite` guards this. Never wrap the tracker client in
  otelhttp.
