-- Bind a bgm.tv subject, also for shows not in the library yet. A reset keeps
-- its revision so a lookup started before a change and reset cannot win.
CREATE TABLE danmaku_seasons (
  subject_id INTEGER PRIMARY KEY CHECK (subject_id > 0),
  work_id INTEGER NOT NULL CHECK (work_id >= 0), -- zero follows bgm.tv
  title TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL CHECK (revision >= 0),
  mapped_work_id INTEGER NOT NULL DEFAULT 0,
  mapping_key TEXT NOT NULL DEFAULT '',
  refresh_revision INTEGER NOT NULL DEFAULT 0,
  mapping_revision INTEGER NOT NULL DEFAULT 0
);

-- Old and manually chosen links remain unscoped.
ALTER TABLE danmaku_links ADD COLUMN work_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE danmaku_links ADD COLUMN local_episode INTEGER NOT NULL DEFAULT 0;
ALTER TABLE danmaku_links ADD COLUMN subject_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE danmaku_links ADD COLUMN subject_episode INTEGER NOT NULL DEFAULT 0;
ALTER TABLE danmaku_links ADD COLUMN season_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE danmaku_links ADD COLUMN mapping_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE danmaku_links ADD COLUMN match_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE danmaku_links ADD COLUMN shared_work INTEGER NOT NULL DEFAULT 0;
CREATE INDEX danmaku_links_subject ON danmaku_links(subject_id) WHERE origin='auto';
