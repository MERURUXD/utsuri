package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

// PlaceDownloadEpisode reconciles the scan's guess with a confirmed single
// episode. Read the link, the numbering and the asset's match under the same
// write lock so a concurrent manual correction always wins.
func (s *Store) PlaceDownloadEpisode(ctx context.Context, path string, subject, episode int) (handled bool, err error) {
	handled = true
	err = s.write(ctx, func(tx *sql.Tx) error {
		var aid domain.AssetID
		var match domain.MatchState
		err := tx.QueryRowContext(ctx, `SELECT a.id,a.match FROM sources x JOIN library_roots r ON r.id=x.root_id
 JOIN assets a ON a.id=x.asset_id WHERE r.online AND x.available AND rtrim(replace(r.path,?,'/'),'/')||'/'||x.rel_path=? ORDER BY x.id LIMIT 1`,
			string(filepath.Separator), filepath.ToSlash(path)).Scan(&aid, &match)
		if err != nil || match == domain.MatchManual {
			return err
		}

		var sid domain.SeriesID
		var count int
		err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(min(series_id),0) FROM (
 SELECT series_id FROM series_metadata WHERE subject_id=?1 UNION ALL
 SELECT series_id FROM season_subjects WHERE subject_id=?1)`, subject).Scan(&count, &sid)
		if err != nil || count != 1 {
			// An ambiguous link is not permission to invent a new series.
			handled = count != 0
			return err
		}
		old, err := linked(ctx, tx, aid)
		if err != nil || len(old) > 1 {
			return err
		}
		eid, err := ensureDownloadEpisode(ctx, tx, sid, subject, episode)
		if err != nil || eid == 0 {
			return err
		}
		if len(old) == 0 {
			if err = change(ctx, tx, "INSERT INTO episode_assets(episode_id,asset_id) VALUES(?,?)", eid, aid); err != nil {
				return err
			}
			return change(ctx, tx, "UPDATE assets SET match='auto' WHERE id=?", aid)
		}
		if old[0].ID == eid {
			return nil
		}
		if err = change(ctx, tx, "UPDATE episode_assets SET episode_id=? WHERE asset_id=?", eid, aid); err != nil {
			return err
		}
		return pruneDownloadGuess(ctx, tx, old[0], aid)
	})
	return handled, err
}

// Part-local numbers can start at one again. Only create a season slot
// if numbering can map it back to the same subject and episode.
func ensureDownloadEpisode(ctx context.Context, tx *sql.Tx, sid domain.SeriesID, subject, episode int) (domain.EpisodeID, error) {
	m, _, err := metadata(ctx, tx, sid)
	if err != nil {
		return 0, err
	}
	eps, err := episodeRows(ctx, tx, 0, "WHERE e.series_id=?", sid)
	if err != nil {
		return 0, err
	}
	places := numbering.New(m, eps)
	// A continuing number can already own this episode and its watch.
	for _, v := range eps {
		if sub, id, ok := places.SyncTarget(v); ok && sub == subject && id == episode {
			return v.Episode.ID, nil
		}
	}
	season := max(1, numbering.Season(m, eps))
	for _, part := range m.More {
		if part.Subject.ID == subject {
			season = part.Season
		}
	}
	n := places.SeasonNumber(subject, episode)
	selected := func(p numbering.Place, ok bool) bool {
		return ok && !p.Doubt && p.Subject == subject && p.Episode.ID == episode
	}
	if n <= 0 || !selected(places.Find(season, n, 0)) {
		return 0, nil
	}
	e := domain.Episode{SeriesID: sid, Kind: domain.EpisodeRegular, Number: &n, Origin: domain.OriginAuto}
	eid, err := ensure(ctx, tx, e, &season)
	if err != nil {
		return 0, err
	}
	// An existing slot may carry an explicit absolute number that
	// contradicts the season number, including after a manual edit.
	for _, v := range eps {
		if v.Episode.ID == eid && !selected(places.FindEpisode(v)) {
			return 0, nil
		}
	}
	return eid, nil
}

// A numbered file alone can have created an automatic episode or even a
// separate series. Keep anything that acquired a user choice or history.
func pruneDownloadGuess(ctx context.Context, tx *sql.Tx, old domain.Episode, aid domain.AssetID) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM episodes WHERE id=? AND origin='auto'
 AND NOT EXISTS(SELECT 1 FROM episode_assets WHERE episode_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM episode_watch WHERE episode_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM sync_watch WHERE episode=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM sync_projection WHERE episode_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM history WHERE episode_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM external_ids WHERE entity='episode' AND entity_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM progress WHERE asset_id=?)`, old.ID, aid)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM series WHERE id=? AND origin='auto' AND favorite=0
 AND NOT EXISTS(SELECT 1 FROM episodes WHERE series_id=series.id)
 AND NOT EXISTS(SELECT 1 FROM series_metadata WHERE series_id=series.id)
 AND NOT EXISTS(SELECT 1 FROM season_subjects WHERE series_id=series.id)
 AND NOT EXISTS(SELECT 1 FROM external_ids WHERE entity='series' AND entity_id=series.id)
 AND NOT EXISTS(SELECT 1 FROM seasons JOIN external_ids ON entity='season' AND entity_id=seasons.id WHERE series_id=series.id)
 AND NOT EXISTS(SELECT 1 FROM seasons JOIN season_tracks ON season_id=seasons.id WHERE series_id=series.id)`, old.SeriesID)
	return err
}
