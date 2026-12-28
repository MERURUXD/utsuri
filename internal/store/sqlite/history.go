package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"time"

	"utsuri/internal/domain"
)

// played is what counts as the same thing seen twice: an episode in any
// version, or a file that belongs to none.
type played struct {
	episode domain.EpisodeID
	asset   domain.AssetID
}

func playedOf(h domain.WatchHistory) played {
	if h.EpisodeID != nil {
		return played{episode: *h.EpisodeID}
	}
	return played{asset: h.AssetID}
}

const (
	playLength = "coalesce(nullif(p.duration,0),json_extract(a.info_json,'$.Duration')/1000000,0)"
	playFrom   = " FROM history h JOIN assets a ON a.id=h.asset_id LEFT JOIN progress p ON p.asset_id=h.asset_id "
	// Any version of an episode will do, as playing it takes one that is there.
	playFiles = `(SELECT CASE WHEN coalesce(max(x.available AND r.online),0) THEN '' WHEN coalesce(max(NOT r.online),0) THEN 'offline' ELSE 'missing' END
 FROM sources x JOIN library_roots r ON r.id=x.root_id WHERE x.asset_id=h.asset_id OR x.asset_id IN (SELECT asset_id FROM episode_assets WHERE episode_id=h.episode_id))`
	playSeen = `(coalesce(p.completed OR p.position>0,0) OR EXISTS(SELECT 1 FROM episode_watch w WHERE w.episode_id=h.episode_id AND w.watched)
 OR EXISTS(SELECT 1 FROM episode_assets l JOIN progress o ON o.asset_id=l.asset_id WHERE l.episode_id=h.episode_id AND (o.completed OR o.position>0)))`
)

func (s *Store) Plays(ctx context.Context, since, before time.Time, limit int) ([]domain.Play, error) {
	from, to := int64(math.MinInt64), int64(math.MaxInt64)
	if !since.IsZero() {
		from = since.UnixMilli()
	}
	if !before.IsZero() {
		to = before.UnixMilli()
	}
	if limit <= 0 {
		limit = -1
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fail(err)
	}
	defer tx.Rollback()
	out, err := collect(ctx, tx, func(r row) (domain.Play, error) {
		var v domain.Play
		var length int64
		err := readHistory(r, &v.History, &v.Name, &length, &v.Seen, &v.File)
		v.Length = duration(length)
		v.Finished = s.policy.Finished(v.History, v.Length)
		return v, err
	}, "SELECT h.*,a.original_name,"+playLength+","+playSeen+","+playFiles+playFrom+"WHERE h.started_at>=? AND h.started_at<? ORDER BY h.started_at DESC,h.id DESC LIMIT ?", from, to, limit)
	if err != nil {
		return nil, err
	}
	if err := nameHistory(ctx, tx, len(out), func(i int) *domain.HistoryItem { return &out[i].HistoryItem }); err != nil {
		return nil, err
	}
	first, err := s.firstFinished(ctx, tx, out)
	if err != nil {
		return nil, err
	}
	for i := range out {
		h := out[i].History
		if f, ok := first[playedOf(h)]; ok {
			out[i].Again = f.StartedAt.Before(h.StartedAt) || f.StartedAt.Equal(h.StartedAt) && f.ID < h.ID
		}
	}
	return out, nil
}

// firstFinished finds the first finished play of everything in list, however
// long ago it was.
func (s *Store) firstFinished(ctx context.Context, tx *sql.Tx, list []domain.Play) (map[played]domain.WatchHistory, error) {
	var episodes, assets []int64
	asked := map[played]bool{}
	for _, v := range list {
		k := playedOf(v.History)
		if asked[k] {
			continue
		}
		asked[k] = true
		if k.episode != 0 {
			episodes = append(episodes, int64(k.episode))
		} else {
			assets = append(assets, int64(k.asset))
		}
	}
	inEpisodes, err := json.Marshal(append([]int64{}, episodes...))
	if err != nil {
		return nil, fail(err)
	}
	inAssets, err := json.Marshal(append([]int64{}, assets...))
	if err != nil {
		return nil, fail(err)
	}
	first := map[played]domain.WatchHistory{}
	_, err = collect(ctx, tx, func(r row) (struct{}, error) {
		var h domain.WatchHistory
		var length int64
		err := readHistory(r, &h, &length)
		if _, ok := first[playedOf(h)]; !ok && s.policy.Finished(h, duration(length)) {
			first[playedOf(h)] = h
		}
		return struct{}{}, err
	}, "SELECT h.*,"+playLength+playFrom+`WHERE h.episode_id IN (SELECT value FROM json_each(?))
 OR h.episode_id IS NULL AND h.asset_id IN (SELECT value FROM json_each(?)) ORDER BY h.started_at,h.id`, string(inEpisodes), string(inAssets))
	return first, err
}

func (s *Store) DeleteHistory(ctx context.Context, ids []domain.HistoryID) ([]domain.WatchHistory, error) {
	var out []domain.WatchHistory
	err := s.write(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			gone, err := collect(ctx, tx, func(r row) (domain.WatchHistory, error) {
				var h domain.WatchHistory
				err := readHistory(r, &h)
				return h, err
			}, "DELETE FROM history WHERE id=? RETURNING *", id)
			if err != nil {
				return err
			}
			out = append(out, gone...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RestoreHistory puts rows back under their old IDs, which are never given out
// again. Merging series may have taken an episode away since: then the row
// belongs to where its file went. A row whose file left the library stays gone.
func (s *Store) RestoreHistory(ctx context.Context, rows []domain.WatchHistory) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		for _, h := range rows {
			if _, err := tx.ExecContext(ctx, `INSERT INTO history(id,asset_id,episode_id,started_at,ended_at,start_pos,end_pos,played,reason)
 SELECT ?1,a.id,CASE WHEN ?2 IS NULL OR EXISTS(SELECT 1 FROM episodes WHERE id=?2) THEN ?2 ELSE (SELECT episode_id FROM episode_assets WHERE asset_id=a.id ORDER BY ordinal,episode_id LIMIT 1) END,?3,?4,?5,?6,?7,?8
 FROM assets a WHERE a.id=?9 ON CONFLICT(id) DO NOTHING`, h.ID, h.EpisodeID, h.StartedAt.UnixMilli(), stamp(h.EndedAt), h.StartPos.Milliseconds(), h.EndPos.Milliseconds(), h.Played.Milliseconds(), h.Reason, h.AssetID); err != nil {
				return fail(err)
			}
		}
		return nil
	})
}
