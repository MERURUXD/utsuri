package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"utsuri/internal/domain"
)

const seenAge = 180 * 24 * time.Hour

// SeenSubject returns zero values for a subject that nobody has looked at.
// CheckedAt is that of the episodes.
func (s *Store) SeenSubject(ctx context.Context, id int) (domain.Metadata, domain.ArtworkRecord, error) {
	var m domain.Metadata
	var r domain.ArtworkRecord
	var subject, episodes, artwork string
	var episodesAt, artworkAt int64
	err := s.db.QueryRowContext(ctx, "SELECT subject,episodes,episodes_at,artwork,artwork_at FROM seen_subjects WHERE subject_id=?", id).
		Scan(&subject, &episodes, &episodesAt, &artwork, &artworkAt)
	if errors.Is(err, sql.ErrNoRows) {
		return m, r, nil
	}
	if err == nil {
		err = errors.Join(json.Unmarshal([]byte(subject), &m.Subject), json.Unmarshal([]byte(episodes), &m.Episodes), json.Unmarshal([]byte(artwork), &r))
		if episodesAt != 0 {
			m.CheckedAt = instant(episodesAt)
		}
		if artworkAt != 0 {
			r.CheckedAt = instant(artworkAt)
		}
	}
	return m, r, fail(err)
}

// SaveSeenSubject also forgets those that have not been opened for long.
func (s *Store) SaveSeenSubject(ctx context.Context, sub domain.Subject, now time.Time) error {
	data, err := json.Marshal(sub)
	if err != nil {
		return fail(err)
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM seen_subjects WHERE opened_at<?", now.Add(-seenAge).UnixMilli()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO seen_subjects(subject_id,opened_at,subject) VALUES(?,?,?)
 ON CONFLICT(subject_id) DO UPDATE SET opened_at=excluded.opened_at,subject=excluded.subject`, sub.ID, now.UnixMilli(), string(data))
		return err
	})
}

func (s *Store) SaveSeenEpisodes(ctx context.Context, id int, eps []domain.SubjectEpisode, at time.Time) error {
	data, err := json.Marshal(eps)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `INSERT INTO seen_subjects(subject_id,opened_at,episodes,episodes_at) VALUES(?1,?3,?2,?3)
 ON CONFLICT(subject_id) DO UPDATE SET episodes=excluded.episodes,episodes_at=excluded.episodes_at`, id, string(data), at.UnixMilli())
	}
	return fail(err)
}

func (s *Store) SaveSeenArtwork(ctx context.Context, id int, r domain.ArtworkRecord) error {
	data, err := json.Marshal(r)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `INSERT INTO seen_subjects(subject_id,opened_at,artwork,artwork_at) VALUES(?1,?3,?2,?3)
 ON CONFLICT(subject_id) DO UPDATE SET artwork=excluded.artwork,artwork_at=excluded.artwork_at`, id, string(data), r.CheckedAt.UnixMilli())
	}
	return fail(err)
}
