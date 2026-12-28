CREATE TABLE series_artwork (
  series_id INTEGER PRIMARY KEY REFERENCES series(id) ON DELETE CASCADE,
  checked_at INTEGER NOT NULL,
  details TEXT NOT NULL
);

CREATE TABLE ratings (
  subject_id INTEGER PRIMARY KEY CHECK(subject_id > 0),
  score INTEGER NOT NULL CHECK(score BETWEEN 0 AND 10),
  updated_at INTEGER NOT NULL,
  pending INTEGER NOT NULL,
  -- A request may have arrived even if its response was lost.
  may_have_score INTEGER NOT NULL
);
