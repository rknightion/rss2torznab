---
description: rss2torznab polls a tracker's RSS feed slowly, keeps every item in SQLite and serves it as a searchable Torznab indexer for Prowlarr and Sonarr.
---

# rss2torznab

rss2torznab is a self-hosted cache that turns one tracker's RSS feed into a searchable Torznab indexer for Prowlarr and Sonarr. This page says what it does, what it needs and where to read next.

## What it does

Some private trackers allow automation only through a per-user RSS feed, and only at a slow polling rate. RSS on its own forgets an item once it scrolls off the feed, offers no search, and often carries titles Sonarr cannot rank or import. rss2torznab fills those gaps:

- **Polls slowly.** It sends one request per feed per interval, spaced and persisted so that a restart never polls early. See [Operations](operations.md#how-requests-to-the-site-are-limited).
- **Remembers.** Every feed item is stored once in SQLite, keyed by the site's torrent id.
- **Normalises titles.** House-style titles are rewritten into scene-style names that Sonarr parses. See [How titles are normalised](title-normalisation.md).
- **Answers Torznab queries from its own store.** A search from Prowlarr or Sonarr never reaches the site. See [Connect Prowlarr and Sonarr](connecting-prowlarr-and-sonarr.md).
- **Proxies downloads.** A grab goes through the cache, under the same request spacing, so the site key never leaves the host.

rss2torznab is the only component that sends requests to the site. Only a feed poll and a torrent download do.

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

## What it does not do

- It does not crawl list, detail or search pages, and it does not call a tracker API.
- It does not follow redirects or send cookies to the site.
- It ships one feed adapter, for UNIT3D sites. Site-specific categories, types and title rules belong in your configuration file, not in the code.

## What you need

- A UNIT3D site that offers a per-user RSS feed. Its feed address has the form `<base_url>/rss/<feed id>.<rss key>`, which gives you the feed id and the RSS key.
- Docker, to run the signed multi-arch (`linux/amd64`, `linux/arm64`) image `ghcr.io/rknightion/rss2torznab:main`.
- Prowlarr or Sonarr to query the indexer.
- Optional: Sonarr's API key for the series catalogue, qBittorrent for grab renaming, and an OTLP endpoint for telemetry.

## Request limits

The floors below are enforced in code. A configuration value below a floor stops start-up with an error that names the key.

| Limit | Default | Floor |
| --- | --- | --- |
| Time between two polls of one feed (`feeds[].interval`) | `2h` | `30m` |
| Time between any two requests to the site (`site.min_gap`) | `10s` | `2s` |

## Where to go next

| Page | Read it to |
| --- | --- |
| [Getting started](getting-started.md) | Install the container, write the configuration and check the first poll. |
| [Connect Prowlarr and Sonarr](connecting-prowlarr-and-sonarr.md) | Add the indexer, enable the Sonarr catalogue and rename grabs in qBittorrent. |
| [How titles are normalised](title-normalisation.md) | See how a house-style title becomes a scene-style name, and how to check the result. |
| [Web interface](web-interface.md) | Read feed status, stored releases and settings in a browser. |
| [Operations](operations.md) | Run, back up and monitor the service. |
| [Troubleshooting](troubleshooting.md) | Match a symptom to a cause and a fix. |
| [Configuration](configuration.md) | Look up every key, default and rule. |
| [Torznab API](torznab-api.md) | Look up the endpoints, parameters and replies. |
| [Import format](import-format.md) | Backfill the store from a JSONL or CSV file. |
| [Telemetry](telemetry.md) | Look up the generated metrics, spans and attributes. |
