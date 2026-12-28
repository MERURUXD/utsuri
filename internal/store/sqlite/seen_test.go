package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestSeenSubjects(t *testing.T) {
	s, ctx := openDB(t, filepath.Join(t.TempDir(), "library.db")), t.Context()
	now := time.UnixMilli(1_800_000_000_000).UTC()
	if m, r, err := s.SeenSubject(ctx, 7); err != nil || m.Subject.ID != 0 || !m.CheckedAt.IsZero() || !r.CheckedAt.IsZero() {
		t.Fatal(m, r, err)
	}
	// Each part may come first.
	check(t, s.SaveSeenArtwork(ctx, 7, domain.ArtworkRecord{CheckedAt: now, Backdrop: "/a.jpg"}))
	check(t, s.SaveSeenSubject(ctx, domain.Subject{ID: 7, Title: "春风"}, now))
	if m, _, err := s.SeenSubject(ctx, 7); err != nil || m.Subject.Title != "春风" || !m.CheckedAt.IsZero() {
		t.Fatal(m, err)
	}
	check(t, s.SaveSeenEpisodes(ctx, 7, []domain.SubjectEpisode{{ID: 71}}, now))
	check(t, s.SaveSeenSubject(ctx, domain.Subject{ID: 7, Title: "风"}, now.Add(time.Hour)))
	m, r, err := s.SeenSubject(ctx, 7)
	if err != nil || m.Subject.Title != "风" || len(m.Episodes) != 1 || !m.CheckedAt.Equal(now) || r.Backdrop != "/a.jpg" || !r.CheckedAt.Equal(now) {
		t.Fatal(m, r, err)
	}
	check(t, s.SaveSeenSubject(ctx, domain.Subject{ID: 8}, now.Add(seenAge+2*time.Hour)))
	if m, _, err = s.SeenSubject(ctx, 7); err != nil || m.Subject.ID != 0 {
		t.Fatal("kept for good", m, err)
	}
}
