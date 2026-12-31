CREATE TABLE sync_subjects (
  owner INTEGER NOT NULL, subject INTEGER NOT NULL,
  pending INTEGER NOT NULL, record TEXT NOT NULL,
  checked INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (owner,subject)
);
CREATE INDEX sync_pending ON sync_subjects(owner,subject) WHERE pending=1;
CREATE INDEX sync_due ON sync_subjects(owner,checked) WHERE status>0;
CREATE TABLE sync_status (owner INTEGER PRIMARY KEY, state TEXT NOT NULL);

-- Never guess which account owned an old rating, even a pending one.
INSERT INTO sync_subjects(owner,subject,pending,record) SELECT 0,subject_id,pending,
  json_object('Subject',json_object('ID',subject_id),'Score',
    json_object('Value',score,'Dirty',json(CASE WHEN pending THEN 'true' ELSE 'false' END),
    'Changed',strftime('%Y-%m-%dT%H:%M:%S',updated_at/1000000000,'unixepoch') || printf('.%09dZ',updated_at%1000000000)))
  FROM ratings;
DROP TABLE ratings;

CREATE TABLE sync_watch (
  id INTEGER PRIMARY KEY AUTOINCREMENT, owner INTEGER NOT NULL,
  episode INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  watched INTEGER NOT NULL, manual INTEGER NOT NULL, at INTEGER NOT NULL,
  UNIQUE(owner,episode)
);
INSERT INTO sync_watch(owner,episode,watched,manual,at)
  SELECT 0,episode_id,watched,origin='manual',updated_at FROM episode_watch w
  WHERE origin='manual' OR NOT EXISTS (
    SELECT 1 FROM episode_assets a JOIN episode_assets b ON b.asset_id=a.asset_id
    WHERE a.episode_id=w.episode_id AND b.episode_id!=a.episode_id
  );

-- A projection, never a play. No remote edit writes history, counters or progress.
CREATE TABLE sync_projection (
  owner INTEGER NOT NULL, subject INTEGER NOT NULL,
  episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  watched INTEGER NOT NULL, at INTEGER NOT NULL,
  PRIMARY KEY (owner,episode_id)
);
CREATE INDEX sync_project_subject ON sync_projection(owner,subject);
