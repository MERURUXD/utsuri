package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

// The link and season revision alone do not change when a file moves or
// Bangumi corrects its episode list during a download.
func sameDanmakuPlacement(ctx context.Context, tx *sql.Tx, l domain.DanmakuLink) (bool, error) {
	owned, err := linked(ctx, tx, l.AssetID)
	if err != nil || len(owned) != 1 {
		return l.LocalEpisode == 0 && l.Subject == 0, err
	}
	if owned[0].ID != l.LocalEpisode {
		return false, nil
	}
	m, _, err := metadata(ctx, tx, owned[0].SeriesID)
	if err != nil || m.Subject.ID == 0 && len(m.More) == 0 {
		return l.Subject == 0, err
	}
	eps, err := episodeRows(ctx, tx, 0, "WHERE e.series_id=?", owned[0].SeriesID)
	if err != nil {
		return false, err
	}
	for _, ep := range eps {
		if ep.Episode.ID == l.LocalEpisode {
			places := numbering.New(m, eps)
			p, ok := places.FindEpisode(ep)
			if !ok || p.Doubt || p.Subject <= 0 || p.Episode.ID <= 0 {
				return l.Subject == 0, nil
			}
			if p.Subject != l.Subject || p.Episode.ID != l.SubjectEpisode {
				return false, nil
			}
			if l.Service != domain.Dandanplay {
				return true, nil
			}
			var works map[int]int64
			if len(m.More) > 0 {
				var claimed map[int64]bool
				works, claimed, err = danmakuParts(ctx, tx, owned[0], p.Subject)
				if err != nil || claimed[l.EpisodeID] {
					return false, err
				}
			}
			return places.ValidDanmakuNumber(m, eps, p, l, works), nil
		}
	}
	return false, nil
}

func (s *Store) DanmakuSeason(ctx context.Context, subject int) (domain.DanmakuSeason, error) {
	return danmakuSeason(ctx, s.db, subject)
}

