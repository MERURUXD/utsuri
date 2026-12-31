CREATE TABLE season_tracks (
  season_id INTEGER PRIMARY KEY REFERENCES seasons(id) ON DELETE CASCADE,
  audio_lang TEXT NOT NULL DEFAULT '',
  subtitle_lang TEXT NOT NULL DEFAULT '',
  subtitle_off INTEGER NOT NULL DEFAULT 0,
  subtitle_external INTEGER NOT NULL DEFAULT 0
);
