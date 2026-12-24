---
description: Reference for the rss2torznab Torznab endpoint, its search parameters, result items, error codes, download proxy replies and the health report.
kind: reference
reader: integrator
---

# Torznab API

This page lists the HTTP endpoints rss2torznab serves to Prowlarr, Sonarr and other Torznab clients: `/api`, `/download/{id}` and `/health`. Every other address belongs to the [web interface](web-interface.md). You do not need this page to connect a client; see [Connect Prowlarr and Sonarr](connecting-prowlarr-and-sonarr.md).

All three endpoints answer `GET` only. `/api` and `/download/{id}` take the API key in an `apikey` query parameter, so keep the service behind HTTPS when the traffic crosses an untrusted network.

## Search endpoint

`GET /api?t=<function>&apikey=<api_key>`

| `t` | Reply |
| --- | --- |
| `caps` | The capabilities document. |
| `search` | Results for a text query. |
| `tvsearch` | Results for a TV query. |

The key is checked first, so a wrong key gets error `100` whatever `t` is. A missing `t` gets error `200`, and any other function gets error `202`.

### Capabilities

The `caps` reply names the server `rss2torznab`, sets both the maximum and the default page size to `100`, and advertises two searches:

- `search` with the parameter `q`.
- `tv-search` with the parameters `q`, `season` and `ep`, and `tvdbid` as well when the [Sonarr catalogue](connecting-prowlarr-and-sonarr.md#connect-sonarr-as-a-catalogue) is on.

It lists one category tree: `5000` (TV) with `5030` (TV/SD), `5040` (TV/HD) and `5045` (TV/UHD), and no custom categories.

### Parameters

| Parameter | Meaning |
| --- | --- |
| `q` | Text to search for, at most 512 bytes. |
| `tvdbid` | A TVDB series id, a non-negative whole number. |
| `season` | A season number, or a year of 1900 or above for a year-numbered series. |
| `ep` | An episode number, or `MM/DD` for a date search together with `season=YYYY`. |
| `cat` | Comma-separated category ids. `5000` matches every type. A request that names only categories this indexer does not serve gets an empty result. |
| `offset` | Items to skip, a non-negative whole number of at most 9 digits. |
| `limit` | Page size. A value of `0` or above `100` is treated as `100`, which is also the default. |

A value that is not valid gets error `201` that names the parameter, for example `Incorrect parameter (limit)`.

### How a query is matched

- Results are newest first by publication time, then by torrent id.
- `q` is folded the way titles are (lower case, accents removed, punctuation as spaces, a leading `the` dropped) and split into words. Each word must match a whole word of the release's folded series name. A `search` also matches the words of the episode title, and a `tvsearch` does not. At most 32 distinct words take part.
- A year or a country code at the end of `q`, after at least one other word, is read as a qualifier. A year must equal the release's year when the release has one, and a country code must equal the release's country when it has one. A country code is one of `site.country_tags`.
- `tvdbid` replaces `q`. It matches releases that carry that TVDB id. With the catalogue on, it also matches releases whose name equals one of the series' titles, under the catalogue's country rule.
- `season` and `ep` filter on the parsed season and episode (a multi-episode release matches each episode it holds). `season=YYYY` with `ep=MM/DD` filters on the air date. `season=YYYY` alone matches a release whose season, or whose air-date year, is that year.
- A request with no `q`, `tvdbid`, `season` or `ep` returns the newest releases. This is the RSS-style read.
- Which title form each item uses depends on the request. See [Which form a request receives](title-normalisation.md#which-form-a-request-receives).

Only the types listed in `site.types` are served, and releases in a category listed in `site.exclude_categories` or marked gone are left out.

### Result items

The reply is RSS 2.0 with the Torznab and Newznab namespaces. The `newznab:response` element carries `offset` and `total`. For a query with parameters `total` is the number of matching items. For an RSS-style read it is exact when the whole store was read and otherwise an upper estimate.

Each `item` has:

| Element | Content |
| --- | --- |
| `title` | The rendered title, or the raw title when it could not be placed. |
| `guid` | `rss2torznab-<torrent id>`, with the form name added for a release's second and later forms. |
| `pubDate` | The publication time in UTC. |
| `link` and `enclosure` | The download link, built from `public_url`. |
| `comments` | The site's page for the torrent, when known. |
| `size` | Size in bytes. |
| `category` | `TV/SD`, `TV/HD` or `TV/UHD`. |

and these `torznab:attr` elements:

| Attribute | Value |
| --- | --- |
| `category` | The numeric category of the release's site type. |
| `size` | Size in bytes. |
| `seeders`, `peers` | `torznab.seeders` and `torznab.peers`, or the figures from a count snapshot that is at most 30 days old (peers is seeders plus leechers). |
| `infohash` | Present once the infohash is known, from a downloaded torrent or an import. |
| `tvdbid` | Present when the release is matched to a series. |
| `tag` | `internal` when the release was marked internal by an import. |
| `downloadvolumefactor` | `0` for a freeleech release, otherwise `1`. |
| `uploadvolumefactor` | `2` for a double-upload release, otherwise `1`. |

The two factor attributes appear only when `site.flag_labels` is `trusted` or `swapped`. With the default, `unknown`, the feed's freeleech and double-upload labels are not used. `swapped` is for a site that swaps the two labels in its feed.

### Errors

A Torznab error is an XML `<error code="..." description="..."/>` element sent with HTTP status `200`, because Sonarr reads the code only from a `200` reply.

| Code | Description | Cause |
| --- | --- | --- |
| `100` | Incorrect user credentials | `apikey` is missing or wrong. |
| `200` | Missing parameter (t) | The request has no `t`. |
| `201` | Incorrect parameter (name) | A parameter is not valid. |
| `202` | No such function | `t` is not `caps`, `search` or `tvsearch`. |

A failure in the store gives HTTP `500` with the text `internal error`.

## Download proxy

`GET /download/{id}?apikey=<api_key>` returns one torrent file for the release with that torrent id. The result links point here. The `form` and `name` parameters that the links carry are used only for [renaming in qBittorrent](connecting-prowlarr-and-sonarr.md#renaming-grabs-in-qbittorrent).

The proxy keeps a validated torrent in memory for 10 minutes, up to 128 of them or 64 MiB total, and serves repeats from there. Requests for the same torrent that arrive together share one request to the site. A fetch that has started carries on if the client gives up. Every fetch goes through the site gate, so it is spaced like a poll.

| Status | Meaning |
| --- | --- |
| `200` | The torrent, as `application/x-bittorrent` with the file name `<id>.torrent`. |
| `401` | The API key is missing or wrong. |
| `404` | The id is not a positive whole number, the release is not stored, it is marked gone, the site said it is gone, or the site refused this torrent. A refused torrent is answered `404` for an hour without asking the site again. |
| `429` | The site gate is blocked, the wait for the gate would pass `download.wait_max`, or the site pushed back. A `Retry-After` header gives the seconds to wait. |
| `502` | The site did not send a usable reply, for example because of a timeout, a server error or an unexpected 4xx status. |
| `503` | The site refused the RSS key. Requests stay stopped until you change the key and restart. |

## Health

`GET /health` needs no API key. It answers `200` with a JSON report, or `503` when the store does not answer. A stale feed never makes it fail, so a container health check never restarts the service into an early poll.

```json
{"store":"ok","feeds":{"latest":412.5},"gate":{"blocked_until":null,"reason":"","auth_failed":false},"catalogue":"off"}
```

| Field | Meaning |
| --- | --- |
| `store` | `ok`, or the error the store gave. |
| `feeds` | Each feed name mapped to the seconds since its last successful poll, or `null` when it has none. |
| `gate.blocked_until` | The time the site gate unblocks, or `null` when it is open. |
| `gate.reason` | Why the gate last blocked, such as `rate_limited`, `challenge` or `auth_failed`. Empty when there is none. |
| `gate.auth_failed` | `true` when the site refused the RSS key and requests are stopped. |
| `gate.error` | Present only when the gate's saved state could not be read. |
| `catalogue` | The seconds since the last catalogue refresh, `"never"` when it has not refreshed, or `"off"` when no Sonarr URL is set. |
