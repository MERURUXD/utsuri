package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

// A picture from the media folder replaces a downloaded one, however late it
// appears.
const noLocalCover = `(cover_path='' OR cover_path=(SELECT json_extract(applied,'$.Cover') FROM series_metadata WHERE series_id=series.id))`

type metadataDetails struct {
	Subject  domain.Subject
	Episodes []domain.SubjectEpisode
}

// Only the title can replace a nonempty field. The other fields revert to
// their empty values, and only while they still equal what we wrote.
type applied struct {
	Title, Previous          string
	AddedAlias               bool
	Original, AirDate, Cover string
	Year                     int
	Kind                     domain.SeriesKind
}

func metadata(ctx context.Context, db database, id domain.SeriesID) (domain.Metadata, applied, error) {
	var m domain.Metadata
	var a applied
	var details, fields string
	var at int64
	err := db.QueryRowContext(ctx, "SELECT series_id,season,origin,checked_at,details,applied FROM series_metadata WHERE series_id=?", id).Scan(&m.SeriesID, &m.Season, &m.Origin, &at, &details, &fields)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return m, a, err
	}
	if err == nil {
		m.CheckedAt = instant(at)
		var data metadataDetails
		if err = json.Unmarshal([]byte(details), &data); err != nil {
			return m, a, err
		}
		m.Subject, m.Episodes = data.Subject, data.Episodes
		if err = json.Unmarshal([]byte(fields), &a); err != nil {
			return m, a, err
		}
	}
	m.More, err = collect(ctx, db, func(r row) (domain.SeasonSubject, error) {
		var l domain.SeasonSubject
		var data metadataDetails
		if err := r.Scan(&l.Season, &l.Origin, &at, &details); err != nil {
			return l, err
		}
		l.CheckedAt = instant(at)
		err := json.Unmarshal([]byte(details), &data)
		l.Subject, l.Episodes = data.Subject, data.Episodes
		return l, err
	}, "SELECT season,origin,checked_at,details FROM season_subjects WHERE series_id=? ORDER BY season,subject_id", id)
	return m, a, err
}

func saveSeasons(ctx context.Context, tx *sql.Tx, id domain.SeriesID, list []domain.SeasonSubject) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM season_subjects WHERE series_id=?", id); err != nil {
		return err
	}
	for _, l := range list {
		details, err := json.Marshal(metadataDetails{l.Subject, l.Episodes})
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO season_subjects(series_id,season,subject_id,origin,checked_at,details) VALUES(?,?,?,?,?,?)",
			id, l.Season, l.Subject.ID, l.Origin, l.CheckedAt.UnixMilli(), string(details)); err != nil {
			return err
		}
	}
	return nil
}

// unchanged compares links, not what was learned about them.
func unchanged(a, b domain.Metadata) bool {
	return a.Origin == b.Origin && a.Subject.ID == b.Subject.ID && a.Season == b.Season && a.CheckedAt.Equal(b.CheckedAt) &&
		slices.EqualFunc(a.More, b.More, func(a, b domain.SeasonSubject) bool {
			return a.Season == b.Season && a.Origin == b.Origin && a.Subject.ID == b.Subject.ID && a.CheckedAt.Equal(b.CheckedAt)
		})
}

func (s *Store) Metadata(ctx context.Context, id domain.SeriesID) (domain.Metadata, error) {
	m, _, err := metadata(ctx, s.db, id)
	return m, fail(err)
}

