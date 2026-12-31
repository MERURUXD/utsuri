package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"utsuri/internal/domain"
)

// Scope belongs to this open handle only. Another process may have no account.
func (s *Store) SetSyncOwner(id int) { s.owner.Store(int64(id)) }

func (s *Store) SyncState(ctx context.Context, owner int) (domain.SyncStatus, error) {
	var v domain.SyncStatus
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT state FROM sync_status WHERE owner=?", owner).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(data), &v)
	}
	return v, fail(err)
}

func (s *Store) SaveSyncState(ctx context.Context, owner int, status domain.SyncStatus) error {
	data, err := json.Marshal(status)
	if err != nil {
		return fail(err)
	}
	_, err = s.db.ExecContext(ctx, "INSERT OR REPLACE INTO sync_status VALUES(?,?)", owner, string(data))
	return fail(err)
}

func readSyncRecord(row row) (domain.SyncRecord, error) {
	var r domain.SyncRecord
	var data string
	if err := row.Scan(&data); err != nil {
		return r, err
	}
	return r, json.Unmarshal([]byte(data), &r)
}

func (s *Store) SyncRecords(ctx context.Context, owner int, pending bool) ([]domain.SyncRecord, error) {
	q := "SELECT record FROM sync_subjects WHERE owner=?"
	if pending {
		q += " AND pending=1"
	}
	return collect(ctx, s.db, readSyncRecord, q+" ORDER BY subject", owner)
}

// DueSync fills a bounded amount of the backlog on each pass. Newest edits
// are handled separately, before these low priority reads.
func (s *Store) DueSync(ctx context.Context, owner int, active, old time.Time, limit int) ([]domain.SyncRecord, error) {
	return collect(ctx, s.db, readSyncRecord, `SELECT record FROM sync_subjects WHERE owner=? AND status>0 AND pending=0 AND checked<=?
 AND (checked<=? OR status=? OR subject IN (
 SELECT subject_id FROM series_metadata UNION SELECT subject_id FROM season_subjects))
 ORDER BY CASE WHEN status=? OR subject IN (
 SELECT subject_id FROM series_metadata UNION SELECT subject_id FROM season_subjects) THEN 0 ELSE 1 END,checked,subject LIMIT ?`,
		owner, active.UnixMilli(), old.UnixMilli(), domain.Doing, domain.Doing, limit)
}

func syncRecord(ctx context.Context, db database, owner, id int) (domain.SyncRecord, error) {
	r, err := readSyncRecord(db.QueryRowContext(ctx, "SELECT record FROM sync_subjects WHERE owner=? AND subject=?", owner, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SyncRecord{Subject: domain.Subject{ID: id}}, nil
	}
	return r, fail(err)
}

func (s *Store) SyncRecord(ctx context.Context, owner, id int) (domain.SyncRecord, error) {
	return syncRecord(ctx, s.db, owner, id)
}

// EditSync serializes short local edits with incoming batches. The callback
// must not perform I/O. A watch receipt is consumed only by the transaction
// that queued the exact edit, never a later toggle of the same episode.
func (s *Store) EditSync(ctx context.Context, owner int, ids []int, receipt int64, edit func(*domain.SyncRecord)) error {
	return s.editSync(ctx, owner, ids, receipt, nil, edit)
}

// Only a fresh, unambiguous mapping may publish episode state. Subject-only
// edits (such as a rating) never resurrect invalidated season projections.
func (s *Store) EditMappedSync(ctx context.Context, owner, subject int, targets map[int]domain.EpisodeID, edit func(*domain.SyncRecord)) error {
	return s.editSync(ctx, owner, []int{subject}, 0, targets, edit)
}

func (s *Store) editSync(ctx context.Context, owner int, ids []int, receipt int64, targets map[int]domain.EpisodeID, edit func(*domain.SyncRecord)) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if receipt != 0 {
			res, err := tx.ExecContext(ctx, "DELETE FROM sync_watch WHERE owner=? AND id=?", owner, receipt)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return err
			}
		}
		for _, id := range ids {
			r, err := syncRecord(ctx, tx, owner, id)
			if err != nil {
				return err
			}
			hadEpisodes := len(r.Episodes) > 0
			if r.Episodes == nil {
				r.Episodes = make(map[int]*domain.SyncedEpisode)
			}
			edit(&r)
			data, err := json.Marshal(r)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO sync_subjects VALUES(?,?,?,?,?,?)", owner, id, r.Pending(), string(data), r.Checked.UnixMilli(), r.Status.Value); err != nil {
				return err
			}
			if targets == nil && (!hadEpisodes || len(r.Episodes) > 0) {
				continue
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM sync_projection WHERE owner=? AND subject=?", owner, id); err != nil {
				return err
			}
			for key, ep := range r.Episodes {
				if ep.Local == 0 || targets[key] != ep.Local || !ep.Project && ep.Value != 2 {
					continue
				}
				if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO sync_projection
 SELECT ?,?,id,?,? FROM episodes WHERE id=? AND ? IN (
 SELECT subject_id FROM series_metadata WHERE series_id=episodes.series_id
 UNION SELECT subject_id FROM season_subjects WHERE series_id=episodes.series_id)
 AND NOT EXISTS(SELECT 1 FROM sync_watch WHERE owner=? AND sync_watch.episode=episodes.id)`, owner, id, ep.Value == 2, ep.Changed.UnixMilli(), ep.Local, id, owner); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Store) WatchChanges(ctx context.Context, owner int) ([]domain.WatchChange, error) {
	return collect(ctx, s.db, func(row row) (v domain.WatchChange, err error) {
		var at int64
		err = row.Scan(&v.ID, &v.Episode, &v.Watched, &v.Manual, &at)
		v.At = instant(at)
		return
	}, "SELECT id,episode,watched,manual,at FROM sync_watch WHERE owner=? ORDER BY id", owner)
}
