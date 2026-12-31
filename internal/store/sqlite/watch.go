package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/watch"
)

const episodeCols = "e.id,e.series_id,e.season_id,e.kind,e.number,e.absolute,e.title,e.air_date,e.origin"

func episodeFields(e *domain.Episode) []any {
	return []any{&e.ID, &e.SeriesID, &e.SeasonID, &e.Kind, &e.Number, &e.Absolute, &e.Title, &e.AirDate, &e.Origin}
}

func readEpisode(r row) (domain.Episode, error) {
	var e domain.Episode
	err := r.Scan(episodeFields(&e)...)
	return e, err
}

func linked(ctx context.Context, db database, id domain.AssetID) ([]domain.Episode, error) {
	return collect(ctx, db, readEpisode, "SELECT "+episodeCols+" FROM episodes e JOIN episode_assets l ON e.id=l.episode_id WHERE l.asset_id=? ORDER BY l.ordinal,e.id", id)
}

func (s *Store) EpisodesOfAsset(ctx context.Context, id domain.AssetID) ([]domain.Episode, error) {
	return linked(ctx, s.db, id)
}

func readProgress(id domain.AssetID, pos, dur int64, coverage string, completed bool, updated int64) (*domain.PlaybackProgress, error) {
	p := &domain.PlaybackProgress{AssetID: id, Position: duration(pos), Duration: duration(dur), Completed: completed, UpdatedAt: instant(updated)}
	if err := json.Unmarshal([]byte(coverage), &p.Coverage); err != nil {
		return nil, fail(err)
	}
	return p, nil
}

func (s *Store) Progress(ctx context.Context, id domain.AssetID) (*domain.PlaybackProgress, error) {
	var pos, dur, updated int64
	var coverage string
	var completed bool
	err := s.db.QueryRowContext(ctx, "SELECT position,duration,coverage_json,completed,updated_at FROM progress WHERE asset_id=?", id).Scan(&pos, &dur, &coverage, &completed, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fail(err)
	}
	return readProgress(id, pos, dur, coverage, completed, updated)
}

func (s *Store) StartHistory(ctx context.Context, h domain.WatchHistory) (domain.HistoryID, error) {
	var id domain.HistoryID
	err := s.db.QueryRowContext(ctx, `INSERT INTO history(asset_id,episode_id,started_at,ended_at,start_pos,end_pos,played,reason) VALUES(?,?,?,?,?,?,?,?) RETURNING id`, h.AssetID, h.EpisodeID, h.StartedAt.UnixMilli(), stamp(h.EndedAt), h.StartPos.Milliseconds(), h.EndPos.Milliseconds(), h.Played.Milliseconds(), h.Reason).Scan(&id)
	return id, fail(err)
}

func (s *Store) SaveCheckpoint(ctx context.Context, c watch.Checkpoint) error {
	p, h := c.Progress, c.History
	if h.ID == 0 || h.AssetID != 0 && h.AssetID != p.AssetID {
		return domain.E(domain.CodeInvalidArgument, "checkpoint", nil)
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = c.At
	}
	data, err := json.Marshal(p.Coverage)
	if err != nil {
		return fail(err)
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		// The row is gone if the user cleared the history meanwhile. It stays gone.
		if _, err := tx.ExecContext(ctx, "UPDATE history SET ended_at=?,end_pos=?,played=?,reason=? WHERE id=? AND asset_id=?", stamp(h.EndedAt), h.EndPos.Milliseconds(), h.Played.Milliseconds(), h.Reason, h.ID, p.AssetID); err != nil {
			return fail(err)
		}
		if err := change(ctx, tx, "INSERT OR REPLACE INTO progress VALUES(?,?,?,?,?,?)", p.AssetID, p.Position.Milliseconds(), p.Duration.Milliseconds(), string(data), p.Completed, p.UpdatedAt.UnixMilli()); err != nil {
			return err
		}
		if c.Completed {
			owner := s.owner.Load()
			if c.Owner != nil {
				owner = int64(*c.Owner)
			}
			// One file spanning several episodes has no per-episode coverage.
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO sync_watch(owner,episode,watched,manual,at)
 SELECT ?,min(episode_id),1,0,? FROM episode_assets WHERE asset_id=? HAVING count(*)=1`, owner, c.At.UnixMilli(), p.AssetID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM sync_projection WHERE episode_id IN (SELECT episode_id FROM episode_assets WHERE asset_id=?) AND owner=?", p.AssetID, owner); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO episode_watch SELECT episode_id,1,1,'auto',?,? FROM episode_assets WHERE asset_id=? ON CONFLICT(episode_id) DO UPDATE SET watched=1,count=count+1,origin='auto',watched_at=excluded.watched_at,updated_at=excluded.updated_at`, c.At.UnixMilli(), c.At.UnixMilli(), p.AssetID); err != nil {
				return fail(err)
			}
		}
		return nil
	})
}

