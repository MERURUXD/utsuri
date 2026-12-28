-- Which comment library of the danmaku service a video belongs to.
CREATE TABLE danmaku_links (
  asset_id INTEGER PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
  episode_id INTEGER NOT NULL, title TEXT NOT NULL DEFAULT '',
  shift INTEGER NOT NULL DEFAULT 0, origin TEXT NOT NULL DEFAULT 'auto' -- shift: milliseconds
);
