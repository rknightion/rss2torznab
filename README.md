# rss2torznab

A small self-hosted cache that turns a tracker's RSS feed into a searchable
[Torznab](https://torznab.github.io/spec-1.3-draft/) indexer for Prowlarr and Sonarr.

Some private trackers allow automation only through a per-user RSS feed, and only at a slow polling
rate. RSS on its own forgets everything once it scrolls off the feed, offers no search, and often
carries titles Sonarr cannot rank. rss2torznab is the only component that talks to the tracker: it
polls the feed slowly, keeps every item in SQLite, rewrites titles into scene-style names, and answers
Torznab queries from its own store. Prowlarr adds it as a Generic Torznab indexer.

## What it does

- **Polls slowly and politely.** One request per feed per interval (default 2 hours, floor 30 minutes,
  jittered), at least `min_gap` between any two requests to the site (default 10 s, floor 2 s), with
  persisted schedules so a restart or crash loop never polls early. 429, Cloudflare challenges and
  block pages back off every request; transient errors back off only the next poll. Redirects are
  never followed and no cookies are sent.
- **Remembers.** Every feed item is stored once, keyed by the site's torrent id. Gaps (a poll that
  could not have overlapped the previous one) are recorded with the missing id range.
- **Normalises titles.** House-style titles such as `Show S02E03 (29 Nov 2026) [1080p mp4 subs]` are
  rendered as `Show.S02E03.1080p.HDTV.h264-GROUP`, with daily, season-pack and one-off forms.
- **Searches.** Text, season/episode, daily (`season=YYYY&ep=MM/DD`) and, with the optional Sonarr
  catalogue, TVDB id searches. Matching is by whole words; catalogue matching is exact.
- **Proxies downloads.** Grabs go through the cache, under the same request spacing, so the site key
  never leaves the host. Duplicate grabs share one request.
- **Imports history.** `rss2torznab import` loads JSONL or CSV files (see [docs/import-format.md](docs/import-format.md)).
  It never contacts the site.

It does not crawl list, detail or search pages, and it does not call a tracker API.

## Quick start

1. Copy [examples/config.example.yaml](examples/config.example.yaml) to `config/config.yaml` and fill in
   your site's categories and types as they appear in its feed.
2. Put secrets in `.env` (mode 600): `RSS2TORZNAB_API_KEY` (32+ characters) and
   `RSS2TORZNAB_SITE__RSS_KEY`.
3. Start it with [examples/compose.yml](examples/compose.yml). The first poll happens 2 to 10 minutes
   after start.
4. Once `/health` shows a successful poll, add a Generic Torznab indexer in Prowlarr: URL
   `http://rss2torznab:8080`, API path `/api`, your API key.

## Commands

| Command | Purpose |
|---|---|
| `serve` (default) | Poll, store and serve Torznab on `listen` |
| `import <file>` | Import JSONL or CSV history |
| `export --since 7d` | Write recent titles as TSV, for checking parse rates |
| `normalise` | Read TSV titles on stdin, write rendered forms |
| `healthcheck` | Exit 0 when `/health` answers 200 (used by the image) |
| `version` | Print the version |

## Configuration

See [docs/configuration.md](docs/configuration.md).

## Development

`just test`, `just lint`, `just vuln`, `just build`, `just image`. See [AGENTS.md](AGENTS.md) for the rules.

## Licence

MIT.
