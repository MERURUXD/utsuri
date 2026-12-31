package sqlite

import (
	"context"
	"utsuri/internal/domain"
)

func (s *Store) RatingSeries(ctx context.Context, subject int) ([]domain.SeriesID, error) {
	return collect(ctx, s.db, func(row row) (domain.SeriesID, error) {
		var id domain.SeriesID
		err := row.Scan(&id)
		return id, err
	}, `SELECT series_id FROM series_metadata WHERE subject_id=? UNION SELECT series_id FROM season_subjects WHERE subject_id=?`, subject, subject)
}
