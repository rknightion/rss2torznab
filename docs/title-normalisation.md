---
description: How rss2torznab rewrites a tracker's house-style titles into scene-style names that Sonarr parses, which forms a request receives, and how to check the result.
kind: explanation
reader: operator
---

# How titles are normalised

This page explains how rss2torznab turns a house-style title such as `Show S02E03 (29 Nov 2026) [1080p mp4 subs]` into a scene-style name such as `Show.S02E03.1080p.HDTV.h264-GROUP`. It also shows how to test your site's titles. Every example title is synthetic.

## What the normaliser does

Sonarr ranks and imports releases by parsing their names. A tracker's own titles often put the date, extras and notes in places Sonarr does not read. rss2torznab keeps the raw title in the store and renders scene-style names from it each time it answers a query. The raw title is never changed, so changing a rule changes what is served for releases you already hold. At start-up the service re-derives the stored search keys in the background when the rules or your title settings have changed.

Leading bracketed tags and dates or years in parentheses are read as metadata, even on daily and one-off titles. A title made up only of metadata is left raw. The series name that follows ends at the first episode or season marker, or, when none is present, at the date or bracket that starts the metadata after the name. Bracketed tags and dated parentheticals between the name and an episode or season marker are also read as metadata.

## The forms

A release can be rendered in up to four forms. The part after the series name is built in this order: the form part, then the country tag and `REPACK` where the table says so, then the resolution, the source, the codec, and `-` plus your `site.release_group`.

| Form | Rendered as | A title gets it when |
| --- | --- | --- |
| standard | `Name.S02E03`, with `E04` and so on for a range | It has a season and an episode. |
| daily | `Name.2026.11.29` | It has an air date and is not a pack. With a season and episode it also has the standard form. Without them it also has the one-off form, unless its category is in `site.daily_categories`. |
| pack | `Name.S03` | It is a season pack. |
| one-off | `Name.2026`, or `Name.Part2.2026` | It has only a year, or it has an air date but no season and episode and its category is not in `site.daily_categories`. The year is the year of the title, or of its air date. |

The country tag is added to standard, daily and pack names. `REPACK` is added to standard and daily names.

| Title | Rendered |
| --- | --- |
| `Harbour Lights S12E34 (29 Nov 2026) [1080p mp4 subs]` | `Harbour.Lights.S12E34.1080p.HDTV.h264-EXAMPLEGRP` (standard), `Harbour.Lights.2026.11.29.1080p.HDTV.h264-EXAMPLEGRP` (daily) |
| `Drift Cove S02E05 [1080p HCSubs MKV] [FIN]` | `Drift.Cove.S02E05.1080p.HDTV.h264-EXAMPLEGRP` |
| `The Salt Road - Series 3 (2024) [1080p mp4 subs]` | `The.Salt.Road.S03.1080p.HDTV.h264-EXAMPLEGRP` (pack, in a type flagged `pack: true`) |
| `Fell Rescue Diaries (2nd October 2026) [Web (x264)] [AU]` | `Fell.Rescue.Diaries.2026.10.02.AU.WEB-DL.h264-EXAMPLEGRP` (daily), `Fell.Rescue.Diaries.2026.WEB-DL.h264-EXAMPLEGRP` (one-off), with `AU` in `site.country_tags` and a category that is not a daily category |
| `Memory Masters - s08e21-25 (04-MAY-2026 - 08-MAY-2026) [576p mkv subs]` | `Memory.Masters.S08E21E22E23E24E25.576p.HDTV.h264-EXAMPLEGRP` |
| `Northern Skies - Part 2 (2026) [540p mp4]` | `Northern.Skies.Part2.2026.540p.HDTV.h264-EXAMPLEGRP` (one-off) |

## What the parser reads

**Episode markers.** `S02E03`, `2x03`, and ranges such as `S01E01-E02`, `S01E01E02`, `S01E01E02E03` or `s08e21-25` give a season and episode numbers. A range that runs backwards or spans more than 99 episodes is read as its first episode. `Series 3` and `S3` mark a season. `Series 2 Episode 3` is an episode, not a pack. An explicit `SxxEyy` marker wins over an earlier `Series N`, so `Harbour Series Cup S01E01` keeps its full name, and a standalone bare `Series` marker is only read after ` - ` when no explicit or numbered season marker is present. An episode or numbered season marker also wins over an earlier bracketed tag or dated parenthetical, so titles such as `Name [US] S01E02` or `Name (29 Nov 2026) S01E02` still keep their episode, country and air date. A bracketed year before an episode or season marker, as in `Name (2024) S02E03` or `Name (2024) S02`, becomes part of the series name.

