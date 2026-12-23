---
description: Every rss2torznab configuration key with its default and rule, how environment variables and secret files override the YAML file, and the request-rate floors.
kind: reference
reader: operator
---

# Configuration

rss2torznab reads one YAML file. This page lists every key with its default and rule, and explains how environment variables override the file. For a worked starting point, copy [examples/config.example.yaml](https://github.com/rknightion/rss2torznab/blob/main/examples/config.example.yaml) and follow [Getting started](getting-started.md).

## How configuration is read

The file is found by `--config`, then `RSS2TORZNAB_CONFIG`, then `/config/config.yaml`. It is read once at start, so change it and restart.

Scalar keys can be overridden by environment variables named `RSS2TORZNAB_` plus the key path in upper case, with `__` between levels: `site.min_gap` is `RSS2TORZNAB_SITE__MIN_GAP`. Durations are written as in the file (`10s`, `2h`). List keys, and `feeds`, cannot be overridden: setting an environment variable for one stops start-up with an error.

Secret keys also accept `<VAR>_FILE`, a path whose trimmed contents are the value. `RSS2TORZNAB_API_KEY_FILE=/run/secrets/api_key` reads the API key from that file, and the file wins over `RSS2TORZNAB_API_KEY`. The secret keys are marked in the tables below. The service replaces every secret with `[redacted]` in its logs, and the [Settings page](web-interface.md#settings) shows only whether each is set.

A value below a floor, or a required key that is missing, stops start-up with an error that names the key. A key that the schema does not know is ignored without an error.

## Server

| Key | Default | Rule | Secret |
| --- | --- | --- | --- |
| `listen` | `:8080` | The address the HTTP server listens on. | |
| `public_url` | required | An absolute http(s) URL that Prowlarr uses to reach this service. Every link in a result starts with it. | |
| `data_dir` | `/data` | Holds `rss2torznab.db` and `backups/`. | |
| `api_key` | required | At least 32 characters. Used by Torznab clients and for web sign-in. | yes |
| `log_level` | `info` | `debug`, `info`, `warn` or `error`. | |
| `backup.keep` | `7` | At least 1. Daily snapshots kept. See [Operations](operations.md#data-and-backups). | |

## Site

| Key | Default | Rule | Secret |
| --- | --- | --- | --- |
| `site.adapter` | `unit3d` | The only adapter is `unit3d`. | |
| `site.base_url` | required | An https URL. | |
| `site.rss_key` | required | The key in your site's RSS address. | yes |
| `site.user_agent` | `rss2torznab/<version>` | Sent to the site with every request. | |
| `site.min_gap` | `10s` | At least `2s`. The least time between any two requests to the site. | |
| `site.release_group` | required | Letters and digits only. Appended to every rendered title. | |
| `site.title_strip` | none | Regular expressions (Go syntax) removed from every raw title before it is parsed, wherever they match. Start one with `^` to remove it only from the start. | |
| `site.country_tags` | none | Country codes read from brackets, such as `[AU]`. Matching ignores case. | |
| `site.daily_categories` | none | Site category names whose dated titles are daily episodes. Matching ignores case. | |
| `site.part_as_episode` | `false` | Render `Part N` with no season as `S01EN`. | |
| `site.flag_labels` | `unknown` | `unknown`, `trusted` or `swapped`. How to read the feed's freeleech and double-upload labels. `unknown` ignores them. `trusted` reads them as written. `swapped` swaps the two, for a site that labels them the wrong way round. Items report `downloadvolumefactor` and `uploadvolumefactor` only for `trusted` and `swapped`. | |
| `site.categories` | required | A list of `{id, name}`: each category name as the feed writes it, with a numeric id. | |
| `site.exclude_categories` | none | Category ids that are never served. | |
| `site.types` | required | A list of `{name, category, pack}`: each site type as the feed writes it, mapped to the Torznab category `5030` (SD), `5040` (HD) or `5045` (UHD). Names must be unique. `pack: true` (default `false`) marks a type that holds season packs. A type that is not listed is never served. | |

[How titles are normalised](title-normalisation.md#settings-that-change-the-result) explains what the title settings do.

## Feeds

`feeds` is a required list with at least one entry. Each entry has these keys.

| Key | Default | Rule |
| --- | --- | --- |
| `name` | required | Unique. Used in logs, metrics and the web interface. With `sonarr.url` set it cannot be `sonarr_catalogue`, which names the catalogue refresh in metrics. |
| `id` | required | A positive whole number: the feed id in your site's RSS address. |
| `interval` | `2h` | At least `30m`. About how often the feed is polled. |
| `jitter` | `10m` | Each poll is moved earlier or later by up to this much. `interval` minus `jitter` must stay at least `30m`. `0s` turns jitter off. |

## Torznab and downloads

| Key | Default | Rule |
| --- | --- | --- |
| `torznab.seeders` | `1` | 0 or more. Reported for feed items, which carry no seeder count. |
| `torznab.peers` | `1` | 0 or more. Reported for feed items. |
| `download.wait_max` | `70s` | Above `0s` and at most `70s`. The longest a download waits for its turn at the site gate. If its turn is further away, the download is answered 429. |
| `download.fetch_timeout` | `20s` | Above `0s` and at most `20s`. The time allowed for one torrent request to the site. |

## Sonarr catalogue

The catalogue is off until `sonarr.url` is set. [Connect Prowlarr and Sonarr](connecting-prowlarr-and-sonarr.md#connect-sonarr-as-a-catalogue) explains what it does.

| Key | Default | Rule | Secret |
| --- | --- | --- | --- |
| `sonarr.url` | off | An absolute http(s) URL. Setting it turns the catalogue on. | |
| `sonarr.api_key` | none | Required with `sonarr.url`. | yes |
| `sonarr.refresh` | `6h` | At least `1h`. | |
| `sonarr.umbrella_series` | none | A list of positive TVDB ids. Needs `sonarr.url`. See [Umbrella series](connecting-prowlarr-and-sonarr.md#umbrella-series). | |

## qBittorrent renaming

Renaming is off until `qbittorrent.url` is set. [Renaming grabs in qBittorrent](connecting-prowlarr-and-sonarr.md#renaming-grabs-in-qbittorrent) explains what it does.

| Key | Default | Rule | Secret |
| --- | --- | --- | --- |
| `qbittorrent.url` | off | An absolute http(s) URL. Setting it turns renaming on. | |
| `qbittorrent.category` | none | Required with `qbittorrent.url`. The category Sonarr uses. Torrents outside it are never touched. | |
| `qbittorrent.username` | none | Set it with `qbittorrent.password`, or set neither when qBittorrent trusts this address. | |
| `qbittorrent.password` | none | Set it with `qbittorrent.username`. | yes |
| `qbittorrent.keep_seeding` | `false` | Also lift qBittorrent's global inactive-seeding limit from each grab, renamed or not. Its other limits are kept. | |

## Telemetry

| Key | Default | Rule | Secret |
| --- | --- | --- | --- |
| `otlp.endpoint` | off | An absolute http(s) OTLP/HTTP base URL. `/v1/metrics` and `/v1/traces` are appended. | |
| `otlp.instance_id` | none | The basic-auth user name. Set it with `otlp.token`, or set neither. | |
| `otlp.token` | none | The basic-auth password. Set it with `otlp.instance_id`. | yes |

Metrics and traces are exported over OTLP/HTTP when `otlp.endpoint` is set; logs stay on standard output as JSON, and a line logged inside a span carries its `trace_id` and `span_id`. The metrics, spans and attributes are listed in [Telemetry](telemetry.md), which is generated from the Weaver registry in `telemetry/registry`. The Go runtime metrics (`go.*`) and the HTTP server metrics and spans (`http.server.*`, from otelhttp) follow the OpenTelemetry semantic conventions.