func danmakuSeason(ctx context.Context, db database, subject int) (domain.DanmakuSeason, error) {
	if subject <= 0 {
		return domain.DanmakuSeason{}, domain.E(domain.CodeInvalidArgument, "danmaku: subject", nil)
	}
	v := domain.DanmakuSeason{Subject: subject}
	err := db.QueryRowContext(ctx, "SELECT work_id,title,revision,mapped_work_id,mapping_revision,mapping_key,refresh_revision FROM danmaku_seasons WHERE subject_id=?", subject).
		Scan(&v.WorkID, &v.Title, &v.Revision, &v.MappedWorkID, &v.MappingRevision, &v.MappingKey, &v.RefreshRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	return v, fail(err)
}

func (s *Store) SaveDanmakuSeason(ctx context.Context, v domain.DanmakuSeason) (bool, error) {
	if v.WorkID < 0 || v.Revision < 0 {
		return false, domain.E(domain.CodeInvalidArgument, "danmaku: work", nil)
	}
	if v.WorkID == 0 {
		v.Title = ""
	}
	saved := false
	err := s.write(ctx, func(tx *sql.Tx) error {
		old, err := danmakuSeason(ctx, tx, v.Subject)
		if err != nil || old.Revision != v.Revision {
			return err
		}
		saved = true
		if old.WorkID == v.WorkID && old.Title == v.Title {
			return nil
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO danmaku_seasons(subject_id,work_id,title,revision) VALUES(?,?,?,1)
			ON CONFLICT(subject_id) DO UPDATE SET work_id=excluded.work_id,title=excluded.title,revision=revision+1,
			mapped_work_id=0,mapping_revision=0,mapping_key='',refresh_revision=0`,
			v.Subject, v.WorkID, v.Title); err != nil {
			return err
		}
		// A legacy link has no subject to compare. Playback will check its
		// current placement against the revision before reusing it.
		_, err = tx.ExecContext(ctx, "DELETE FROM danmaku_links WHERE subject_id=? AND origin='auto'", v.Subject)
		return err
	})
	return saved && err == nil, err
}

// A refresh of the episode list can introduce a conflict even when its work
// ID stays the same. Keep a generation even if there are no links yet: a
// download from the previous list may still be on its way.
func (s *Store) RecordDanmakuMapping(ctx context.Context, before, next domain.DanmakuSeason, expected domain.DanmakuLink) (bool, error) {
	saved := false
	err := s.write(ctx, func(tx *sql.Tx) error {
		current, err := danmakuSeason(ctx, tx, before.Subject)
		if err != nil {
			return err
		}
		if expected.AssetID != 0 {
			// Distinguish our own deletion from an unlink during the request.
			link, err := danmakuLink(ctx, tx, expected.AssetID)
			if err != nil || link != expected {
				return err
			}
		}
		if current != before {
			// Two episodes can discover the same new list concurrently.
			saved = current == next
			return nil
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO danmaku_seasons(subject_id,work_id,revision,mapped_work_id,mapping_key,mapping_revision,refresh_revision)
			VALUES(?,0,0,?,?,?,?) ON CONFLICT(subject_id) DO UPDATE SET mapped_work_id=excluded.mapped_work_id,
			mapping_key=excluded.mapping_key,mapping_revision=excluded.mapping_revision,refresh_revision=excluded.refresh_revision`,
			before.Subject, next.MappedWorkID, next.MappingKey, next.MappingRevision, next.RefreshRevision); err != nil {
			return err
		}
		saved = true
		if next.MappingRevision == before.MappingRevision {
			return nil
		}
		// Explicit bindings to the same work use the very same episode-list
		// endpoint. Subject lookups have independent responses and caches.
		_, err = tx.ExecContext(ctx, `DELETE FROM danmaku_links WHERE origin='auto' AND service='dandanplay'
			AND (subject_id=? OR subject_id IN (SELECT subject_id FROM danmaku_seasons
				WHERE work_id>0 AND work_id=? AND mapping_key<>?))`, before.Subject, next.WorkID, next.MappingKey)
		if err == nil && next.WorkID > 0 {
			_, err = tx.ExecContext(ctx, `UPDATE danmaku_seasons SET mapped_work_id=?,mapping_key=?,mapping_revision=mapping_revision+1
				WHERE work_id=? AND mapping_key<>?`, next.MappedWorkID, next.MappingKey, next.WorkID, next.MappingKey)
		}
		return err
	})
	return saved && err == nil, err
}

func (s *Store) DanmakuParts(ctx context.Context, local domain.Episode, subject int) (map[int]int64, map[int64]bool, error) {
	return danmakuParts(ctx, s.db, local, subject)
}

// The two subject endpoints can disagree about a feed's number. Compare
// actual feed IDs too, but only across different parts of this series.
func danmakuParts(ctx context.Context, db database, local domain.Episode, subject int) (map[int]int64, map[int64]bool, error) {
	rows, err := db.QueryContext(ctx, `WITH parts AS (
			SELECT subject_id FROM series_metadata WHERE series_id=?
			UNION SELECT subject_id FROM season_subjects WHERE series_id=?)
		SELECT p.subject_id,coalesce(nullif(d.work_id,0),nullif(d.mapped_work_id,0),l.work_id,0),coalesce(l.episode_id,0)
		FROM parts p LEFT JOIN danmaku_seasons d USING(subject_id)
		LEFT JOIN danmaku_links l ON l.subject_id=p.subject_id AND l.service='dandanplay' AND l.origin='auto'
			AND EXISTS (SELECT 1 FROM episode_assets a JOIN episodes e ON e.id=a.episode_id
				WHERE a.asset_id=l.asset_id AND e.series_id=? AND e.id<>? AND (l.local_episode=0 OR l.local_episode=e.id))
		WHERE p.subject_id>0 AND p.subject_id<>?`, local.SeriesID, local.SeriesID, local.SeriesID, local.ID, subject)
	if err != nil {
		return nil, nil, fail(err)
	}
	defer rows.Close()
	works, claimed := make(map[int]int64), make(map[int64]bool)
	for rows.Next() {
		var other int
		var work, feed int64
		if err := rows.Scan(&other, &work, &feed); err != nil {
			return nil, nil, fail(err)
		}
		if prior, seen := works[other]; seen && prior != work {
			work = 0 // conflicting file matches cannot identify the work
		}
		works[other] = work
		if feed > 0 {
			claimed[feed] = true
		}
	}
	return works, claimed, fail(rows.Err())
}
