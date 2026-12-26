-- AUTOINCREMENT keeps a deleted row's ID from being reused: a running scan or
-- player may still hold it, and external_ids refers to IDs without a foreign key.
-- Durations are integer milliseconds; timestamps are Unix milliseconds UTC.
CREATE TABLE library_roots (
  id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT NOT NULL UNIQUE, online INTEGER NOT NULL DEFAULT 1,
  added_at INTEGER NOT NULL, last_scan_at INTEGER
);
CREATE TABLE series (
  id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL, original_title TEXT NOT NULL DEFAULT '',
  match_key TEXT NOT NULL, -- normalized title used by automatic matching
  kind TEXT NOT NULL DEFAULT 'unknown', year INTEGER NOT NULL DEFAULT 0, air_date TEXT NOT NULL DEFAULT '',
  cover_path TEXT NOT NULL DEFAULT '', favorite INTEGER NOT NULL DEFAULT 0, origin TEXT NOT NULL DEFAULT 'auto',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
CREATE INDEX series_match_key ON series(match_key);
-- match_key is not unique here: remakes may legitimately share a title.
CREATE TABLE series_aliases (
  series_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  alias TEXT NOT NULL, match_key TEXT NOT NULL, PRIMARY KEY (series_id, alias)
);
CREATE INDEX series_aliases_key ON series_aliases(match_key);
CREATE TABLE seasons (
  id INTEGER PRIMARY KEY AUTOINCREMENT, series_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  number INTEGER, title TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX seasons_number ON seasons(series_id, number) WHERE number IS NOT NULL;
CREATE TABLE episodes (
  id INTEGER PRIMARY KEY AUTOINCREMENT, series_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  season_id INTEGER REFERENCES seasons(id) ON DELETE SET NULL,
  kind TEXT NOT NULL DEFAULT 'regular', number REAL, absolute REAL,
  title TEXT NOT NULL DEFAULT '', air_date TEXT NOT NULL DEFAULT '', origin TEXT NOT NULL DEFAULT 'auto'
);
CREATE UNIQUE INDEX episodes_slot ON episodes(series_id, ifnull(season_id, 0), kind, number) WHERE number IS NOT NULL;
CREATE TABLE episode_watch (
  episode_id INTEGER PRIMARY KEY REFERENCES episodes(id) ON DELETE CASCADE,
  watched INTEGER NOT NULL DEFAULT 0, count INTEGER NOT NULL DEFAULT 0, origin TEXT NOT NULL DEFAULT 'auto',
  watched_at INTEGER, updated_at INTEGER NOT NULL
);
CREATE TABLE assets (
  id INTEGER PRIMARY KEY AUTOINCREMENT, size INTEGER NOT NULL, hash TEXT NOT NULL, original_name TEXT NOT NULL,
  release_json TEXT NOT NULL DEFAULT '{}', info_json TEXT NOT NULL DEFAULT '{}',
  match TEXT NOT NULL DEFAULT 'pending', confidence REAL NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL, UNIQUE (size, hash)
);
CREATE TABLE episode_assets (
  episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  asset_id INTEGER NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
  ordinal INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (episode_id, asset_id)
);
CREATE INDEX episode_assets_asset ON episode_assets(asset_id);
CREATE TABLE sources (
  id INTEGER PRIMARY KEY AUTOINCREMENT, asset_id INTEGER NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
  root_id INTEGER NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
  rel_path TEXT NOT NULL, size INTEGER NOT NULL, mod_time INTEGER NOT NULL, -- mod_time: Unix nanoseconds
  available INTEGER NOT NULL DEFAULT 1, last_seen INTEGER NOT NULL, UNIQUE (root_id, rel_path)
);
CREATE INDEX sources_asset ON sources(asset_id);
CREATE TABLE progress (
  asset_id INTEGER PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
  position INTEGER NOT NULL, duration INTEGER NOT NULL, coverage_json TEXT NOT NULL DEFAULT '[]',
  completed INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
);
CREATE INDEX progress_updated ON progress(updated_at);
CREATE TABLE history (
  id INTEGER PRIMARY KEY AUTOINCREMENT, asset_id INTEGER NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
  episode_id INTEGER REFERENCES episodes(id) ON DELETE SET NULL,
  started_at INTEGER NOT NULL, ended_at INTEGER, start_pos INTEGER NOT NULL DEFAULT 0,
  end_pos INTEGER NOT NULL DEFAULT 0, played INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX history_started ON history(started_at);
CREATE TABLE asset_prefs (
  asset_id INTEGER PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
  audio_lang TEXT NOT NULL DEFAULT '', subtitle_lang TEXT NOT NULL DEFAULT '', subtitle_path TEXT NOT NULL DEFAULT '',
  subtitle_off INTEGER NOT NULL DEFAULT 0, subtitle_delay INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE external_ids (
  entity TEXT NOT NULL, entity_id INTEGER NOT NULL, provider TEXT NOT NULL, value TEXT NOT NULL,
  PRIMARY KEY (entity, entity_id, provider)
);
CREATE INDEX external_ids_lookup ON external_ids(provider, value);
