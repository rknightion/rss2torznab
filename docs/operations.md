---
description: Run rss2torznab day to day - the command line, how requests to the site are limited, backups and restore, logs, health checks and what to monitor.
kind: guide
reader: operator
---

# Operations

This page covers running rss2torznab after the first install: the commands, how the service limits its requests to the site, backups, logs and monitoring. For a symptom, go to [Troubleshooting](troubleshooting.md).

## Commands

The container's entry point is the `rss2torznab` binary at `/rss2torznab`, and its default command is `serve`. Run another command with `docker compose exec rss2torznab /rss2torznab <command>`. The commands `serve`, `import`, `export` and `normalise` read the configuration from `--config`, then `RSS2TORZNAB_CONFIG`, then `/config/config.yaml`.

| Command | What it does |
| --- | --- |
| `serve` | Polls the feeds, stores items and serves Torznab and the web interface on `listen`. It is the default when you give no command. |
| `import <file>` | Backfills the store from a JSONL or CSV file. Flags: `--format jsonl\|csv`, `--batch <rows>`. It never contacts the site. See [Import format](import-format.md). |
| `export --since <window>` | Writes the releases first seen in the window as tab-separated values. `--since` is required and takes a duration such as `36h` or `7d`. |
| `normalise` | Reads tab-separated titles on standard input and writes their rendered forms. See [How titles are normalised](title-normalisation.md#check-the-result). |
| `healthcheck` | Exits 0 when `/health` answers 200 and 1 otherwise. Flags: `--listen <address>`, `--config <file>`. |
| `version` | Prints `rss2torznab <version> (commit <commit>, built <date>)`. |

`healthcheck` finds the address from `--listen`, then `RSS2TORZNAB_LISTEN`, then `listen` in the configuration file, then `:8080`. It needs no secrets. The image runs it every 30 seconds as its Docker health check.

A command that the binary does not know exits with status 2 and a list of the commands it does know. A configuration error exits with status 1.

## Start, stop and change configuration

The service reads its configuration once, at start. Change the file or the environment, then restart the container. On `SIGTERM` or `SIGINT`, it stops accepting requests, abandons downloads still waiting at the site gate, gives in-flight HTTP requests, polls and started torrent downloads up to 10 seconds to finish, stops qBittorrent rename watches (up to 2 seconds per active request), and flushes telemetry (up to 5 seconds) before closing the store and exiting.

The worst-case stop takes about 17 seconds (10 seconds grace for HTTP, polls and in-flight downloads running together, up to 2 seconds for qBittorrent, and up to 5 seconds for telemetry), above Docker's 10-second default. Set `stop_grace_period: 30s` in Compose (as in `examples/compose.yml`) so Docker does not send `SIGKILL` before the store closes.

Restarting never causes an early poll. The schedule and the gate state are kept in the database, so the first poll after a restart waits for the persisted next-poll time.

## How requests to the site are limited

Every request to the site goes through one gate. A feed poll and a torrent download share it. Nothing else in the service sends a request to the site.

- **Spacing.** Requests start at least `site.min_gap` apart (default `10s`, floor `2s`), in the order they arrive. The time of the last request is saved before it is sent, so a crash or a restart does not forget it.
- **Poll schedule.** Each feed is polled about every `interval` (default `2h`, floor `30m`), plus or minus a random amount up to `jitter` (default `10m`), and never sooner than 30 minutes after the last attempt. If the feed's reply names a longer `ttl`, that is used instead of `interval`. With several feeds, the first polls are staggered across the interval. After a start the first poll is 2 to 10 minutes later at the earliest, and never before the persisted schedule allows.
- **Saved before sent.** The attempt and the next poll time are saved before the request goes out, so a crash during a request cannot cause an early re-poll.
- **No redirects, no cookies.** A redirect is treated as a block page. Requests carry the `site.user_agent` header and no trace headers, so the site sees a plain feed reader. A poll times out after 30 seconds, and a torrent download after `download.fetch_timeout`.

The gate classifies each reply and acts on it.

| Reply | Class | What the gate does |
| --- | --- | --- |
| A good feed or a valid torrent | `ok` | Nothing. A run of failures ends. |
| A redirect, a 200 that is not the expected feed or torrent, or a body that is too large | `block_page` | Blocks every request with a backoff. |
| A Cloudflare challenge or block | `challenge` | Blocks every request with a backoff. |
| 429 | `rate_limited` | Blocks every request for the `Retry-After` time, at least 1 minute and at most 24 hours, or 1 hour when there is none. |
| Any other 4xx, or a Cloudflare 403 with no challenge | `error` | Blocks every request with a backoff. |
| A feed 401, 404 or 410, or a 403 from a site that is not Cloudflare | `auth_failed` | Stops every request until you change `site.base_url` or the RSS key and restart. |
| 5xx, a timeout or a connection error | `transient` | Nothing for the gate. A feed poll backs off on its own. |
| A torrent 404 or 410 | `gone` | The release is marked gone. Nothing for the gate. |
| A torrent 401, or a 403 from a site that is not Cloudflare | `refused` | The torrent is answered 404 for an hour. Three different refusals in a row block every request with a backoff. |

The backoff after the n-th failure in a row lasts a random time between half of `d` and `d`, where `d` is 30 minutes doubled for each earlier failure, up to 6 hours: 15 to 30 minutes, then 30 to 60 minutes, 1 to 2 hours, 2 to 4 hours, and 3 to 6 hours from the fifth failure on. A good reply resets the count.

A failed poll is retried at the later of the end of any block and its attempt time plus the longer of 30 minutes and the backoff for that feed's failures in a row. While the gate is blocked, searches still work, because they read the store. Downloads get a 429 with a `Retry-After` header.

!!! note "A refused RSS key stops everything"
    When the gate latches on `auth_failed`, no request leaves until you set a working key and restart. The latch is saved, so a restart without a change does not clear it. Stored releases are still served.

## Gaps

The UNIT3D feed holds the 50 newest uploads. If more than 50 uploads arrive between two polls, the next reply does not overlap the previous one and some releases are missed. The service detects this when a full reply shares no item with the one before it. It records a gap with the ids on either side, logs a warning, counts it in `rss2torznab.gaps` and shows it on the [Activity page](web-interface.md#activity). The missing ids are a likely range, not a certainty.

If gaps appear regularly, shorten `feeds[].interval`, which cannot go below 30 minutes. You can backfill what was missed from your own records with an [import](import-format.md).

## Data and backups

`data_dir` (default `/data`) holds the SQLite database `rss2torznab.db`, which is in WAL mode and so has `rss2torznab.db-wal` and `rss2torznab.db-shm` beside it while the service runs, and a `backups` directory. The directory must be writable by the container user.

A daily snapshot is made with `VACUUM INTO` and written to `backups/rss2torznab-YYYYMMDD.db`, where the date is in UTC. The service writes one when it starts if today's does not exist, and checks again every hour. It writes the snapshot under a temporary name and renames it when complete. It then removes the oldest snapshots beyond `backup.keep` (default `7`). The [Activity page](web-interface.md#activity) lists them.

To restore, stop the service, delete `rss2torznab.db-wal` and `rss2torznab.db-shm` if they exist, copy the snapshot over `rss2torznab.db`, and start the service again. A snapshot is a copy of the whole database, so it also holds the feed schedule, the gate state and the import history. Back up the `backups` directory to somewhere else as well, because it sits beside the database it protects.

## Logs

The service writes JSON logs to standard output, one object per line, at the level in `log_level`. Every configured secret is replaced with `[redacted]` wherever it appears, and so are the user-info and the query string of any URL. When telemetry is on, a line written inside a span carries `trace_id` and `span_id`. A tracker request is logged by purpose, reply class, status and duration only, never with its address or any error text, because those can contain the RSS key.

These messages are the ones you will look for.

| Message | When |
| --- | --- |
| `rss2torznab started` | The server is listening. |
| `feed polled` | A poll succeeded, with `items`, `new` and `window_hours`. |
| `feed poll failed` | A poll failed, with `result`, `failures` and `next_poll_at`. |
| `possible gap: this poll shares no item with the previous one` | A [gap](#gaps) was recorded. |
| `tracker rejected the credentials; all requests stop until the config changes` | The gate latched on `auth_failed`. |
| `tracker request` | Each request to the site, with `purpose`, `class`, `status` and `duration`. |
| `catalogue refreshed` and `catalogue refresh failed` | A Sonarr catalogue refresh ended. |
| `torrent rename ended` | A qBittorrent rename ended, with `result`. |
| `backup written` and `backup failed` | A daily snapshot ended. |
| `search keys re-derived` | Stored search keys were rewritten after a rule or setting change. |

## Monitoring

Set `otlp.endpoint` to send metrics and traces over OTLP/HTTP. Metrics are pushed every 60 seconds. The `/v1/metrics` and `/v1/traces` paths are added to the endpoint, and the service name is `rss2torznab`. [Telemetry](telemetry.md) lists every metric, span and attribute, and [Configuration](configuration.md#telemetry) lists the keys.

These signals say most about the health of the service:

- `io.m7kni.exporter.collector.last_success.timestamp` falls more than a few intervals behind the clock when a feed or the catalogue has stopped succeeding. `io.m7kni.exporter.collector.name` is the feed name, or `sonarr_catalogue`. A feed with no series has never succeeded.
- `io.m7kni.exporter.collector.errors` counts failures by `error.type`, and `io.m7kni.exporter.collector.duration` times every collection.
- `rss2torznab.gate.blocked` is above 0 while the site gate is blocked.
- `rss2torznab.polls` by `rss2torznab.poll.result` shows the cause of failed polls, and `rss2torznab.gaps` counts gaps.
- `rss2torznab.downloads` by `rss2torznab.download.result` shows how grabs end.
- `rss2torznab.releases.unplaced` shows how many stored releases the normaliser could not place.

The container health check and `/health` answer 200 even when a feed is stale or the gate is blocked, on purpose. Alert on the last success time and the gate state instead.