func (s *Store) SeriesOfSubjects(ctx context.Context, ids []int) (map[int]domain.SeriesID, error) {
	result := make(map[int]domain.SeriesID)
	if len(ids) == 0 {
		return result, nil
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return nil, fail(err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT subject_id,min(series_id) FROM
 (SELECT subject_id,series_id FROM series_metadata UNION ALL SELECT subject_id,series_id FROM season_subjects)
 WHERE subject_id>0 AND subject_id IN (SELECT value FROM json_each(?)) GROUP BY subject_id`, string(data))
	if err != nil {
		return nil, fail(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var sid domain.SeriesID
		if err = rows.Scan(&id, &sid); err != nil {
			return nil, fail(err)
		}
		result[id] = sid
	}
	return result, fail(rows.Err())
}

// Old projected watches belong to the previous numbering. The next
// successful check rebuilds them from exact episode IDs.
func clearChangedLinks(ctx context.Context, tx *sql.Tx, old, m domain.Metadata) error {
	if old.Subject.ID == m.Subject.ID && old.Season == m.Season && slices.EqualFunc(old.More, m.More, func(a, b domain.SeasonSubject) bool {
		return a.Subject.ID == b.Subject.ID && a.Season == b.Season
	}) {
		return nil
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM sync_projection WHERE episode_id IN (SELECT id FROM episodes WHERE series_id=?)", m.SeriesID)
	return err
}

// SaveMetadata replaces all that is known, m.More included. With expected it
// saves only if the links are still those the caller started with.
func (s *Store) SaveMetadata(ctx context.Context, m domain.Metadata, cover string, expected *domain.Metadata) (bool, error) {
	saved := false
	err := s.write(ctx, func(tx *sql.Tx) error {
		old, a, err := metadata(ctx, tx, m.SeriesID)
		if err != nil {
			return err
		}
		if old.Origin == domain.OriginManual && m.Origin != domain.OriginManual {
			return nil
		}
		if expected != nil && !unchanged(old, *expected) {
			return nil
		}
		if err = s.applyMetadata(ctx, tx, m, cover, a); err != nil {
			return err
		}
		saved = true
		return clearChangedLinks(ctx, tx, old, m)
	})
	return saved && err == nil, err
}

// SaveSeasons replaces m.Season and m.More and leaves the series itself alone.
func (s *Store) SaveSeasons(ctx context.Context, m, expected domain.Metadata) (bool, error) {
	saved := false
	err := s.write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT id FROM series WHERE id=?", m.SeriesID).Scan(&m.SeriesID); err != nil {
			return err
		}
		old, _, err := metadata(ctx, tx, m.SeriesID)
		if err != nil || !unchanged(old, expected) {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE series_metadata SET season=? WHERE series_id=?", m.Season, m.SeriesID); err != nil {
			return err
		}
		if err = saveSeasons(ctx, tx, m.SeriesID, m.More); err != nil {
			return err
		}
		saved = true
		return clearChangedLinks(ctx, tx, old, m)
	})
	return saved && err == nil, err
}

func (a applied) undo(ctx context.Context, tx *sql.Tx, v *domain.Series) error {
	if a.Title != "" && v.Title == a.Title {
		v.Title = a.Previous
		if a.AddedAlias {
			if _, err := tx.ExecContext(ctx, "DELETE FROM series_aliases WHERE series_id=? AND alias=?", v.ID, a.Previous); err != nil {
				return err
			}
			v.Aliases = slices.DeleteFunc(v.Aliases, func(name string) bool { return name == a.Previous })
		}
	}
	if v.OriginalTitle == a.Original {
		v.OriginalTitle = ""
	}
	if v.Year == a.Year {
		v.Year = 0
	}
	if v.AirDate == a.AirDate {
		v.AirDate = ""
	}
	if v.Kind == a.Kind {
		v.Kind = domain.SeriesUnknown
	}
	if v.CoverPath == a.Cover {
		v.CoverPath = ""
	}
	return nil
}

func (s *Store) applyMetadata(ctx context.Context, tx *sql.Tx, m domain.Metadata, cover string, old applied) error {
	v, err := readSeries(tx.QueryRowContext(ctx, "SELECT "+seriesCols+" FROM series s WHERE s.id=?", m.SeriesID))
	if err != nil {
		return err
	}
	if err = old.undo(ctx, tx, &v); err != nil {
		return err
	}
	var a applied
	if sub := m.Subject; sub.ID > 0 {
		if v.Origin == domain.OriginAuto && sub.Title != "" && sub.Title != sub.Original && sub.Title != v.Title {
			a.Previous, a.Title = v.Title, sub.Title
			a.AddedAlias = !slices.Contains(v.Aliases, v.Title)
			if err = s.alias(ctx, tx, v.ID, v.Title); err != nil {
				return err
			}
			v.Title = sub.Title
		}
		if v.OriginalTitle == "" {
			v.OriginalTitle, a.Original = sub.Original, sub.Original
		}
		if v.AirDate == "" {
			v.AirDate, a.AirDate = sub.AirDate, sub.AirDate
		}
		if v.Year == 0 {
			if date, err := time.Parse(time.DateOnly, sub.AirDate); err == nil {
				v.Year, a.Year = date.Year(), date.Year()
			}
		}
		if v.Kind == domain.SeriesUnknown && sub.Kind != "" && sub.Kind != domain.SeriesUnknown {
			v.Kind, a.Kind = sub.Kind, sub.Kind
		}
		if v.CoverPath == "" {
			v.CoverPath, a.Cover = cover, cover
		}
	}
	if old != (applied{}) || a != (applied{}) {
		if err = change(ctx, tx, `UPDATE series SET title=?,match_key=?,original_title=?,air_date=?,year=?,kind=?,cover_path=?,updated_at=? WHERE id=?`,
			v.Title, s.key(v.Title), v.OriginalTitle, v.AirDate, v.Year, v.Kind, v.CoverPath, time.Now().UnixMilli(), v.ID); err != nil {
			return err
		}
	}
	details, err := json.Marshal(metadataDetails{m.Subject, m.Episodes})
	if err != nil {
		return err
	}
	fields, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err = change(ctx, tx, `INSERT OR REPLACE INTO series_metadata(series_id,subject_id,season,origin,checked_at,details,applied) VALUES(?,?,?,?,?,?,?)`,
		v.ID, m.Subject.ID, m.Season, m.Origin, m.CheckedAt.UnixMilli(), string(details), string(fields)); err != nil {
		return err
	}
	return saveSeasons(ctx, tx, v.ID, m.More)
}

// Strip the source's online names before MergeSeries copies its aliases.
// Ownership has to be recomputed against the destination's local fields. Runs
// before the episodes move, while they still tell the seasons apart.
func (s *Store) mergeMetadata(ctx context.Context, tx *sql.Tx, into, from domain.SeriesID) error {
	src, owned, err := metadata(ctx, tx, from)
	if err != nil || src.SeriesID == 0 && len(src.More) == 0 {
		return err
	}
	dst, prior, err := metadata(ctx, tx, into)
	if err != nil {
		return err
	}
	for _, m := range []struct {
		*domain.Metadata
		id domain.SeriesID
	}{{&src, from}, {&dst, into}} {
		if m.Subject.ID == 0 {
			continue
		}
		eps, err := views(ctx, tx, 0, "WHERE e.series_id=?", m.id)
		if err != nil {
			return err
		}
		m.Season = max(1, numbering.Season(*m.Metadata, eps))
	}
	if src.SeriesID != 0 {
		if err = s.applyMetadata(ctx, tx, domain.Metadata{SeriesID: from, Origin: domain.OriginAuto}, "", owned); err != nil {
			return err
		}
	}
	merged, taken := mergeSubjects(dst, src)
	merged.SeriesID = into
	if taken {
		return s.applyMetadata(ctx, tx, merged, owned.Cover, prior)
	}
	if dst.SeriesID != 0 {
		if _, err = tx.ExecContext(ctx, "UPDATE series_metadata SET season=? WHERE series_id=?", merged.Season, into); err != nil {
			return err
		}
	}
	return saveSeasons(ctx, tx, into, merged.More)
}

// mergeSubjects keeps what dst has for a season unless only src's was chosen
// by hand. taken says that the subject of the series as a whole is src's.
func mergeSubjects(dst, src domain.Metadata) (merged domain.Metadata, taken bool) {
	if dst.Subject.ID == 0 && dst.Season == 0 && dst.Origin == domain.OriginManual {
		return dst, false // the user wants nothing for this series
	}
	at := func(m domain.Metadata, season int) (list []domain.SeasonSubject) {
		for _, l := range m.More {
			if l.Season == season {
				list = append(list, l)
			}
		}
		return list
	}
	decided := func(l domain.SeasonSubject) bool { return l.Subject.ID > 0 || l.Origin == domain.OriginManual }
	manual := func(l domain.SeasonSubject) bool { return l.Origin == domain.OriginManual }

	merged = dst
	merged.More = slices.Clone(dst.More)
	rest := slices.Clone(src.More)
	switch {
	case src.SeriesID == 0:
	case dst.Subject.ID == 0 && dst.Origin != domain.OriginManual && (dst.SeriesID == 0 && len(dst.More) == 0 || src.Subject.ID != 0) &&
		!slices.ContainsFunc(at(dst, src.Season), decided):
		merged, taken = src, true
		merged.More = slices.DeleteFunc(slices.Clone(dst.More), func(l domain.SeasonSubject) bool { return l.Season == src.Season })
		merged.More = append(merged.More, at(src, src.Season)...) // further parts of the same season
		rest = slices.DeleteFunc(rest, func(l domain.SeasonSubject) bool { return l.Season == src.Season })
	case src.Subject.ID != 0:
		rest = append(rest, domain.SeasonSubject{Season: src.Season, Subject: src.Subject, Episodes: src.Episodes, Origin: src.Origin, CheckedAt: src.CheckedAt})
	}
	seasons := map[int][]domain.SeasonSubject{}
	for _, l := range rest {
		seasons[l.Season] = append(seasons[l.Season], l)
	}
	for n, list := range seasons {
		known := at(merged, n)
		if n == merged.Season && (merged.Subject.ID > 0 || merged.Origin == domain.OriginManual) ||
			slices.ContainsFunc(known, decided) && (slices.ContainsFunc(known, manual) || !slices.ContainsFunc(list, manual)) {
			continue
		}
		merged.More = slices.DeleteFunc(merged.More, func(l domain.SeasonSubject) bool { return l.Season == n })
		merged.More = append(merged.More, list...)
	}
	// One subject covers one season.
	seen := map[int]bool{merged.Subject.ID: merged.Subject.ID > 0}
	slices.SortStableFunc(merged.More, func(a, b domain.SeasonSubject) int { return a.Season - b.Season })
	merged.More = slices.DeleteFunc(merged.More, func(l domain.SeasonSubject) bool {
		twice := l.Subject.ID > 0 && seen[l.Subject.ID]
		seen[l.Subject.ID] = true
		return twice
	})
	return merged, taken
}
