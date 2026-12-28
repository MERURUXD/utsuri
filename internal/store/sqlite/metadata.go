package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"utsuri/internal/domain"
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
	err := db.QueryRowContext(ctx, "SELECT series_id,origin,checked_at,details,applied FROM series_metadata WHERE series_id=?", id).Scan(&m.SeriesID, &m.Origin, &at, &details, &fields)
	if errors.Is(err, sql.ErrNoRows) {
		return m, a, nil
	}
	if err != nil {
		return m, a, err
	}
	m.CheckedAt = instant(at)
	var data metadataDetails
	if err = json.Unmarshal([]byte(details), &data); err != nil {
		return m, a, err
	}
	m.Subject, m.Episodes = data.Subject, data.Episodes
	return m, a, json.Unmarshal([]byte(fields), &a)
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
	rows, err := s.db.QueryContext(ctx, `SELECT subject_id,min(series_id) FROM series_metadata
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

// A refresh of a manual link may only update the link it started with.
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
		if expected != nil && (old.Origin != expected.Origin || old.Subject.ID != expected.Subject.ID || !old.CheckedAt.Equal(expected.CheckedAt)) {
			return nil
		}
		if err = s.applyMetadata(ctx, tx, m, cover, a); err != nil {
			return err
		}
		saved = true
		return nil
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
	return change(ctx, tx, `INSERT OR REPLACE INTO series_metadata(series_id,subject_id,origin,checked_at,details,applied) VALUES(?,?,?,?,?,?)`,
		v.ID, m.Subject.ID, m.Origin, m.CheckedAt.UnixMilli(), string(details), string(fields))
}

// Strip the source's online names before MergeSeries copies its aliases.
// Ownership has to be recomputed against the destination's local fields.
func (s *Store) mergeMetadata(ctx context.Context, tx *sql.Tx, into, from domain.SeriesID) error {
	src, owned, err := metadata(ctx, tx, from)
	if err != nil || src.SeriesID == 0 {
		return err
	}
	dst, prior, err := metadata(ctx, tx, into)
	if err != nil {
		return err
	}
	if err = s.applyMetadata(ctx, tx, domain.Metadata{SeriesID: from, Origin: domain.OriginAuto}, "", owned); err != nil {
		return err
	}
	if dst.Subject.ID != 0 || dst.Origin == domain.OriginManual || dst.SeriesID != 0 && src.Subject.ID == 0 {
		return nil
	}
	src.SeriesID = into
	return s.applyMetadata(ctx, tx, src, owned.Cover, prior)
}
