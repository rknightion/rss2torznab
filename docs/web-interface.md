---
description: Sign in to the rss2torznab web interface and read feed status, stored releases, parsed titles, the Sonarr catalogue, gaps, backups and the running settings.
kind: reference
reader: operator
---

# Web interface

rss2torznab serves a web interface from the same port as the Torznab API. It shows feed and request status, every stored release and the titles made from it, a search that shows what a Torznab client would be given, the Sonarr catalogue, gaps, imports, backups and the running settings. This page describes each part.

The interface reads the store and the configuration. The only thing in it that can send a request to the site is **Download torrent**, which uses the same request spacing and blocks as any other grab.

## Open and sign in

Open the server's address in a browser. The example Compose file publishes no port, so uncomment its `ports` entry or put the service behind a reverse proxy first. A path prefix that the proxy strips is fine, because the interface uses relative addresses.

Sign in with the value of `api_key`. A session lasts 30 days. It is kept in an HttpOnly cookie named `rss2torznab_session` with `SameSite=Strict`, and the cookie is marked `Secure` when the browser reached the service over HTTPS or the proxy sent `X-Forwarded-Proto: https`. A session survives a restart and ends for everyone when `api_key` changes.

!!! warning "Use HTTPS outside a trusted network"
    Over plain HTTP the API key is sent in the clear when you sign in. Put the service behind HTTPS before you open it beyond a trusted network.

The sidebar has six pages, an appearance menu (light, dark or match the system) and **Sign out**. The interface reads JSON routes under `/ui/api`. Every one of them needs a session, except sign-in, sign-out and the session check.

## Overview

The overview opens with four counts: stored releases (and how many are served), releases first seen in the last 24 hours, releases that are not recognised, and the possible gaps recorded so far. A banner under the page title lists anything that needs attention: a refused RSS key, requests paused until a time, a feed with a warning, a failed Sonarr catalogue refresh, a failed qBittorrent rename, and possible gaps in the last 24 hours.

The Sonarr and qBittorrent warnings use fixed, sanitised wording and are held in memory only. A Sonarr refresh warning stays until the next refresh succeeds, and the last good catalogue stays in use. A qBittorrent rename warning is raised when a rename ends `failed` or `absent` because qBittorrent could not be read, and clears when a later rename ends `renamed` or `unchanged`; `absent` when qBittorrent answered with no matching torrent raises no alert.

**Feeds** lists each feed with its interval, the number of items in its last good poll, the time of its last poll, the time of its next poll and a status. A status reads one of these:

| Status | Meaning |
| --- | --- |
| Waiting for the first poll | The feed has not been attempted yet. |
| Polling now | A poll started less than 5 minutes ago. |
| The last poll was interrupted | A poll started more than 5 minutes ago and never finished. |
| The next poll is overdue | The next poll is more than 15 minutes late. |
| Held back while the site is blocked | The gate is blocked. |
| The site asked for fewer requests | The site answered 429. |
| The site answered with a block page | The reply was a block page or a challenge. |
| The items could not be stored | The reply arrived but writing it failed. |
| The last poll failed | Any other failure. |
| The site refused the RSS key | The site rejected the credentials, and every request is stopped. |
| Waiting to try the new RSS key | The key changed after a refusal. |

A failure status adds ", N times in a row" once the feed has failed more than once running.

**Requests to the site** shows the gate: the last request, the minimum gap, when requests are paused until, the failures in a row with the reason, the catalogue state and how long the service has been running. [Operations](operations.md#how-requests-to-the-site-are-limited) explains the gate.

**Latest releases** lists the 12 newest. A fresh install shows "Nothing is stored yet" until the first poll, which starts 2 to 10 minutes after the server does.

## Releases

The list shows every stored release, 100 to a page. Search the titles with up to 8 words. Filter by state, type and source. A source is `feed:<feed name>` for a polled release and `import` for an imported one.

| State | Meaning |
| --- | --- |
| Served | Torznab clients are given it. |
| Not recognised | Its title could not be placed, so it is served as the site wrote it. |
| Not served | Its type has no category in `site.types`, or its category is in `site.exclude_categories`. |
| Gone | The site no longer has it. |

Each row has a status that names the reason when it is not served.

### Release detail

Select a release to see its detail page. The header has the title, its status and **Download torrent**. The button fetches the torrent through the download proxy, so it sends at most one request to the site, within the request gap. It is disabled for a release that is gone. When it fails the page says why: the site no longer has the torrent, the site is resting and when to try again, or the site refused the RSS key.

The page has three tabs:

- **Titles** shows the title as the site wrote it and each rendered form: season and episode, air date, season pack and one-off. A release that is matched to an umbrella series also shows its umbrella episode. If a title was not recognised, this tab explains why.
- **Parsed** shows what the parser read: name, episode title, season, episode, pack, air date, year, country, resolution, source, codec and group. A value that was filled from a default is marked "assumed". See [How titles are normalised](title-normalisation.md).
- **Record** shows the torrent id, TMDB id, infohash, category, uploader, freeleech, double-upload and internal flags, when it was first and last seen, when it went, any imported seeder counts and a link to the site's page.

## Search

Search runs the query a Torznab client would run, against the same code, and shows the items it would be given. Choose the function (`tvsearch` or `search`) and fill in the query, TVDB id, season and episode as for the [Torznab API](torznab-api.md). The table shows each item's title, form (`standard`, `daily`, `pack`, `oneoff`, `umbrella` or `raw`), category, TVDB id, size and publication time. It marks releases that the site labels as internal. A search reads the store and sends nothing to the site.

## Catalogue

The catalogue page lists the series read from Sonarr with their TVDB id, series type (with ", umbrella" for an umbrella series), the number of known titles, the number of stored releases and the time of the latest one. Filter by name or TVDB id, or to the series with or without releases. Selecting a series opens the releases list filtered to it.

When `sonarr.url` is not set, the page says that Sonarr is not connected. While the catalogue is empty, it says the catalogue is read from Sonarr a minute after the server starts, or that the last read failed if a refresh failed. If a refresh fails while a catalogue is already stored, the series stay listed.

## Activity

Activity has three tabs.

- **Gaps** lists each possible gap with its feed, the ids on either side of it and when it was found. A gap means a poll shared no item with the one before it, so releases between those ids may be missing. See [Operations](operations.md#gaps).
- **Imports** lists each [import](import-format.md) with its file, lines, new, duplicate and rejected counts, when it started and whether it finished.
- **Backups** lists the daily snapshots with their size and time, and how many are kept.

## Settings

Settings opens with the values to enter in an indexer manager: the URL (`public_url`), the API path (`/api`) and the categories (`5000,5030,5040,5045`), plus the version, commit and build date. Below that it lists the running configuration in groups: Server, Site, Feeds, Torznab and downloads, Sonarr, qBittorrent and Telemetry.

The list is an allow-list. A secret shows only `set` or `not set`. A URL is shown without any user name, query or fragment, and an unset one shows `off`. Settings are read from the configuration file and the environment, so change them there and restart the service.
