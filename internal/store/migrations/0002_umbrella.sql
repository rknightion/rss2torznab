CREATE TABLE umbrella_episodes (
  tvdb_id  INTEGER NOT NULL,
  season   INTEGER NOT NULL,
  episode  INTEGER NOT NULL,
  air_date TEXT NOT NULL,
  title    TEXT NOT NULL,
  PRIMARY KEY (tvdb_id, season, episode)
);
