-- What was looked at without being in the library, so that it opens at once.
CREATE TABLE seen_subjects (
  subject_id INTEGER PRIMARY KEY,
  opened_at INTEGER NOT NULL,
  subject TEXT NOT NULL DEFAULT '{}',
  episodes TEXT NOT NULL DEFAULT '[]',
  episodes_at INTEGER NOT NULL DEFAULT 0,
  artwork TEXT NOT NULL DEFAULT '{}',
  artwork_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX seen_subjects_opened ON seen_subjects(opened_at);
