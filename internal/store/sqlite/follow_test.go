package sqlite

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestFollowRecords(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	s := openDB(t, path)
	f := domain.Follow{Subject: domain.Subject{ID: 3}, CreatedAt: time.Unix(100, 1).UTC(),
		Episodes: []domain.FollowEpisode{{Number: 1, State: domain.FollowTaken, Hash: "abc", Version: 2}}}
	check(t, s.SaveFollow(ctx, f))
	f.Paused = true
	check(t, s.SaveFollow(ctx, f))
	_, err := s.db.ExecContext(ctx, `INSERT INTO follows VALUES(2,100000000001,'{"Subject":{"ID":2},"Future":true}'),(4,100000000000,'{"Subject":{"ID":4}}')`)
	check(t, err)
	check(t, s.Close())
	s = openDB(t, path)
	got, err := s.LoadFollows(ctx)
	check(t, err)
	if len(got) != 3 || got[0].Subject.ID != 4 || got[1].Subject.ID != 2 || len(got[1].Episodes) != 0 || !reflect.DeepEqual(got[2], f) {
		t.Fatal(got)
	}
	check(t, s.DeleteFollow(ctx, 3))
	if err := s.DeleteFollow(ctx, 3); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
}
