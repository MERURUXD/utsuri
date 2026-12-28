-- The season that the subject of the series covers, 0 while undecided.
ALTER TABLE series_metadata ADD COLUMN season INTEGER NOT NULL DEFAULT 0;
-- Subjects of the other seasons, and further parts of a season. subject_id is 0
-- when none fits or the user wants none.
CREATE TABLE season_subjects (
  series_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  season INTEGER NOT NULL, subject_id INTEGER NOT NULL,
  origin TEXT NOT NULL, checked_at INTEGER NOT NULL, details TEXT NOT NULL,
  PRIMARY KEY (series_id, season, subject_id)
);
CREATE INDEX season_subjects_subject ON season_subjects(subject_id);
