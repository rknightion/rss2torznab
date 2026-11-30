# Configuration

One YAML file, found by `--config`, then `RSS2TORZNAB_CONFIG`, then `/config/config.yaml`.

Scalar keys can be overridden by environment variables named `RSS2TORZNAB_` plus the key path in upper
case, with `__` between levels: `site.min_gap` is `RSS2TORZNAB_SITE__MIN_GAP`. List keys cannot be
overridden. Secret keys also accept `<VAR>_FILE`, a path whose trimmed contents are the value.

A value below a floor stops start-up with an error naming the key.

| Key | Default | Rule | Secret |
|---|---|---|---|
| `listen` | `:8080` | | |
| `public_url` | required | absolute http(s) URL Prowlarr uses to reach this service | |
| `data_dir` | `/data` | holds `rss2torznab.db` and `backups/` | |
| `api_key` | required | at least 32 characters | yes |
| `log_level` | `info` | debug, info, warn, error | |
| `site.adapter` | `unit3d` | | |
| `site.base_url` | required | https URL | |
| `site.rss_key` | required | | yes |
| `site.user_agent` | `rss2torznab/<version>` | | |
| `site.min_gap` | `10s` | at least `2s` | |
| `site.release_group` | required | letters and digits | |
| `site.title_strip` | none | regular expressions removed from titles | |
| `site.country_tags` | none | country codes recognised in brackets | |
| `site.daily_categories` | none | site categories whose dated titles are daily episodes | |
| `site.part_as_episode` | `false` | render "Part N" as S01EN | |
| `site.flag_labels` | `unknown` | unknown, trusted or swapped | |
| `site.categories` | required | `{id, name}` as named in the feed | |
| `site.exclude_categories` | none | site category ids never served | |
| `site.types` | required | `{name, category, pack}`, category 5030, 5040 or 5045; `pack: true` (default false) marks a season-pack type | |
| `feeds` | required | `{name, id, interval (2h, at least 30m), jitter (10m)}` | |
| `torznab.seeders`, `torznab.peers` | `1` | reported for feed items | |
| `download.wait_max` | `70s` | at most `70s` | |
| `download.fetch_timeout` | `20s` | at most `20s` | |
| `sonarr.url` | off | enables the catalogue | |
| `sonarr.api_key` | | required with `sonarr.url` | yes |
| `sonarr.refresh` | `6h` | at least `1h` | |
| `sonarr.umbrella_series` | none | positive TVDB ids of umbrella series (episodes are separate programmes, or TVDB numbers them differently from the broadcaster); needs `sonarr.url`. Their episodes are read at each refresh and releases are matched to an episode by air date (one day before to two days after) and at least two thirds of their name words in the episode title. A release named after the series itself (`Series - Title`, `Series: Title`, `Series S11E01`) is matched to that series alone, by its exact air date or by date and title; its own season and episode numbers and season packs are never served, because Sonarr would read them as other episodes. A programme listed by two umbrella series is served as both. Matches are served as `<Series.Name>.SxxEyy`, under Sonarr's scene numbers for an episode that has them, with the series' tvdbid, in RSS and to tvsearch by tvdbid, title or alias | |
| `qbittorrent.url` | off | renames each torrent Sonarr grabs, in qBittorrent, to the title it was served under, so Sonarr imports it as the episode it chose. The display name changes for every rendered title except a one-off. In a torrent with exactly one video, that file takes the title too and every file moves into `r2t-<release id>/`; a season pack's files are left alone. The infohash and seeding are unaffected. The grab must reach qBittorrent within 10 minutes; a restart in between loses the rename | |
| `qbittorrent.username`, `qbittorrent.password` | none | set both, or neither when qBittorrent trusts this address | password |
| `qbittorrent.category` | | required with `qbittorrent.url`: the category Sonarr uses. Torrents outside it are never touched | |
| `qbittorrent.keep_seeding` | `false` | also lift qBittorrent's global inactive-seeding limit from each grab, renamed or not, so it seeds for the time its indexer sets in Prowlarr. Its other limits are kept | |
| `otlp.endpoint` | off | OTLP/HTTP base URL; `/v1/metrics` and `/v1/traces` are appended | |
| `otlp.instance_id`, `otlp.token` | | basic auth; set both or neither | token |
| `backup.keep` | `7` | daily `VACUUM INTO` snapshots kept | |

## Telemetry

Metrics and traces are exported over OTLP/HTTP when `otlp.endpoint` is set; logs stay on stdout
as JSON, and a line logged inside a span carries its `trace_id` and `span_id`. The metrics, spans
and attributes are listed in [telemetry.md](telemetry.md), which is generated from the Weaver
registry in `telemetry/registry`. The Go runtime metrics (`go.*`) and the HTTP server metrics and
spans (`http.server.*`, from otelhttp) follow the OpenTelemetry semantic conventions.
