---
description: Match what you see in rss2torznab - a stopped container, no stored releases, a refused key, paused requests, failed grabs or raw titles - to its cause and fix.
kind: guide
reader: operator
---

# Troubleshooting

This page lists what you see, the likely cause and the fix. Start with the log (`docker compose logs rss2torznab`) and the [Overview page](web-interface.md#overview), which show most of the causes below. [Operations](operations.md#logs) lists the log messages.

## The container stops at start-up

**You see** the container exiting, and a last log line that starts `rss2torznab:` followed by one line per problem. For example:

```text
api_key: required, at least 32 characters
site.base_url: must use https
site.min_gap: must be at least 2s
feeds[0].interval: must be at least 30m0s
```

**Cause** One or more configuration values are missing or below a floor. The service checks everything at start and reports every problem at once, with the exit status 1.

**Fix** Correct each key named in the message. [Configuration](configuration.md) has the rules and floors. Other start-up messages:

| Message | Cause and fix |
| --- | --- |
| `read config: ...` | The file is not at `--config`, `RSS2TORZNAB_CONFIG` or `/config/config.yaml`. Check the volume mount. |
| `parse config: ...` | The YAML is not valid. |
| `RSS2TORZNAB_<KEY>: cannot be set from the environment` | You set an environment variable for a list key. Only scalar keys can be overridden. |
| `RSS2TORZNAB_<KEY>_FILE: read: ...` | A secret file path cannot be read. |
| `serve stopped` with a file error | The service could not open its database. Check that `data_dir` exists and is writable by the container user. |

A key that is not in the configuration schema, such as a misspelt one, is ignored without an error. If a setting seems to have no effect, check the [Settings page](web-interface.md#settings) for the value the service is using.

## Nothing is stored after the first poll

**You see** an empty Releases page, `"feeds":{"latest":null}` in `/health`, or a feed status other than OK on the Overview.

**Cause** The first poll starts 2 to 10 minutes after start, or later if the saved schedule says so. After that, look for a `feed poll failed` line. Its `result` field names the cause.

| `result` | Cause and fix |
| --- | --- |
| `auth_failed` | The site rejected the feed request. See [The site refused the RSS key](#the-site-refused-the-rss-key). |
| `block_page` | The reply was not a usable feed: a redirect, a login or error page, or a feed whose items are not in the form `<category> / <type> / <size>`. Check `site.base_url` (it must be https) and the key. |
| `challenge` | The site answered with a Cloudflare challenge. The gate backs off by itself. See [Requests to the site are paused](#requests-to-the-site-are-paused). |
| `rate_limited` | The site answered 429. The gate backs off by itself. |
| `blocked` | The gate is already blocked from an earlier failure. The poll waits for the end of the block. |
| `transient`, `error` | A timeout, a connection error, a server error or an unexpected status. The poll backs off and retries. Check the network from the container to the site. |
| `store_error` | The items could not be written. Check free disk space and that `data_dir` is writable. |

## The site refused the RSS key

**You see** the banner "The site refused the RSS key, so every request is stopped", the feed status "The site refused the RSS key", and `"auth_failed":true` in `/health`.

**Cause** The site answered a feed request with 401, 404, 410 or, from a site that is not behind Cloudflare, 403. The key was revoked or changed, or `site.base_url` or the feed id is wrong. A feed that no longer exists looks the same as a revoked key.

**Fix** Set a working key in `RSS2TORZNAB_SITE__RSS_KEY`, correct `site.base_url` or `feeds[].id` if they are wrong, and restart the service. The latch is saved, so a restart with no change does not clear it. While it holds, no request leaves the service, and stored releases are still served.

## Requests to the site are paused

**You see** the banner "Requests to the site are paused until ...", the Overview line "Paused until", and downloads answered 429.

**Cause** The site pushed back (a 429, a Cloudflare challenge, a block page or another error), so the gate blocks every request for a backoff. See [How requests to the site are limited](operations.md#how-requests-to-the-site-are-limited).

**Fix** None is needed. Requests start again when the time passes, and a restart does not shorten it. Searches still work because they read the store. Do not shorten `interval` or `site.min_gap` to catch up: the floors protect your account, and a shorter schedule makes pushback more likely.

## Prowlarr or Sonarr cannot use the indexer

| You see | Cause and fix |
| --- | --- |
| The test fails with "Incorrect user credentials" (Torznab error `100`) | The API key does not match `api_key`. |
| The test cannot connect | The URL is wrong, the port is not reachable, or the containers are on different networks. The default `listen` is `:8080`, and the example Compose file publishes no port. |
| "Incorrect parameter (name)" (error `201`) | The client sent a value the API rejects. See [Torznab API](torznab-api.md#parameters). |
| A search returns nothing | Check the [Search page](web-interface.md#search), which runs the same query. The release may not be stored yet, its type may be missing from `site.types`, its category may be in `site.exclude_categories`, or the `cat` parameter may exclude it. |
| A `tvdbid` search returns nothing | Without the catalogue, only releases that carry a TVDB id from an import match. With it, `/health` shows `"catalogue":"never"` until the first refresh, and a release matches only when its name equals a series title and no other series does. See [Connect Sonarr as a catalogue](connecting-prowlarr-and-sonarr.md#connect-sonarr-as-a-catalogue). |
| The same release appears more than once | Each title form is its own item. See [Which form a request receives](title-normalisation.md#which-form-a-request-receives). |
| Results carry links that do not open | The links start with `public_url`. Set it to an address that works from where the link is opened. |

## Titles are served raw

**You see** releases listed as "Not recognised", or the `rss2torznab.normalise.fallback` metric rising.

**Cause** The title has no episode number, air date, year or season-pack marker that the parser can read, or a prefix hides it.

**Fix** Test your titles with `export` and `normalise`, then adjust `site.title_strip`, `site.country_tags`, `site.daily_categories`, `site.part_as_episode` or the `pack` flag on a type. See [Check the result](title-normalisation.md#check-the-result). A [release's Parsed tab](web-interface.md#release-detail) shows what was read.

## A grab fails

A grab is a request to `/download/{id}`. The status says why. The [Torznab API page](torznab-api.md#download-proxy) lists them all.

| Status | Cause and fix |
| --- | --- |
| `429` with `Retry-After` | The gate is blocked, or the next free slot is further away than `download.wait_max` (default `70s`, the most you can set). Downloads queue behind each other and behind polls, `site.min_gap` apart, so many grabs at once can pass the limit. Try again after the time in `Retry-After`. |
| `404` | The site no longer has the torrent, or it refused it. A refusal is remembered for an hour. A release the site removed is marked gone and not served again. |
| `502` | A timeout (`download.fetch_timeout`, default `20s`, the most you can set), a server error or an unexpected status from the site. Try again. |
| `503` | The site refused the RSS key. See [The site refused the RSS key](#the-site-refused-the-rss-key). |
| `401` | The link's `apikey` does not match `api_key`. The key may have changed since the link was made. |

## A grab is not renamed in qBittorrent

**You see** a torrent in qBittorrent that keeps the uploader's name, and a `torrent rename ended` log line with a `result`.

| `result` | Cause and fix |
| --- | --- |
| `renamed` | The rename worked. |
| `unchanged` | The torrent already had the wanted name and files. |
| `absent` | The torrent never appeared in `qbittorrent.category` within 10 minutes, or qBittorrent could not be read. Check that the category is the one Sonarr uses, that `qbittorrent.url` is reachable and that the credentials are right. The `err` field has the reason. |
| `failed` | The torrent appeared but qBittorrent would not change it. The `err` field has the reason. |

With no `torrent rename ended` line at all, check that `qbittorrent.url` is set, that the grab used a link served by this service, and that the release is not a one-off, which keeps its display name. A season pack has its display name changed and its files left alone. A restart within 10 minutes of the grab loses the rename.

## Possible gaps are recorded

**You see** a "possible gap" banner or a gap on the [Activity page](web-interface.md#activity).

**Cause** A poll shared no item with the one before it, so releases between the two ids may be missing.

**Fix** See [Gaps](operations.md#gaps).

## An import rejects rows

**You see** rejected rows in the import's output, and a `.rejects.jsonl` file next to the import file.

**Fix** Each line of the rejects file names the line and the field. Correct the rows and import again. See [Rejects](import-format.md#rejects).

## You cannot sign in to the web interface

| You see | Cause and fix |
| --- | --- |
| "That API key is not correct." | Use the value of `api_key`, with no spaces. |
| You are signed out without signing out | `api_key` changed. A new key ends every session. |
| "The web interface is not built into this binary" | The binary was built with plain `go build`. Run `just web-build` and build again, or use the container image, which includes the interface. |
