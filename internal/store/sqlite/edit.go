package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"utsuri/internal/domain"
)

func (s *Store) CreateSeries(ctx context.Context, title string, kind domain.SeriesKind) (domain.SeriesID, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return 0, domain.E(domain.CodeInvalidArgument, "empty title", nil)
	}
	if kind == "" {
		kind = domain.SeriesUnknown
	}
	now := time.Now().UnixMilli()
	var id domain.SeriesID
	err := s.db.QueryRowContext(ctx, `INSERT INTO series(title,match_key,kind,origin,created_at,updated_at) VALUES(?,?,?,'manual',?,?) RETURNING id`, title, s.key(title), kind, now, now).Scan(&id)
	return id, fail(err)
}

func (s *Store) SetFavorite(ctx context.Context, id domain.SeriesID, favorite bool) error {
	return change(ctx, s.db, "UPDATE series SET favorite=?,updated_at=? WHERE id=?", favorite, time.Now().UnixMilli(), id)
}

func (s *Store) alias(ctx context.Context, tx *sql.Tx, id domain.SeriesID, title string) error {
	if title == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO series_aliases VALUES(?,?,?)", id, title, s.key(title))
	return err
}

func (s *Store) RenameSeries(ctx context.Context, id domain.SeriesID, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return domain.E(domain.CodeInvalidArgument, "empty title", nil)
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		var old string
		if err := tx.QueryRowContext(ctx, "SELECT title FROM series WHERE id=?", id).Scan(&old); err != nil {
			return err
		}
		if old != title {
			if err := s.alias(ctx, tx, id, old); err != nil {
				return err
			}
		}
		return change(ctx, tx, "UPDATE series SET title=?,match_key=?,origin='manual',updated_at=? WHERE id=?", title, s.key(title), time.Now().UnixMilli(), id)
	})
}

func (s *Store) EnsureEpisode(ctx context.Context, e domain.Episode, season *int) (domain.EpisodeID, error) {
	e.Origin = domain.OriginManual
	var id domain.EpisodeID
	err := s.write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = ensure(ctx, tx, e, season)
		return err
	})
	return id, err
}

func slot(ctx context.Context, tx *sql.Tx, e domain.Episode) (domain.EpisodeID, error) {
	var id domain.EpisodeID
	const base = "SELECT id FROM episodes WHERE series_id=? AND ifnull(season_id,0)=ifnull(?,0) AND kind=?"
	if e.Number != nil {
		err := tx.QueryRowContext(ctx, base+" AND number=?", e.SeriesID, e.SeasonID, e.Kind, e.Number).Scan(&id)
		return id, err
	}
	err := tx.QueryRowContext(ctx, base+" AND number IS NULL AND title=?", e.SeriesID, e.SeasonID, e.Kind, e.Title).Scan(&id)
	return id, err
}

func ensure(ctx context.Context, tx *sql.Tx, e domain.Episode, season *int) (domain.EpisodeID, error) {
	if e.Kind == "" {
		e.Kind = domain.EpisodeRegular
	}
	if season != nil {
		var id domain.SeasonID
		err := tx.QueryRowContext(ctx, `INSERT INTO seasons(series_id,number) VALUES(?,?) ON CONFLICT DO UPDATE SET number=excluded.number RETURNING id`, e.SeriesID, season).Scan(&id)
		if err != nil {
			return 0, err
		}
		e.SeasonID = &id
	} else if e.SeasonID != nil {
		var one int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM seasons WHERE id=? AND series_id=?", e.SeasonID, e.SeriesID).Scan(&one); err != nil {
			return 0, err
		}
	}
	id, err := slot(ctx, tx, e)
	// Prefer an exact slot. Only automatic regular matches may cross the
	// boundary between unseasoned and first-season numbering.
	if errors.Is(err, sql.ErrNoRows) && e.Origin == domain.OriginAuto && e.Kind == domain.EpisodeRegular && e.Number != nil && (season == nil || *season == 1) {
		err = tx.QueryRowContext(ctx, `SELECT id FROM episodes WHERE series_id=?1
 AND ifnull(season_id,0)=CASE WHEN ?2 THEN (SELECT id FROM seasons WHERE series_id=?1 AND number=1) ELSE 0 END
 AND kind='regular' AND number=?3
 AND NOT EXISTS(SELECT 1 FROM seasons WHERE series_id=?1 AND number>1)`, e.SeriesID, season == nil, e.Number).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `INSERT INTO episodes(series_id,season_id,kind,number,absolute,title,air_date,origin) VALUES(?,?,?,?,?,?,?,?) RETURNING id`, e.SeriesID, e.SeasonID, e.Kind, e.Number, e.Absolute, e.Title, e.AirDate, e.Origin).Scan(&id)
	} else if err == nil && e.Origin == domain.OriginManual {
		err = change(ctx, tx, "UPDATE episodes SET origin='manual' WHERE id=?", id)
	}
	return id, err
}

