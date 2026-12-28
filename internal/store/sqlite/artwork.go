package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"utsuri/internal/domain"
)

func (s *Store) LoadArtwork(ctx context.Context, id domain.SeriesID) (domain.ArtworkRecord, error) {
	var r domain.ArtworkRecord
	var at int64
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT checked_at,details FROM series_artwork WHERE series_id=?", id).Scan(&at, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err == nil {
		r.CheckedAt = instant(at)
		err = json.Unmarshal(data, &r)
	}
	return r, fail(err)
}

func (s *Store) SaveArtwork(ctx context.Context, id domain.SeriesID, r domain.ArtworkRecord, expected domain.Metadata) (bool, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return false, fail(err)
	}
	saved := false
	err = s.write(ctx, func(tx *sql.Tx) error {
		m, _, err := metadata(ctx, tx, id)
		if err != nil || !unchanged(m, expected) {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO series_artwork(series_id,checked_at,details) VALUES(?,?,?)`, id, r.CheckedAt.UnixMilli(), string(data))
		saved = err == nil
		return err
	})
	return saved && err == nil, err
}
