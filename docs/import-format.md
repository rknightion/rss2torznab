---
description: The JSONL and CSV formats that rss2torznab import accepts to backfill the store, how rows are checked, rejected and resumed, and the export command.
kind: reference
reader: operator
---

# Import format

`rss2torznab import <file>` backfills the store from a file. It reads JSONL or CSV, checks every
row, applies the good rows in batches and writes the bad ones to a rejects file. It never sends a
request to the tracker: it only reads the file and writes to the local SQLite store.

```sh
docker compose exec rss2torznab /rss2torznab import /data/import/backfill.jsonl
```

Put the file under the data directory (the example Compose file mounts `./data` at `/data`). The container's root file system is read-only, and the rejects file is written next to the import file.

Run it with `--config` or `RSS2TORZNAB_CONFIG` to name the config file (default
`/config/config.yaml`). The config supplies the data directory, the category names and the title
rules. The format comes from the file extension (`.jsonl`, `.ndjson` or `.csv`); `--format jsonl`
or `--format csv` overrides it. `--batch` changes the batch size (default 1,000).

## Fields

JSONL has one JSON object per line; blank lines are skipped. CSV needs a header row with the same
names, in any order; extra columns are ignored. In JSONL a number may be written as a number or as
text, and `internal` as a boolean or `true`/`false` text. Unknown fields are ignored.

| Field | Required | Meaning |
|---|---|---|
| `torrent_id` | yes | The tracker's torrent id, a positive whole number. It is the key: a row for an id already stored never replaces it. |
| `title` | yes | The title exactly as the tracker shows it. |
| `published_at` | yes | When it was uploaded, RFC 3339, for example `2026-11-29T20:00:00Z`. |
| `type` | yes | The tracker's type, for example `SD`, `HD720p`, `HD1080p`, `HD1080p Pack`. Torznab categories come from it. |
| `size_bytes` or `size` | yes | Size in bytes (above 0), or text such as `4.14 GiB` or `766.39 MiB`. If both are given, `size_bytes` wins. A row without a size is rejected. |
| `category` | no | The tracker's category, as a name from `site.categories` (ignoring case) or its numeric id. A name that is not in the config is kept as text with no id. |
| `uploader` | no | Uploader name; leave empty for anonymous. |
| `info_url` | no | The tracker's page for the torrent, shown to people as a link. |
| `tvdb_id` | no | A TVDB series id, a positive whole number. An id from an import is kept and never replaced by the Sonarr catalogue. |
| `tmdb_id` | no | A TMDB id, a positive whole number. Stored only when `tmdb_kind` is `tv`; the Sonarr catalogue matches it to a series after `tvdb_id` and before the title. |
| `tmdb_kind` | no | `tv` or `movie` (ignoring case). `movie` or empty is accepted without storing `tmdb_id` so a movie id never matches a TV series. |
| `infohash` | no | 40 hexadecimal characters. |
| `internal` | no | `true` or `false`. Marks an internal release so Torznab serves `<torznab:attr name="tag" value="internal"/>`. |
| `seeders`, `leechers`, `completed` | no | A snapshot of the counts, each 0 or more. A missing one counts as 0. |
| `observed_at` | with a snapshot | When the counts were seen, RFC 3339. Required if any of the three counts is given. A snapshot older than 30 days is not served as the seeder count. |

Example JSONL row (wrapped here; write it on one line):

```json
{"torrent_id": 5001, "title": "Example Show S01E02 (29 Nov 2026) [1080p mp4 subs]",
 "published_at": "2026-11-29T20:00:00Z", "type": "HD1080p", "size": "1.20 GiB",
 "category": "Entertainment", "seeders": 12, "leechers": 1, "completed": 340,
 "observed_at": "2026-11-30T09:00:00Z"}
```

Example CSV:

```csv
torrent_id,title,published_at,type,size,category
5001,"Example Show S01E02 (29 Nov 2026) [1080p mp4 subs]",2026-11-29T20:00:00Z,HD1080p,1.20 GiB,Entertainment
```

## What happens to each row

- A row for a torrent id that is not stored is inserted, with the source `import`.
- A row for an id that is already stored changes nothing, except that it fills a missing TVDB id,
  TMDB id, `internal` flag, infohash or snapshot. Feed data always wins: an imported row never overwrites a title, size or
  any other field of a row the feed supplied. Such a row counts as a duplicate.
- A bad row is skipped and recorded in the rejects file. The rest of the file is still applied.

The command prints the new, duplicate and rejected counts. Importing the same file twice therefore
reports all duplicates the second time and changes nothing.

## Rejects

Rejected rows go to `<file>.rejects.jsonl`, next to the import file, one JSON object per line:

```json
{"line":4,"reason":"published_at: want RFC 3339 such as 2026-11-29T20:00:00Z, got \"29/11/2026\""}
```

`line` is the line number in the file (for CSV, the line where the record starts; the header is
line 1). The reason names the field. Fix the rows and import them again: the rows that were already
applied are duplicates and change nothing. The rejects file is emptied when a run starts from the
beginning of the file and appended to when a run resumes.

## Stopping and resuming

The command records a checkpoint after every batch: the SHA-256 of the file and the last line
applied. If it is stopped (Ctrl-C, a restart, a crash), run the same command on the same file to
resume after the last checkpoint. A resumed run reports the totals for the whole file. Changing
the file changes its hash, so an edited file starts again from the top; rows already stored are
duplicates. A file that finished is applied again from the top if you run it again.

## Export

`rss2torznab export --since 24h` writes the releases first seen in that window as tab-separated
values: the raw title, the category id and the type. This is the input of
`rss2torznab normalise`. `--since` takes Go durations (`36h`) or whole days (`7d`).