func (s *Store) AssignAsset(ctx context.Context, id domain.AssetID, episodes []domain.EpisodeID) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if err := change(ctx, tx, "UPDATE assets SET match='manual' WHERE id=?", id); err != nil {
			return err
		}
		old, err := linked(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM episode_assets WHERE asset_id=?", id); err != nil {
			return err
		}
		for i, eid := range episodes {
			if _, err = tx.ExecContext(ctx, "INSERT INTO episode_assets VALUES(?,?,?)", eid, id, i); err != nil {
				return err
			}
		}
		for _, e := range old {
			_, err = tx.ExecContext(ctx, `DELETE FROM episodes WHERE id=? AND origin='auto'
 AND NOT EXISTS(SELECT 1 FROM episode_assets WHERE episode_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM episode_watch WHERE episode_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM history WHERE episode_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM external_ids WHERE entity='episode' AND entity_id=episodes.id)
 AND NOT EXISTS(SELECT 1 FROM progress WHERE asset_id=?)`, e.ID, id)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `DELETE FROM series WHERE id=? AND favorite=0 AND origin='auto'
 AND NOT EXISTS(SELECT 1 FROM episodes WHERE series_id=series.id)
 AND NOT EXISTS(SELECT 1 FROM external_ids WHERE entity='series' AND entity_id=series.id)
 AND NOT EXISTS(SELECT 1 FROM seasons JOIN external_ids ON entity='season' AND entity_id=seasons.id WHERE series_id=series.id)`, e.SeriesID)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func moveIDs(ctx context.Context, tx *sql.Tx, kind domain.EntityKind, into, from int64) error {
	if _, err := tx.ExecContext(ctx, "UPDATE OR IGNORE external_ids SET entity_id=? WHERE entity=? AND entity_id=?", into, kind, from); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM external_ids WHERE entity=? AND entity_id=?", kind, from)
	return err
}

func (s *Store) MergeSeries(ctx context.Context, into, from domain.SeriesID) error {
	if into == from {
		return domain.E(domain.CodeInvalidArgument, "merge into self", nil)
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		if err := s.mergeMetadata(ctx, tx, into, from); err != nil {
			return err
		}
		var title, original string
		var favorite bool
		if err := tx.QueryRowContext(ctx, "SELECT title,original_title,favorite FROM series WHERE id=?", from).Scan(&title, &original, &favorite); err != nil {
			return err
		}
		if err := change(ctx, tx, "UPDATE series SET origin='manual',favorite=max(favorite,?),updated_at=? WHERE id=?", favorite, time.Now().UnixMilli(), into); err != nil {
			return err
		}
		for _, name := range []string{title, original} {
			if err := s.alias(ctx, tx, into, name); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE OR IGNORE series_aliases SET series_id=? WHERE series_id=?", into, from); err != nil {
			return err
		}
		if err := moveIDs(ctx, tx, domain.EntitySeries, int64(into), int64(from)); err != nil {
			return err
		}

		seasons, err := collect(ctx, tx, func(r row) (domain.Season, error) {
			var a domain.Season
			err := r.Scan(&a.ID, &a.Number)
			return a, err
		}, "SELECT id,number FROM seasons WHERE series_id=?", from)
		if err != nil {
			return err
		}
		mapped := map[domain.SeasonID]domain.SeasonID{}
		for _, a := range seasons {
			var dest domain.SeasonID
			err = tx.QueryRowContext(ctx, "SELECT id FROM seasons WHERE series_id=? AND number IS ?", into, a.Number).Scan(&dest)
			if errors.Is(err, sql.ErrNoRows) {
				dest = a.ID
				err = change(ctx, tx, "UPDATE seasons SET series_id=? WHERE id=?", into, a.ID)
			} else if err == nil {
				err = moveIDs(ctx, tx, domain.EntitySeason, int64(dest), int64(a.ID))
			}
			if err != nil {
				return err
			}
			mapped[a.ID] = dest
		}
		eps, err := collect(ctx, tx, readEpisode, "SELECT "+episodeCols+" FROM episodes e WHERE e.series_id=?", from)
		if err != nil {
			return err
		}
		for _, e := range eps {
			e.SeriesID = into
			if e.SeasonID != nil {
				*e.SeasonID = mapped[*e.SeasonID]
			}
			target, err := slot(ctx, tx, e)
			if errors.Is(err, sql.ErrNoRows) {
				if err = change(ctx, tx, "UPDATE episodes SET series_id=?,season_id=? WHERE id=?", into, e.SeasonID, e.ID); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			if err = mergeEpisode(ctx, tx, target, e.ID); err != nil {
				return err
			}
		}
		return change(ctx, tx, "DELETE FROM series WHERE id=?", from)
	})
}

