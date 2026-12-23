---
description: Add rss2torznab to Prowlarr as a Generic Torznab indexer, enable the optional Sonarr catalogue for TVDB id searches, and rename grabs in qBittorrent.
kind: guide
reader: operator
---

# Connect Prowlarr and Sonarr

This page covers adding rss2torznab to Prowlarr, the optional Sonarr catalogue that matches releases to your series, and the optional renaming of grabs in qBittorrent. Install the service first with [Getting started](getting-started.md).

## Add the indexer to Prowlarr

Add a Generic Torznab indexer in Prowlarr with these values.

| Prowlarr field | Value |
| --- | --- |
| URL | The value of `public_url`, for example `http://rss2torznab:8080`. |
| API path | `/api` |
| API key | The value of `api_key`. |
| Categories | `5000`, `5030`, `5040` and `5045`. |

The [web interface](web-interface.md#settings) shows the same values on its Settings page.

rss2torznab advertises TV only: category `5000` (TV) with the sub-categories `5030` (TV/SD), `5040` (TV/HD) and `5045` (TV/UHD). It advertises no custom categories. Each site type in `site.types` maps to one of the three sub-categories, and a type that is not listed is never served.

A search that Prowlarr or Sonarr sends is answered from the SQLite store and never reaches the site. [Torznab API](torznab-api.md) lists the parameters and replies.

### Public URL

Every link in a search result starts with `public_url`. That includes the download link, which carries the API key in its query string. Set `public_url` to an address that works from wherever the link is opened, and use HTTPS when the link crosses an untrusted network. A trailing slash is ignored.

### What Prowlarr and Sonarr receive

Each stored release is served as one or more items, one per title form. A release with both a season and episode and an air date has a standard item and a daily item. A request that names a season, an episode or a date receives the form that fits it; a request with no parameters, which is how an RSS sync reads the indexer, receives every form. [How titles are normalised](title-normalisation.md#which-form-a-request-receives) has the table.

Each item reports a size, a Torznab category, the seeders and peers from `torznab.seeders` and `torznab.peers` (default `1`), and an infohash once the torrent has been fetched. The feed carries no seeder counts, so those two values are set by you. A release that came from an [import](import-format.md) with a count snapshot taken in the last 30 days reports the snapshot's seeders, and peers as seeders plus leechers.

## Connect Sonarr as a catalogue

The catalogue is optional. Set `sonarr.url` and `sonarr.api_key` and rss2torznab reads Sonarr's series list, and matches stored releases to a series by name. It then does these things:

- It answers a `tvdbid` search. Without the catalogue, a `tvdbid` search matches only releases that already carry a TVDB id from an import.
- It serves a matched release in the one title form that suits the series type, and under the title Sonarr uses for the series. A series of type `daily` receives the daily form, and a series of any other type receives the standard form. A request for an episode number or a date receives that form instead.
- It advertises `tvdbid` as a supported parameter in the `caps` reply.

The catalogue is read from `{sonarr.url}/api/v3/series`, with the key sent in the `X-Api-Key` header. Each series contributes its title, its alternate titles and, for a title written `Name (YYYY)`, the name without the year. The first refresh runs a minute after start, then every `sonarr.refresh` (default `6h`, at least `1h`). A failed refresh is logged and retried at the next interval, and the previous catalogue stays in use. The stored catalogue is loaded again at start, so matching works before the first refresh.

A release matches a series when its normalised name equals one of the series' titles. A release with a country tag matches only a title that contains that country code. A name that fits more than one series matches none. The [web interface](web-interface.md#catalogue) lists each series with its release count.

### Umbrella series

Some series are not numbered the way releases are. Their episodes are separate programmes, or TVDB numbers them differently from the broadcaster. List the TVDB ids of such series in `sonarr.umbrella_series` (positive whole numbers; this needs `sonarr.url`) and rss2torznab matches releases to their episodes by air date and title instead of by number.

- At each catalogue refresh it reads every episode of each umbrella series that has an air date.
- A release matches an episode when its date is from one day before to two days after the air date, it has at least two significant words in its name, and at least two thirds of those words are words of the episode's full title. The date is the air date in the title, or else the day it was published. When several episodes match, the one with the most matching words wins, and a tie matches none.
- A release named after the series itself (`Series - Title`, `Series: Title` or `Series S11E01`) is matched to that series alone, by its exact air date or by date and title. Its own season and episode numbers, and season packs, are never served, because Sonarr would read them as other episodes.
- A programme that two umbrella series both list is served under both.
- A match is served as `<Series.Name>.SxxEyy`, with Sonarr's scene numbers for an episode that has them, and carries the series' `tvdbid`. It appears in RSS, and in a `tvsearch` that names a season and gives either the `tvdbid` or the series title or an alias in `q`.

## Renaming grabs in qBittorrent

The optional renamer changes what a torrent is called in qBittorrent, so that Sonarr imports it as the episode it chose. Set `qbittorrent.url` and `qbittorrent.category`, which is the category Sonarr's grabs use. Add `qbittorrent.username` and `qbittorrent.password` unless qBittorrent trusts the address of this service.

How it works:

1. A search result's download link carries the title the release was served under (the `name` parameter) and its form. When a client follows the link, which is a grab, rss2torznab fetches the torrent through the site gate and answers.
2. As it answers, it starts watching qBittorrent for that torrent's infohash. The watch ends after 10 minutes. A restart in the meantime loses the rename.
3. When the torrent appears in the configured category, rss2torznab renames its display name to the served title. For every rendered title except a one-off, the display name changes.
4. If the torrent holds exactly one video file, that file takes the served title too, and every file moves into a folder named `r2t-<release id>/`. Files named after the video, such as subtitles, follow it. A season pack's files are left alone, and so are the files of a torrent with more than one video (a file with `sample` as a word in its name is not counted as a video).
5. The torrent's infohash and its seeding are unaffected.

rss2torznab never adds, stops, moves between categories or deletes a torrent, and it never touches a torrent outside the configured category. It makes these qBittorrent Web API calls only: sign in, list torrents, list files, rename, rename file and set share limits. A served title that cannot be used as a file name is served but not renamed, and a warning is logged.

### Keep seeding

qBittorrent's global inactive-seeding limit can stop a torrent that nobody is downloading long before the seeding time your indexer asks for. Set `qbittorrent.keep_seeding: true` to lift that limit from each grab in the category, renamed or not. The torrent keeps its other limits. The change applies only to torrents that follow the global limit. It has no effect on qBittorrent versions before 4.6, which do not report a per-torrent inactive-seeding limit.

Each rename ends with a result that is logged as `torrent rename ended` and counted in the `rss2torznab.renames` metric. [Troubleshooting](troubleshooting.md#a-grab-is-not-renamed-in-qbittorrent) explains each result.
