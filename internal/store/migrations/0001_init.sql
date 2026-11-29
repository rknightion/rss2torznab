CREATE TABLE releases (
  torrent_id       INTEGER PRIMARY KEY,
  raw_title        TEXT NOT NULL,
  category_id      INTEGER,
  category_name    TEXT NOT NULL DEFAULT '',
  type             TEXT NOT NULL DEFAULT '',
  size_bytes       INTEGER NOT NULL DEFAULT 0,
  uploader         TEXT,
  published_at     INTEGER NOT NULL,
  info_url         TEXT NOT NULL DEFAULT '',
  freeleech        INTEGER,
  double_upload    INTEGER,
  source           TEXT NOT NULL,
  first_seen_at    INTEGER NOT NULL,
  last_seen_at     INTEGER NOT NULL,
  seen_count       INTEGER NOT NULL DEFAULT 1,
  gone_at          INTEGER,
  tvdb_id          INTEGER,
  tvdb_source      TEXT NOT NULL DEFAULT '',
  infohash         TEXT,
  snap_seeders     INTEGER,
  snap_leechers    INTEGER,
  snap_completed   INTEGER,
  snap_observed_at INTEGER,
  name_fold        TEXT NOT NULL DEFAULT '',
  ep_title_fold    TEXT NOT NULL DEFAULT '',
  country          TEXT NOT NULL DEFAULT '',
  season           INTEGER,
  episode_from     INTEGER,
  episode_to       INTEGER,
  air_date         TEXT,
  year             INTEGER,
  is_pack          INTEGER NOT NULL DEFAULT 0,
  forms            INTEGER NOT NULL DEFAULT 0,
  norm_version     INTEGER NOT NULL DEFAULT 0,
  profile_hash     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX releases_published ON releases (published_at DESC, torrent_id DESC);
CREATE INDEX releases_name ON releases (name_fold);
CREATE INDEX releases_air ON releases (air_date);
CREATE INDEX releases_season ON releases (season, episode_from);
CREATE INDEX releases_tvdb ON releases (tvdb_id);

CREATE TABLE feed_state (
  feed            TEXT PRIMARY KEY,
  next_poll_at    INTEGER,
  last_attempt_at INTEGER,
  last_success_at INTEGER,
  max_torrent_id  INTEGER NOT NULL DEFAULT 0,
  last_ids        TEXT NOT NULL DEFAULT '[]',
  last_status     TEXT NOT NULL DEFAULT '',
  failures        INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE gate_state (
  id                   INTEGER PRIMARY KEY CHECK (id = 1),
  last_request_at      INTEGER,
  blocked_until        INTEGER,
  failures             INTEGER NOT NULL DEFAULT 0,
  reason               TEXT NOT NULL DEFAULT '',
  auth_failed          INTEGER NOT NULL DEFAULT 0,
  auth_key_fingerprint TEXT NOT NULL DEFAULT ''
);

CREATE TABLE gaps (
  id          INTEGER PRIMARY KEY,
  feed        TEXT NOT NULL,
  from_id     INTEGER NOT NULL,
  to_id       INTEGER NOT NULL,
  detected_at INTEGER NOT NULL
);

CREATE TABLE import_runs (
  sha256      TEXT PRIMARY KEY,
  path        TEXT NOT NULL,
  last_line   INTEGER NOT NULL DEFAULT 0,
  new         INTEGER NOT NULL DEFAULT 0,
  duplicate   INTEGER NOT NULL DEFAULT 0,
  rejected    INTEGER NOT NULL DEFAULT 0,
  started_at  INTEGER,
  finished_at INTEGER
);

CREATE TABLE catalogue (
  tvdb_id      INTEGER PRIMARY KEY,
  title        TEXT NOT NULL,
  series_type  TEXT NOT NULL,
  titles_fold  TEXT NOT NULL,
  refreshed_at INTEGER NOT NULL
);
