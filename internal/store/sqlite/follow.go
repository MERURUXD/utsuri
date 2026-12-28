package sqlite

import (
	"context"
	"encoding/json"

	"utsuri/internal/domain"
)

func (s *Store) LoadFollows(ctx context.Context) ([]domain.Follow, error) {
	return collect(ctx, s.db, func(r row) (domain.Follow, error) {
		var f domain.Follow
		var data []byte
		if err := r.Scan(&data); err != nil {
			return f, err
		}
		err := json.Unmarshal(data, &f)
		return f, err
	}, "SELECT record FROM follows ORDER BY created_at, subject_id")
}

func (s *Store) SaveFollow(ctx context.Context, f domain.Follow) error {
	data, err := json.Marshal(f)
	if err != nil {
		return fail(err)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO follows(subject_id,created_at,record) VALUES(?,?,?)
		ON CONFLICT(subject_id) DO UPDATE SET created_at=excluded.created_at,record=excluded.record`,
		f.Subject.ID, f.CreatedAt.UnixNano(), data)
	return fail(err)
}

func (s *Store) DeleteFollow(ctx context.Context, subject int) error {
	return change(ctx, s.db, "DELETE FROM follows WHERE subject_id=?", subject)
}