**Season packs.** A `Series N` or `SN` title with no episode number is a pack when its site type has `pack: true`, or when nothing after the marker names an episode: no episode title and no single air date. Any other such title is one episode of that series. Its season is dropped because the episode is unknown, and it is served by air date, or left unplaced if it has none.

**Dates and years.** One valid date in the part after the name is the air date. It can be written `29 Nov 2026`, `Nov 29 2026`, `8th Oct 2026`, `04 October 2026`, `29/11/2026` (day first) or `2026-10-02`. More than one date, such as a range, gives a year and no air date. A year in parentheses before a later calendar date stays in the series name, so the catalogue can distinguish series with the same name. Any subtitle between that year and the date is kept for episode-title searches. With no later date or episode or season marker, the year is the release year.

**Parts.** `Part 2` after a separator gives a part number, which a one-off keeps as `Part2`. With `site.part_as_episode: true` and no season, `Part N` is rendered as `S01EN` instead.

**Notes and repacks.** Text between asterisks, such as `*see note*`, is removed. A note that contains the word `REPACK`, or the word anywhere in the extras, adds `REPACK` to the name.

**Country.** A bracketed code that matches an entry in `site.country_tags`, such as `[AU]`, is added to the name in upper case. The match ignores case.

**Titles that are never placed.** A title that contains `daily pack`, `weekly pack`, `monthly pack`, `yearly pack` or `annual pack` is left raw, because it holds many programmes.

## Resolution, source and codec

The parser reads these from the bracketed extras and the site type. When it finds nothing it fills a default, where one exists, and records that it did. The [web interface](web-interface.md) shows the default as "assumed".

| Part | Read from the extras | Default |
| --- | --- | --- |
| Resolution | A height such as `1080p`. The word `SD` with no height means none. | From the site type: `2160p` for a type that starts `HD2160p`, `1080p` for `HD1080p`, `720p` for `HD720p`. Otherwise none, and the name has no resolution. |
| Source | `WEBRip` becomes `WEBRip`. `WEB-DL`, `WebDL` or `Web` becomes `WEB-DL`. `VHSRip` and `DVDRip` keep their names. `HDTV` and `PDTV` become `HDTV`. | `HDTV` |
| Codec | `x265`, `h265` or `HEVC` becomes `x265`. `x264`, `h264` or `AVC` becomes `h264`. `XviD`, `DivX` or `AVI` becomes `XviD`. | `h264` |

A height below 720 that Sonarr does not know is written `480p`: `468p` becomes `480p`, while `480p`, `540p` and `576p` are kept.

## Series names

The rendered name keeps its case. Accented letters are replaced by plain ones, `&` becomes `and`, apostrophes and full stops are dropped, and any other punctuation becomes a dot separator. `Marlowe's Kitchen` becomes `Marlowes.Kitchen`.

Search does not use the rendered name. It matches a folded form instead: lower case, accents removed, `&` as `and`, apostrophes and full stops dropped, other punctuation as spaces and a leading `the` dropped. A search word must match a whole word of that folded name.

## Titles that cannot be placed

A title that has none of an episode number, an air date, a year or a season-pack marker, or whose series name has no ASCII letters or digits to build a scene name, cannot be placed. It is stored and still found by text search through its cleaned name, but it is served exactly as the site wrote it. The [web interface](web-interface.md) lists these as "Not recognised", and the `rss2torznab.releases.unplaced` gauge tracks how many are in the store. If many titles land here, check `site.title_strip` and the other title settings.

## Which form a request receives

A release with several forms is not served in all of them to every query. The form depends on the request. [Torznab API](torznab-api.md) lists the parameters.

