package sqlite

import "context"

// LoadDownloads returns the engine's restart records in insertion order.
func (s *Store) LoadDownloads(ctx context.Context) ([][]byte, error) {
	return collect(ctx, s.db, func(r row) ([]byte, error) {
		var data []byte
		err := r.Scan(&data)
		return data, err
	}, "SELECT record FROM downloads ORDER BY id")
}

func (s *Store) SaveDownload(ctx context.Context, hash string, data []byte) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO downloads(hash,record) VALUES(?,?)
		ON CONFLICT(hash) DO UPDATE SET record=excluded.record`, hash, data)
	return fail(err)
}

func (s *Store) DeleteDownload(ctx context.Context, hash string) error {
	return change(ctx, s.db, "DELETE FROM downloads WHERE hash=?", hash)
}
