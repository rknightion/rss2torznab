# rss2torznab - Self-hosted RSS-to-Torznab indexer for Prowlarr and Sonarr

[![CI](https://github.com/rknightion/rss2torznab/actions/workflows/ci.yml/badge.svg)](https://github.com/rknightion/rss2torznab/actions/workflows/ci.yml)
[![Container image](https://github.com/rknightion/rss2torznab/actions/workflows/publish.yml/badge.svg)](https://github.com/rknightion/rss2torznab/pkgs/container/rss2torznab)
[![Go](https://img.shields.io/github/go-mod/go-version/rknightion/rss2torznab)](go.mod)
[![Licence: MIT](https://img.shields.io/github/license/rknightion/rss2torznab)](LICENSE)

A small self-hosted Go and SQLite cache that turns a private tracker's RSS feed into a searchable
[Torznab](https://torznab.github.io/spec-1.3-draft/) indexer for Prowlarr and Sonarr, with scene
title normalisation, an embedded web interface, optional qBittorrent grab renaming and
OpenTelemetry telemetry.

Some private trackers allow automation only through a per-user RSS feed, and only at a slow polling
rate. RSS on its own forgets everything once it scrolls off the feed, offers no search, and often
carries titles Sonarr cannot rank or import. rss2torznab is the only component that talks to the
tracker: it polls the feed slowly, keeps every item in SQLite, rewrites titles into scene-style
names, and answers Torznab queries from its own store. Prowlarr adds it as a Generic Torznab
indexer.

It ships with a UNIT3D feed adapter (site-specific categories, types and title rules live in your
config file). It does not crawl list, detail or search pages, and it does not call a tracker API.

Full documentation is published at [m7kni.io/rss2torznab](https://m7kni.io/rss2torznab/).

## How it works

```mermaid
flowchart LR
    tracker["Tracker RSS feed"]

    subgraph r2t["rss2torznab (Go + SQLite)"]
        gate["Rate-limited gate (30m poll floor, 2s gap)"]
        store["SQLite store and title normaliser"]
        api["Torznab API and web UI"]
    end

    arr["Prowlarr and Sonarr"]
    qbit["qBittorrent (optional)"]
    otlp["OTLP endpoint (optional)"]

    tracker -->|"Slow poll and proxied grabs"| gate
    gate --> store
    store --> api
    api <-->|"Torznab search and grab"| arr
    arr -.->|"Optional TVDB catalogue"| store
    api -.->|"Optional grab rename"| qbit
    api -.->|"Optional metrics and traces"| otlp
```

## Quick start

Use [Getting started](docs/getting-started.md) for the Docker network, writable data directory
and feed settings required by the example Compose file. Multi-arch signed distroless images are published to
`ghcr.io/rknightion/rss2torznab:main`.

1. Copy [examples/compose.yml](examples/compose.yml) to `compose.yml` and
   [examples/config.example.yaml](examples/config.example.yaml) to `config/config.yaml`, then fill in
   your site's categories and types as they appear in its feed.
2. Put secrets in `.env` (mode `600`): `RSS2TORZNAB_API_KEY` (32+ characters) and
   `RSS2TORZNAB_SITE__RSS_KEY`.
3. Start the container:

   ```sh
   docker compose up -d
   ```

   The first poll happens 2 to 10 minutes after start.
4. Look for `feed polled` in the container logs before adding the indexer. In Prowlarr, add
   a **Generic Torznab** indexer with URL `http://rss2torznab:8080`, API path `/api` and your API key.
   Follow [Connect Prowlarr and Sonarr](docs/connecting-prowlarr-and-sonarr.md) to finish setup.

## What it does

- **Polls slowly and politely.** One request per feed per interval (default 2 hours, floor 30 minutes,
  jittered), at least `min_gap` between any two requests to the site (default 10 s, floor 2 s), with
  persisted schedules so a restart or crash loop never polls early. 429, Cloudflare challenges and
  block pages back off every request; transient errors back off only the next poll. Redirects are
  never followed and no cookies are sent.
- **Remembers.** Every feed item is stored once in SQLite, keyed by the site's torrent id, with daily
  `VACUUM INTO` backups. Gaps (a poll that could not have overlapped the previous one) are recorded
  with the missing id range.
- **Normalises titles.** House-style titles such as `Show S02E03 (29 Nov 2026) [1080p mp4 subs]` are
  rendered as `Show.S02E03.1080p.HDTV.h264-GROUP`, with daily, season-pack and one-off forms.
- **Searches.** Text, season/episode, daily (`season=YYYY&ep=MM/DD`) and, with the optional Sonarr
  catalogue, TVDB id and umbrella-series air-date searches. Matching is by whole words; catalogue
  matching is exact.
- **Proxies downloads.** Grabs go through the cache, under the same request spacing, so the site key
  never leaves the host. Duplicate grabs share one request.
- **Renames grabs in qBittorrent (optional).** Renames each torrent Sonarr grabs in the configured
  category to the scene title it was served under, so Sonarr imports it cleanly, and can optionally
  lift the global inactive-seeding limit. It never adds, stops, moves or deletes torrents.
- **Has a web interface.** Feed and request status, every stored release and the titles made from it,
  a search that shows what a Torznab client would be given, the Sonarr catalogue, gaps, imports,
  backups and settings. It is read-only apart from downloading a torrent.
- **Imports history.** `rss2torznab import` loads JSONL or CSV files (see
  [docs/import-format.md](docs/import-format.md)). It never contacts the site.
- **Exports OpenTelemetry telemetry (optional).** Sends schema-first metrics and traces over
  OTLP/HTTP and writes JSON logs with trace correlation to stdout (see
  [docs/telemetry.md](docs/telemetry.md)). Tracker requests never record URLs or error text and never
  inject trace headers.

## Web interface

Open the server's address in a browser (uncomment `ports` in the compose file, or put it behind a
reverse proxy) and sign in with `api_key`. Use HTTPS outside a trusted network: over plain HTTP the
key is sent in the clear when you sign in. The interface is read-only apart from **Download
torrent**, which uses the same spacing and blocks as any other grab. See
[Web interface](docs/web-interface.md) for each page.

## Commands

| Command | Purpose |
|---|---|
| `serve` (default) | Poll, store and serve Torznab on `listen` |
| `import <file>` | Import JSONL or CSV history |
| `export --since 7d` | Write recent titles as TSV, for checking parse rates |
| `normalise` | Read TSV titles on stdin, write rendered forms |
| `healthcheck` | Exit 0 when `/health` answers 200 (used by the image) |
| `version` | Print the version |

## Documentation

The pages below are published at [m7kni.io/rss2torznab](https://m7kni.io/rss2torznab/).

- [Getting started](docs/getting-started.md) - install the container, write the configuration and check the first poll.
- [Connect Prowlarr and Sonarr](docs/connecting-prowlarr-and-sonarr.md) - the indexer, the Sonarr catalogue and qBittorrent renaming.
- [How titles are normalised](docs/title-normalisation.md) - from house-style titles to scene-style names.
- [Web interface](docs/web-interface.md) - what each page shows.
- [Operations](docs/operations.md) and [Troubleshooting](docs/troubleshooting.md) - running the service and fixing problems.
- [Configuration](docs/configuration.md) - YAML keys, environment overrides, rate-limit floors and optional integrations.
- [Torznab API](docs/torznab-api.md) - endpoints, parameters, replies and the health report.
- [Import format](docs/import-format.md) - JSONL and CSV schemas for offline history imports.
- [Telemetry](docs/telemetry.md) - Weaver-generated OpenTelemetry metrics, spans and attributes.

## Development

`just test`, `just lint`, `just vuln`, `just build`, `just image`. The web interface is in [web](web) and
needs Node: `just web-check`, `just web-build`, `just web-dev`. A binary built with plain `go build` has
no interface until `just web-build` has run. See [AGENTS.md](AGENTS.md) for the rules.

## Licence

MIT.