func mergeEpisode(ctx context.Context, tx *sql.Tx, into, from domain.EpisodeID) error {
	if err := moveIDs(ctx, tx, domain.EntityEpisode, int64(into), int64(from)); err != nil {
		return err
	}
	for _, q := range []string{
		"UPDATE OR IGNORE episode_assets SET episode_id=? WHERE episode_id=?",
		"UPDATE history SET episode_id=? WHERE episode_id=?",
		"UPDATE OR IGNORE sync_watch SET episode=? WHERE episode=?",
		// Keep what either side knows. On a disagreement a manual value wins.
		`UPDATE episodes AS e SET
 title=CASE WHEN e.title='' OR x.origin='manual' AND e.origin<>'manual' AND x.title<>'' THEN x.title ELSE e.title END,
 air_date=CASE WHEN e.air_date='' OR x.origin='manual' AND e.origin<>'manual' AND x.air_date<>'' THEN x.air_date ELSE e.air_date END,
 absolute=CASE WHEN e.absolute IS NULL OR x.origin='manual' AND e.origin<>'manual' AND x.absolute IS NOT NULL THEN x.absolute ELSE e.absolute END,
 origin=CASE WHEN x.origin='manual' THEN 'manual' ELSE e.origin END
 FROM episodes x WHERE e.id=? AND x.id=?`,
		`INSERT INTO episode_watch SELECT ?,watched,count,origin,watched_at,updated_at FROM episode_watch WHERE episode_id=?
 ON CONFLICT(episode_id) DO UPDATE SET watched=max(watched,excluded.watched),count=count+excluded.count,
 origin=CASE WHEN excluded.watched>watched THEN excluded.origin ELSE origin END,
 watched_at=coalesce(max(watched_at,excluded.watched_at),watched_at,excluded.watched_at),updated_at=max(updated_at,excluded.updated_at)`,
	} {
		if _, err := tx.ExecContext(ctx, q, into, from); err != nil {
			return err
		}
	}
	return change(ctx, tx, "DELETE FROM episodes WHERE id=?", from)
}

func (s *Store) ExternalIDs(ctx context.Context, kind domain.EntityKind, id int64) ([]domain.ExternalID, error) {
	return collect(ctx, s.db, func(r row) (domain.ExternalID, error) {
		x := domain.ExternalID{Entity: kind, EntityID: id}
		err := r.Scan(&x.Provider, &x.Value)
		return x, err
	}, "SELECT provider,value FROM external_ids WHERE entity=? AND entity_id=? ORDER BY provider", kind, id)
}

func (s *Store) SetExternalID(ctx context.Context, x domain.ExternalID) error {
	table := map[domain.EntityKind]string{domain.EntitySeries: "series", domain.EntityEpisode: "episodes", domain.EntitySeason: "seasons"}[x.Entity]
	if table == "" {
		return domain.E(domain.CodeInvalidArgument, "external id entity", nil)
	}
	return change(ctx, s.db, "INSERT INTO external_ids SELECT ?,id,?,? FROM "+table+" WHERE id=? ON CONFLICT DO UPDATE SET value=excluded.value", x.Entity, x.Provider, x.Value, x.EntityID)
}

func (s *Store) Prefs(ctx context.Context, id domain.AssetID) (domain.AssetPrefs, error) {
	var p domain.AssetPrefs
	var delay int64
	err := s.db.QueryRowContext(ctx, `SELECT asset_id,audio_lang,subtitle_lang,subtitle_path,subtitle_off,subtitle_delay,subtitle_index
 FROM asset_prefs WHERE asset_id=?`, id).Scan(&p.AssetID, &p.AudioLang, &p.SubtitleLang, &p.SubtitlePath, &p.SubtitleOff, &delay, &p.SubtitleIndex)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	p.SubtitleDelay = duration(delay)
	return p, fail(err)
}