func (s *Store) RecoverHistory(ctx context.Context) (int, error) {
	r, err := s.db.ExecContext(ctx, `UPDATE history SET reason='interrupted',ended_at=max(started_at,coalesce((SELECT updated_at FROM progress WHERE asset_id=history.asset_id),started_at)) WHERE ended_at IS NULL AND reason=''`)
	if err != nil {
		return 0, fail(err)
	}
	n, err := r.RowsAffected()
	return int(n), fail(err)
}

func (s *Store) SetWatched(ctx context.Context, id domain.EpisodeID, watched bool, at time.Time) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		owner := s.owner.Load()
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO sync_watch(owner,episode,watched,manual,at)
 SELECT ?,id,?,1,? FROM episodes WHERE id=?`, owner, watched, at.UnixMilli(), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sync_projection WHERE owner=? AND episode_id=?", owner, id); err != nil {
			return err
		}
		var when any
		if watched {
			when = at.UnixMilli()
		}
		if err := change(ctx, tx, `INSERT INTO episode_watch SELECT id,?,?,'manual',?,? FROM episodes WHERE id=?
 ON CONFLICT(episode_id) DO UPDATE SET watched=excluded.watched,count=max(count,excluded.count),origin='manual',watched_at=excluded.watched_at,updated_at=excluded.updated_at`, watched, watched, when, at.UnixMilli(), id); err != nil {
			return err
		}
		q := "DELETE FROM progress"
		if watched {
			q = "UPDATE progress SET completed=1,updated_at=?"
		}
		q += ` WHERE asset_id IN (SELECT asset_id FROM episode_assets WHERE episode_id=?)
 AND NOT EXISTS(SELECT 1 FROM episode_assets l LEFT JOIN episode_watch w ON w.episode_id=l.episode_id WHERE l.asset_id=progress.asset_id AND l.episode_id<>?`
		if watched {
			_, err := tx.ExecContext(ctx, q+" AND coalesce(w.watched,0)=0)", at.UnixMilli(), id, id)
			return err
		}
		_, err := tx.ExecContext(ctx, q+")", id, id)
		return err
	})
}

func (s *Store) ClearHistory(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM history")
	return fail(err)
}

func (s *Store) History(ctx context.Context, limit, offset int) ([]domain.HistoryItem, error) {
	if limit <= 0 {
		limit = -1
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fail(err)
	}
	defer tx.Rollback()
	items, err := collect(ctx, tx, func(r row) (domain.HistoryItem, error) {
		var item domain.HistoryItem
		err := readHistory(r, &item.History, &item.Name)
		return item, err
	}, "SELECT h.*,a.original_name FROM history h JOIN assets a ON a.id=h.asset_id ORDER BY h.started_at DESC,h.id DESC LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		return nil, err
	}
	return items, nameHistory(ctx, tx, len(items), func(i int) *domain.HistoryItem { return &items[i] })
}

// readHistory reads h.*, and then what follows it.
func readHistory(r row, h *domain.WatchHistory, more ...any) error {
	var start, pos, end, played int64
	var ended *int64
	err := r.Scan(append([]any{&h.ID, &h.AssetID, &h.EpisodeID, &start, &ended, &pos, &end, &played, &h.Reason}, more...)...)
	h.StartedAt = instant(start)
	h.EndedAt = optional(ended)
	h.StartPos = duration(pos)
	h.EndPos = duration(end)
	h.Played = duration(played)
	return err
}

// nameHistory adds the series and the episode to n rows.
func nameHistory(ctx context.Context, tx *sql.Tx, n int, at func(int) *domain.HistoryItem) error {
	series := map[domain.SeriesID]*domain.Series{}
	for i := range n {
		item := at(i)
		if item.History.EpisodeID == nil {
			continue
		}
		e, err := readEpisode(tx.QueryRowContext(ctx, "SELECT "+episodeCols+" FROM episodes e WHERE id=?", item.History.EpisodeID))
		if err != nil {
			return fail(err)
		}
		item.Episode = &e
		if series[e.SeriesID] == nil {
			v, err := readSeries(tx.QueryRowContext(ctx, "SELECT "+seriesCols+" FROM series s WHERE s.id=?", e.SeriesID))
			if err != nil {
				return fail(err)
			}
			series[e.SeriesID] = &v
		}
		item.Series = series[e.SeriesID]
	}
	return nil
}
