package sqlite

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestSyncMigration0009(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	t.Cleanup(func() { check(t, db.Close()) })
	all, err := migrations.ReadDir("migrations")
	check(t, err)
	for _, f := range all[:9] {
		script, err := migrations.ReadFile("migrations/" + f.Name())
		check(t, err)
		_, err = db.ExecContext(ctx, string(script))
		check(t, err)
	}
	// Ratings used UnixNano, including one-nanosecond bumps for edits
	// within a clock tick. Watch events used UnixMilli.
	at := time.Date(2025, 7, 8, 9, 10, 11, 123000000, time.UTC)
	later := at.Add(time.Nanosecond)
	_, err = db.ExecContext(ctx, `INSERT INTO ratings(subject_id,score,updated_at,pending,may_have_score)
 VALUES(41,8,?,0,1),(42,9,?,1,0),(43,0,?,1,1)`, at.UnixNano(), later.UnixNano(), at.UnixNano())
	check(t, err)
	// Episodes 8 and 9 share one file. Only the manual correction is
	// attributable to a single episode for synchronization.
	_, err = db.ExecContext(ctx, `INSERT INTO series(id,title,match_key,created_at,updated_at) VALUES(1,'Sky','sky',0,0);
 INSERT INTO episodes(id,series_id,number) VALUES(7,1,1),(8,1,2),(9,1,3);
 INSERT INTO assets(id,size,hash,original_name,created_at) VALUES(4,10,'pair','pair.mkv',0);
 INSERT INTO episode_assets(episode_id,asset_id,ordinal) VALUES(8,4,0),(9,4,1);
 PRAGMA user_version=9`)
	check(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO episode_watch(episode_id,watched,count,origin,watched_at,updated_at)
 VALUES(7,1,3,'auto',?1,?1),(8,0,1,'manual',NULL,?2),(9,1,1,'auto',?1,?1)`, at.UnixMilli(), at.UnixMilli()+1)
	check(t, err)
	check(t, db.Close())

	s := openDB(t, path)
	s.SetSyncOwner(17)
	rows, err := s.SyncRecords(ctx, 0, false)
	check(t, err)
	if len(rows) != 3 {
		t.Fatalf("offline ratings: %+v", rows)
	}
	for i, want := range []struct {
		id, score int
		pending   bool
		at        time.Time
	}{{41, 8, false, at}, {42, 9, true, later}, {43, 0, true, at}} {
		r := rows[i]
		if r.Subject.ID != want.id || r.Score.Value != want.score || r.Score.Dirty != want.pending || r.Pending() != want.pending {
			t.Errorf("subject %d: %+v", want.id, r)
		}
		if !r.Score.Changed.Equal(want.at) {
			t.Errorf("subject %d: migrated time %s, want %s", want.id, r.Score.Changed, want.at)
		}
	}
	pending, err := s.SyncRecords(ctx, 0, true)
	check(t, err)
	if !reflect.DeepEqual(pending, rows[1:]) {
		t.Errorf("pending ratings: %+v", pending)
	}

	changes, err := s.WatchChanges(ctx, 0)
	check(t, err)
	if len(changes) != 2 || changes[0].ID <= 0 || changes[1].ID <= changes[0].ID {
		t.Fatalf("offline watch receipts: %+v", changes)
	}
	want := map[domain.EpisodeID]domain.WatchChange{
		7: {Episode: 7, Watched: true, At: at},
		8: {Episode: 8, Manual: true, At: at.Add(time.Millisecond)},
	}
	for _, c := range changes {
		c.ID = 0
		if expected, ok := want[c.Episode]; !ok || c != expected {
			t.Errorf("watch change: %+v, want %+v", c, expected)
		}
		delete(want, c.Episode)
	}
	for id, count := range map[domain.EpisodeID]int{7: 3, 9: 1} {
		v, err := s.EpisodeByID(ctx, id)
		check(t, err)
		if !v.Watch.Watched || v.Watch.Count != count || v.Watch.WatchedAt == nil || !v.Watch.WatchedAt.Equal(at) {
			t.Errorf("local history changed: %+v", v.Watch)
		}
	}
	for _, owner := range []int{17, 23} {
		records, err := s.SyncRecords(ctx, owner, false)
		check(t, err)
		events, err := s.WatchChanges(ctx, owner)
		check(t, err)
		if len(records) != 0 || len(events) != 0 {
			t.Errorf("owner %d inherited offline sync data: %+v %+v", owner, records, events)
		}
	}
}

func TestSyncPendingReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	s := openDB(t, path)
	at := time.Date(2025, 7, 8, 9, 10, 11, 123456789, time.UTC)
	status := domain.SyncStatus{Imported: true, Full: at, Options: domain.SyncOptions{NoAutoCollect: true}}
	check(t, s.SaveSyncState(ctx, 17, status))
	// The score changed locally while a previous write was in flight.
	// A sent zero is an explicit clear, distinct from no request.
	want := domain.SyncRecord{
		Subject: domain.Subject{ID: 42, Title: "Sky"}, Checked: at,
		Status: domain.SyncValue{Known: true, Value: int(domain.Doing), Base: int(domain.Doing), Changed: at},
		Score:  domain.SyncValue{Known: true, Value: 9, Base: 6, Dirty: true, Sent: new(8), Changed: at.Add(time.Nanosecond)},
		Episodes: map[int]*domain.SyncedEpisode{
			402: {SyncValue: domain.SyncValue{Base: 2, Known: true, Dirty: true, Sent: new(0), Changed: at}},
		},
	}
	check(t, s.EditSync(ctx, 17, []int{42}, 0, func(r *domain.SyncRecord) { *r = want }))
	check(t, s.EditSync(ctx, 23, []int{42}, 0, func(r *domain.SyncRecord) { r.Score.Value = 3 }))
	check(t, s.Close())

	s = openDB(t, path)
	got, err := s.SyncState(ctx, 17)
	check(t, err)
	if got != status {
		t.Errorf("sync status: %+v", got)
	}
	rows, err := s.SyncRecords(ctx, 17, true)
	check(t, err)
	if !reflect.DeepEqual(rows, []domain.SyncRecord{want}) {
		t.Fatalf("pending after reopen: %+v, want %+v", rows, want)
	}
	other, err := s.SyncRecord(ctx, 23, 42)
	check(t, err)
	if other.Pending() || other.Score.Value != 3 || other.Score.Sent != nil || len(other.Episodes) != 0 {
		t.Fatalf("other owner: %+v", other)
	}
	check(t, s.EditSync(ctx, 17, []int{42}, 0, func(r *domain.SyncRecord) {
		r.Score = domain.SyncValue{Known: true, Value: 9, Base: 9, Changed: r.Score.Changed}
	}))
	check(t, s.Close())
	s = openDB(t, path)
	rows, err = s.SyncRecords(ctx, 17, true)
	check(t, err)
	if len(rows) != 1 || !reflect.DeepEqual(rows[0].Episodes, want.Episodes) || rows[0].Score.Dirty || rows[0].Score.Sent != nil {
		t.Fatalf("episode alone must keep the record pending: %+v", rows)
	}
}

func TestSyncWatchReceiptSuperseded(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	s := openDB(t, path)
	series, err := s.CreateSeries(ctx, "Sky", domain.SeriesTV)
	check(t, err)
	ep, err := s.EnsureEpisode(ctx, domain.Episode{SeriesID: series, Number: new(1.0)}, nil)
	check(t, err)
	at := time.UnixMilli(1700000000123).UTC()
	saved, err := s.SaveMetadata(ctx, domain.Metadata{
		SeriesID: series, Subject: domain.Subject{ID: 42}, Season: 1, CheckedAt: at, Origin: domain.OriginManual,
		Episodes: []domain.SubjectEpisode{{ID: 402, Kind: domain.EpisodeRegular, Number: 1}},
	}, "", nil)
	check(t, err)
	if !saved {
		t.Fatal("subject link was not saved")
	}
	event := func(watched bool) domain.WatchChange {
		t.Helper()
		changes, err := s.WatchChanges(ctx, 17)
		check(t, err)
		if len(changes) != 1 || changes[0].ID <= 0 || changes[0].Episode != ep ||
			changes[0].Watched != watched || !changes[0].Manual || !changes[0].At.Equal(at) {
			t.Fatalf("want one manual watch event (watched=%t), got %+v", watched, changes)
		}
		return changes[0]
	}
	s.SetSyncOwner(17)
	check(t, s.SetWatched(ctx, ep, true, at))
	old := event(true)
	// Same episode and same clock tick: only the receipt distinguishes them.
	check(t, s.SetWatched(ctx, ep, false, at))
	current := event(false)
	if old.ID == current.ID {
		t.Fatal("watch receipt reused")
	}
	check(t, s.Close())
	s = openDB(t, path)
	reject := func(*domain.SyncRecord) { t.Error("stale or foreign receipt applied an edit") }
	check(t, s.EditSync(ctx, 17, []int{42}, old.ID, reject))
	check(t, s.EditSync(ctx, 23, []int{42}, current.ID, reject))
	if got := event(false); got != current {
		t.Fatalf("replacement event changed: %+v", got)
	}
	// The same remote observation is visible only for the owner without
	// an outstanding local correction.
	for _, owner := range []int{23, 17} {
		check(t, s.EditMappedSync(ctx, owner, 42, map[int]domain.EpisodeID{402: ep}, func(r *domain.SyncRecord) {
			r.Episodes[402] = &domain.SyncedEpisode{Local: ep, SyncValue: domain.SyncValue{Known: true, Value: 2, Base: 2, Changed: at}}
		}))
		s.SetSyncOwner(owner)
		v, err := s.EpisodeByID(ctx, ep)
		check(t, err)
		if v.Watch.Watched != (owner == 23) {
			t.Fatalf("owner %d: unexpected watch projection: %+v", owner, v.Watch)
		}
	}
	// Fail JSON encoding after receipt deletion to exercise transaction rollback.
	err = s.EditSync(ctx, 17, []int{42}, current.ID, func(r *domain.SyncRecord) {
		r.Checked = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	})
	if err == nil || event(false) != current {
		t.Fatal("failed edit did not preserve its receipt", err)
	}
	check(t, s.EditSync(ctx, 17, []int{42}, current.ID, func(r *domain.SyncRecord) {
		e := r.Episodes[402]
		e.Value, e.Dirty = 0, true
	}))
	check(t, s.Close())
	s = openDB(t, path)
	check(t, s.EditSync(ctx, 17, []int{42}, current.ID, reject))
	changes, err := s.WatchChanges(ctx, 17)
	check(t, err)
	rows, err := s.SyncRecords(ctx, 17, true)
	check(t, err)
	if len(changes) != 0 || len(rows) != 1 || rows[0].Episodes[402] == nil || rows[0].Episodes[402].Local != ep ||
		!rows[0].Episodes[402].Dirty || rows[0].Episodes[402].Value != 0 {
		t.Fatalf("watch receipt and edit were not committed together: %+v %+v", changes, rows)
	}
}
