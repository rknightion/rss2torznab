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
| `sonarr.umbrella_series` | none | positive TVDB ids of umbrella series (episodes are separate programmes, season = year); needs `sonarr.url`. Their episodes are read at each refresh, releases are matched to an episode by air date (one day before to two days after) and at least two thirds of their name words in the episode title, and matches are served as `<Series.Name>.SxxEyy` with the series' tvdbid, in RSS and to tvsearch by tvdbid, title or alias | |
| `otlp.endpoint` | off | OTLP/HTTP base URL; `/v1/metrics` is appended | |
| `otlp.instance_id`, `otlp.token` | | basic auth; set both or neither | token |
| `backup.keep` | `7` | daily `VACUUM INTO` snapshots kept | |

## Metrics

Exported over OTLP when `otlp.endpoint` is set (Prometheus-style names shown):
`rss2torznab_polls_total`, `rss2torznab_items_total`, `rss2torznab_gaps_total`,
`rss2torznab_feed_window`, `rss2torznab_feed_last_success_age`, `rss2torznab_tracker_requests_total`,
`rss2torznab_gate_blocked`, `rss2torznab_torznab_queries_total`, `rss2torznab_downloads_total`,
`rss2torznab_releases`, `rss2torznab_catalogue_series`, `rss2torznab_normalise_fallback_total`,
`rss2torznab_normalise_defaulted_total`.
