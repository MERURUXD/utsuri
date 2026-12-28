package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"utsuri/internal/domain"
)

func readRating(row row) (domain.Rating, error) {
	var r domain.Rating
	var at int64
	err := row.Scan(&r.Subject, &r.Score, &at, &r.Pending)
	r.At = time.Unix(0, at).UTC()
	return r, err
}

func (s *Store) LoadRating(ctx context.Context, subject int) (domain.Rating, error) {
	r, err := readRating(s.db.QueryRowContext(ctx, "SELECT subject_id,score,updated_at,pending FROM ratings WHERE subject_id=?", subject))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Rating{Subject: subject}, nil
	}
	return r, fail(err)
}

func (s *Store) PendingRatings(ctx context.Context) ([]domain.Rating, error) {
	return collect(ctx, s.db, readRating, "SELECT subject_id,score,updated_at,pending FROM ratings WHERE pending ORDER BY updated_at,subject_id")
}

// The timestamp also orders edits made in the same clock tick.
func (s *Store) SaveRating(ctx context.Context, r domain.Rating) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO ratings(subject_id,score,updated_at,pending,may_have_score) VALUES(?,?,?,?,0)
 ON CONFLICT(subject_id) DO UPDATE SET score=excluded.score,updated_at=max(updated_at+1,excluded.updated_at),
 pending=excluded.score<>0 OR may_have_score`, r.Subject, r.Score, r.At.UnixNano(), r.Score != 0)
	return fail(err)
}

func changedRating(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, fail(err)
	}
	n, err := res.RowsAffected()
	return n > 0, fail(err)
}

func (s *Store) BeginRating(ctx context.Context, r domain.Rating) (bool, error) {
	return changedRating(s.db.ExecContext(ctx, `UPDATE ratings SET may_have_score=1 WHERE subject_id=? AND pending AND updated_at=? AND score=?`, r.Subject, r.At.UnixNano(), r.Score))
}

func (s *Store) FinishRating(ctx context.Context, r domain.Rating) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ratings SET pending=0,may_have_score=score<>0 WHERE subject_id=? AND updated_at=? AND score=?`, r.Subject, r.At.UnixNano(), r.Score)
	return fail(err)
}

func (s *Store) ImportRating(ctx context.Context, r domain.Rating, expected time.Time) (bool, error) {
	return changedRating(s.db.ExecContext(ctx, `INSERT INTO ratings(subject_id,score,updated_at,pending,may_have_score) VALUES(?,?,?,0,?)
 ON CONFLICT(subject_id) DO UPDATE SET score=excluded.score,updated_at=max(updated_at+1,excluded.updated_at),
 may_have_score=excluded.may_have_score WHERE NOT pending AND updated_at=? AND ?`, r.Subject, r.Score, r.At.UnixNano(), r.Score != 0, expected.UnixNano(), !expected.IsZero()))
}

func (s *Store) RatingSeries(ctx context.Context, subject int) ([]domain.SeriesID, error) {
	return collect(ctx, s.db, func(row row) (domain.SeriesID, error) {
		var id domain.SeriesID
		err := row.Scan(&id)
		return id, err
	}, `SELECT series_id FROM series_metadata WHERE subject_id=? UNION SELECT series_id FROM season_subjects WHERE subject_id=?`, subject, subject)
}