| Request | Form served |
| --- | --- |
| No query parameters, which is how an RSS sync reads the indexer | Every form the release has, each as its own item. |
| `q` or `tvdbid` only | The first form the release has, in the order standard, daily, pack, one-off. |
| `season=N` below 1900, no `ep` | Pack, else standard. |
| `season=N` and a numeric `ep` | Standard. |
| `season=YYYY` (1900 or above), no `ep` | Daily, else standard. |
| `season=YYYY` and `ep=MM/DD` | Daily. |

When the [Sonarr catalogue](connecting-prowlarr-and-sonarr.md#connect-sonarr-as-a-catalogue) matches a release to a series, the series type chooses the form instead: daily for a `daily` series and standard otherwise, except that an episode request keeps the standard form and a date request keeps the daily form. In every case a release that lacks the wanted form is served in its first form.

Each form has its own item and GUID. The release's first form uses the plain GUID `rss2torznab-<torrent id>`, and each other form adds its name as a suffix.

## Settings that change the result

| Key | Effect on titles |
| --- | --- |
| `site.release_group` | The group appended to every rendered name. |
| `site.title_strip` | Regular expressions removed from the raw title before parsing, wherever they match. Anchor one with `^` to remove it only from the start. |
| `site.country_tags` | The bracketed codes read as a country. |
| `site.daily_categories` | The categories whose dated titles are daily episodes only, with no one-off form. |
| `site.part_as_episode` | Renders `Part N` without a season as `S01EN`. |
| `site.types[].pack` | Marks a site type that holds season packs. |
| `site.types[].name` | Gives the default resolution for a type that starts `HD2160p`, `HD1080p` or `HD720p`. |

[Configuration](configuration.md) has the defaults and rules for each key.

## Check the result

Two commands let you test your title rules against real data without touching the site. `export` writes the releases first seen in a window as tab-separated values (raw title, category id, type). `normalise` reads that format on standard input and writes one row per form: the raw title, the form name, the rendered title and `true` or `false`. A title that cannot be placed gives one row with the form `raw`, the raw text and `false`.

```sh
docker compose exec -T rss2torznab /rss2torznab export --since 7d \
  | docker compose exec -T rss2torznab /rss2torznab normalise
```

`--since` takes a Go duration such as `36h` or a whole number of days such as `7d`. Both commands read `--config`, then `RSS2TORZNAB_CONFIG`, then `/config/config.yaml`.

You can also test one title directly. The columns are the raw title, the category id and the site type, separated by tabs.

```sh
printf 'Harbour Lights S12E34 (29 Nov 2026) [1080p mp4 subs]\t1\tHD1080p\n' \
  | docker compose exec -T rss2torznab /rss2torznab normalise
```

With `site.release_group: EXAMPLEGRP`, the output is two rows:

```text
Harbour Lights S12E34 (29 Nov 2026) [1080p mp4 subs]	standard	Harbour.Lights.S12E34.1080p.HDTV.h264-EXAMPLEGRP	true
Harbour Lights S12E34 (29 Nov 2026) [1080p mp4 subs]	daily	Harbour.Lights.2026.11.29.1080p.HDTV.h264-EXAMPLEGRP	true
```

Pass `--explain` to `normalise` to append a fifth column explaining why an unrecognised `raw` row was not placed (empty on recognised rows). Title-only input works with or without `--explain`.

```sh
printf 'Night Quiz [540p mp4]\n' \
  | docker compose exec -T rss2torznab /rss2torznab normalise --explain
```

```text
Night Quiz [540p mp4]	raw	Night Quiz [540p mp4]	false	no-form
```

| Reason | Meaning |
| --- | --- |
| `title-too-long` | The raw title exceeds the 1024-byte limit. |
| `pack-phrase` | The title contains `daily pack`, `weekly pack`, `monthly pack`, `yearly pack` or `annual pack`. |
| `no-marker` | No episode marker, date, year or bracket was found in the title. |
| `empty-name` | Nothing remained for the series name after leading metadata was removed or before the marker. |
| `series-episode-no-date` | A `Series N` or `SN` title with episode text in a non-pack type had no episode number or air date. |
| `no-form` | A marker was found, but no episode number, season pack, air date or year produced a form. |

Edit the configuration, restart the service and run the check again until the rows look right. The [web interface](web-interface.md#releases) shows the same titles for each stored release, with the parsed fields beside them. If the release page has no explanation for a reason code, it shows the code instead.