func (s *Store) SavePrefs(ctx context.Context, p domain.AssetPrefs) error {
	return change(ctx, s.db, `INSERT OR REPLACE INTO asset_prefs(asset_id,audio_lang,subtitle_lang,subtitle_path,subtitle_off,subtitle_delay,subtitle_index)
 VALUES(?,?,?,?,?,?,?)`, p.AssetID, p.AudioLang, p.SubtitleLang, p.SubtitlePath, p.SubtitleOff, p.SubtitleDelay.Milliseconds(), p.SubtitleIndex)
}

func (s *Store) DanmakuLink(ctx context.Context, id domain.AssetID) (domain.DanmakuLink, error) {
	return danmakuLink(ctx, s.db, id)
}

func danmakuLink(ctx context.Context, db database, id domain.AssetID) (domain.DanmakuLink, error) {
	l := domain.DanmakuLink{AssetID: id}
	var shift int64
	err := db.QueryRowContext(ctx, `SELECT service,episode_id,title,shift,origin,work_id,local_episode,subject_id,subject_episode,season_revision,mapping_revision,match_number,shared_work
		FROM danmaku_links WHERE asset_id=?`, id).Scan(&l.Service, &l.EpisodeID, &l.Title, &shift, &l.Origin,
		&l.WorkID, &l.LocalEpisode, &l.Subject, &l.SubjectEpisode, &l.SeasonRevision, &l.MappingRevision, &l.MatchNumber, &l.SharedWork)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DanmakuLink{}, nil
	}
	l.Shift = duration(shift)
	return l, fail(err)
}

func (s *Store) SaveDanmakuLink(ctx context.Context, l domain.DanmakuLink) error {
	return saveDanmakuLink(ctx, s.db, l)
}

func saveDanmakuLink(ctx context.Context, db database, l domain.DanmakuLink) error {
	_, err := db.ExecContext(ctx, `INSERT INTO danmaku_links(asset_id,service,episode_id,title,shift,origin,work_id,local_episode,subject_id,subject_episode,season_revision,mapping_revision,match_number,shared_work)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO UPDATE SET service=excluded.service,episode_id=excluded.episode_id,title=excluded.title,
		shift=excluded.shift,origin=excluded.origin,work_id=excluded.work_id,local_episode=excluded.local_episode,
		subject_id=excluded.subject_id,subject_episode=excluded.subject_episode,season_revision=excluded.season_revision,
		mapping_revision=excluded.mapping_revision,match_number=excluded.match_number,shared_work=excluded.shared_work
		WHERE excluded.origin='manual' OR origin='auto'`, l.AssetID, cmp.Or(l.Service, domain.Dandanplay), l.EpisodeID, l.Title, l.Shift.Milliseconds(), l.Origin,
		l.WorkID, l.LocalEpisode, l.Subject, l.SubjectEpisode, l.SeasonRevision, l.MappingRevision, l.MatchNumber, l.SharedWork)
	return fail(err)
}

// SaveAutoDanmakuLink compares under the same immediate transaction as the
// write so that an unlink cannot fall between the check and an upsert.
func (s *Store) SaveAutoDanmakuLink(ctx context.Context, link, expected domain.DanmakuLink) (bool, error) {
	if link.Origin != domain.OriginAuto || link.EpisodeID == 0 && expected.EpisodeID == 0 {
		return false, domain.E(domain.CodeInvalidArgument, "automatic danmaku link", nil)
	}
	link.Service = cmp.Or(link.Service, domain.Dandanplay)
	saved := false
	err := s.write(ctx, func(tx *sql.Tx) error {
		current, err := danmakuLink(ctx, tx, link.AssetID)
		if err != nil || current != expected || current.Origin == domain.OriginManual {
			return err
		}
		if link.Subject > 0 {
			choice, err := danmakuSeason(ctx, tx, link.Subject)
			if err != nil || choice.Revision != link.SeasonRevision || choice.MappingRevision != link.MappingRevision {
				return err
			}
			if link.Service == domain.Dandanplay && link.WorkID > 0 && choice.WorkID > 0 && link.WorkID != choice.WorkID {
				return nil
			}
		}
		if ok, err := sameDanmakuPlacement(ctx, tx, link); err != nil || !ok {
			return err
		}
		saved = true
		if link.EpisodeID == 0 {
			_, err := tx.ExecContext(ctx, "DELETE FROM danmaku_links WHERE asset_id=?", link.AssetID)
			return err
		}
		return saveDanmakuLink(ctx, tx, link)
	})
	return saved && err == nil, err
}

func (s *Store) DeleteDanmakuLink(ctx context.Context, id domain.AssetID) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM danmaku_links WHERE asset_id=?", id)
	return fail(err)
}
