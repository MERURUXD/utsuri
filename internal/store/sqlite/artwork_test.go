package sqlite

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestSeriesPageMigration(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	all, err := migrations.ReadDir("migrations")
	check(t, err)
	for _, f := range all[:6] {
		script, err := migrations.ReadFile("migrations/" + f.Name())
		check(t, err)
		_, err = db.Exec(string(script))
		check(t, err)
	}
	_, err = db.Exec(`INSERT INTO series(id,title,match_key,created_at,updated_at) VALUES(1,'Sky','sky',0,0),(2,'Sea','sea',0,0);
 INSERT INTO series_metadata(series_id,subject_id,origin,checked_at,details,applied) VALUES(1,42,'manual',0,'{"Subject":{"ID":42,"Votes":4}}','{}');
 PRAGMA user_version=6`)
	check(t, err)
	check(t, db.Close())
	s := openDB(t, path)
	m, err := s.Metadata(ctx, 1)
	check(t, err)
	if m.Subject.Votes != 4 || m.Subject.Counts != [10]int{} {
		t.Fatal(m)
	}
	saved, err := s.SaveArtwork(ctx, 1, domain.ArtworkRecord{ID: 3, Subject: 42, CheckedAt: time.Now()}, m)
	check(t, err)
	if !saved {
		t.Fatal("save")
	}
	check(t, s.EditSync(ctx, 0, []int{42}, 0, func(r *domain.SyncRecord) { r.Score = domain.SyncValue{Value: 9, Dirty: true} }))
	check(t, s.MergeSeries(ctx, 2, 1))
	r, err := s.SyncRecord(ctx, 0, 42)
	check(t, err)
	art, err := s.LoadArtwork(ctx, 1)
	check(t, err)
	if !r.Pending() || r.Score.Value != 9 || art.ID != 0 {
		t.Fatal(r, art)
	}
}
