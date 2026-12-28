CREATE TABLE series_metadata (
  series_id INTEGER PRIMARY KEY REFERENCES series(id) ON DELETE CASCADE,
  subject_id INTEGER NOT NULL, origin TEXT NOT NULL, checked_at INTEGER NOT NULL,
  details TEXT NOT NULL, applied TEXT NOT NULL
);
CREATE INDEX series_metadata_subject ON series_metadata(subject_id);

-- A merge also makes a series manual, but only an explicit rename takes
-- ownership of the title, even when the user chose the displayed name.
CREATE TRIGGER metadata_rename AFTER UPDATE OF title ON series
WHEN NEW.origin='manual'
BEGIN
  UPDATE series_metadata SET applied=json_remove(applied,'$.Title') WHERE series_id=NEW.id;
END;
