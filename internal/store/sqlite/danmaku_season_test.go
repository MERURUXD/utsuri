package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestDanmakuSeasonChangeIsAtomicAndSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	s := openDB(t, path)
	_, err := s.db.Exec(`INSERT INTO assets(id,size,hash,original_name,created_at) VALUES
		(1,1,'a','a.mkv',0),(2,1,'b','b.mkv',0),(3,1,'c','c.mkv',0),(4,1,'d','d.mkv',0)`)
	check(t, err)
	auto := domain.DanmakuLink{AssetID: 1, Service: domain.Dandanplay, EpisodeID: 33333333333, Origin: domain.OriginAuto, Subject: 1, SubjectEpisode: 10}
	other := domain.DanmakuLink{AssetID: 2, Service: domain.Bilibili, EpisodeID: 9, Origin: domain.OriginAuto, Subject: 2, SubjectEpisode: 20}
	manual := domain.DanmakuLink{AssetID: 3, Service: domain.Dandanplay, EpisodeID: 44, Origin: domain.OriginManual}
	for _, v := range []domain.DanmakuLink{auto, other, manual} {
		check(t, s.SaveDanmakuLink(ctx, v))
	}
	before, err := s.DanmakuSeason(ctx, 1)
	check(t, err)
	if before != (domain.DanmakuSeason{Subject: 1}) {
		t.Fatal(before)
	}
	edit := before
	edit.WorkID, edit.Title = 8, "银海"
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := s.SaveDanmakuSeason(canceled, edit); ok || !errors.Is(err, context.Canceled) {
		t.Fatal(ok, err)
	}
	if got, err := s.DanmakuLink(ctx, 1); err != nil || got != auto {
		t.Fatal(got, err)
	}
	if ok, err := s.SaveDanmakuSeason(ctx, edit); !ok || err != nil {
		t.Fatal(ok, err)
	}
	check(t, s.Close())
	s = openDB(t, path)
	now, err := s.DanmakuSeason(ctx, 1)
	check(t, err)
	if now.WorkID != 8 || now.Title != "银海" || now.Revision != 1 {
		t.Fatal(now)
	}
	if got, err := s.DanmakuLink(ctx, 1); err != nil || got.EpisodeID != 0 {
		t.Fatal(got, err)
	}
	for _, v := range []domain.DanmakuLink{other, manual} {
		if got, err := s.DanmakuLink(ctx, v.AssetID); err != nil || got != v {
			t.Fatal(got, err)
		}
	}
	if ok, err := s.SaveDanmakuSeason(ctx, before); ok || err != nil {
		t.Fatal("accepted stale correction", ok, err)
	}
	auto.AssetID = 4
	series, err := s.CreateSeries(ctx, "银海", domain.SeriesTV)
	check(t, err)
	n := 1.0
	auto.LocalEpisode, err = s.EnsureEpisode(ctx, domain.Episode{SeriesID: series, Number: &n}, nil)
	check(t, err)
	check(t, s.AssignAsset(ctx, auto.AssetID, []domain.EpisodeID{auto.LocalEpisode}))
	if ok, err := s.SaveMetadata(ctx, domain.Metadata{
		SeriesID: series, Origin: domain.OriginManual, Subject: domain.Subject{ID: 1, Episodes: 1},
		Episodes: []domain.SubjectEpisode{{ID: 10, Kind: domain.EpisodeRegular, Number: 1}},
	}, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.SaveAutoDanmakuLink(ctx, auto, domain.DanmakuLink{}); ok || err != nil {
		t.Fatal("accepted pre-edit answer", ok, err)
	}
	auto.SeasonRevision = 1
	if ok, err := s.SaveAutoDanmakuLink(ctx, auto, domain.DanmakuLink{}); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got, err := s.DanmakuLink(ctx, 4); err != nil || got != auto {
		t.Fatal(got, err)
	}
	now.WorkID = 0
	if ok, err := s.SaveDanmakuSeason(ctx, now); !ok || err != nil {
		t.Fatal(ok, err)
	}
	reset, err := s.DanmakuSeason(ctx, 1)
	check(t, err)
	if reset != (domain.DanmakuSeason{Subject: 1, Revision: 2}) {
		t.Fatal(reset)
	}
	for _, revision := range []int64{0, 1} {
		auto.SeasonRevision = revision
		if ok, err := s.SaveAutoDanmakuLink(ctx, auto, domain.DanmakuLink{}); ok || err != nil {
			t.Fatal("accepted pre-reset answer", ok, err)
		}
	}
}

func TestDanmakuSeasonRollback(t *testing.T) {
	ctx := t.Context()
	s := openDB(t, ":memory:")
	_, err := s.db.Exec(`INSERT INTO assets(id,size,hash,original_name,created_at) VALUES(1,1,'a','a.mkv',0);
		INSERT INTO danmaku_links(asset_id,episode_id,subject_id,subject_episode) VALUES(1,7,2,11);
		CREATE TRIGGER reject_reset BEFORE DELETE ON danmaku_links BEGIN SELECT RAISE(ABORT,'busy'); END;`)
	check(t, err)
	if saved, err := s.SaveDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 2, WorkID: 10}); saved || err == nil {
		t.Fatal("partial change", saved, err)
	}
	if got, err := s.DanmakuSeason(ctx, 2); err != nil || got.Revision != 0 || got.WorkID != 0 {
		t.Fatal(got, err)
	}
	if got, err := s.DanmakuLink(ctx, 1); err != nil || got.EpisodeID != 7 {
		t.Fatal(got, err)
	}
}

func TestDanmakuSeasonUpgradeFromV12(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "v12.db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	files, err := migrations.ReadDir("migrations")
	check(t, err)
	for _, f := range files[:12] {
		script, err := migrations.ReadFile("migrations/" + f.Name())
		check(t, err)
		_, err = db.Exec(string(script))
		check(t, err)
	}
	_, err = db.Exec(`PRAGMA user_version=12;
		INSERT INTO assets(id,size,hash,original_name,created_at) VALUES(1,1,'a','a.mkv',0),(2,1,'b','b.mkv',0);
		INSERT INTO danmaku_links(asset_id,service,episode_id,title,shift,origin) VALUES
		(1,'dandanplay',10000000001,'a',4000,'manual'),(2,'bilibili',202,'b',-2000,'auto')`)
	check(t, err)
	check(t, db.Close())
	s := openDB(t, path)
	for _, want := range []domain.DanmakuLink{
		{AssetID: 1, Service: domain.Dandanplay, EpisodeID: 10000000001, Title: "a", Shift: 4 * time.Second, Origin: domain.OriginManual},
		{AssetID: 2, Service: domain.Bilibili, EpisodeID: 202, Title: "b", Shift: -2 * time.Second, Origin: domain.OriginAuto},
	} {
		if got, err := s.DanmakuLink(ctx, want.AssetID); err != nil || got != want {
			t.Fatal(got, err, want)
		}
	}
	l, err := s.DanmakuLink(ctx, 1)
	check(t, err)
	l.WorkID = 1 << 40
	check(t, s.SaveDanmakuLink(ctx, l))
	check(t, s.Close())
	if got, err := openDB(t, path).DanmakuLink(ctx, 1); err != nil || got != l {
		t.Fatal(got, err)
	}
}

func TestDanmakuMappingRefreshIsAtomicAndSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	s := openDB(t, path)
	_, err := s.db.Exec(`INSERT INTO assets(id,size,hash,original_name,created_at) VALUES
		(1,1,'a','a.mkv',0),(2,1,'b','b.mkv',0),(3,1,'c','c.mkv',0),(4,1,'d','d.mkv',0);
		INSERT INTO danmaku_links(asset_id,episode_id,service,origin,work_id,subject_id) VALUES
		(1,71,'dandanplay','auto',7,1),(2,72,'dandanplay','manual',7,1),
		(3,73,'bilibili','auto',7,1),(4,74,'dandanplay','auto',7,2);
		CREATE TRIGGER reject_refresh BEFORE DELETE ON danmaku_links BEGIN SELECT RAISE(ABORT,'busy'); END;`)
	check(t, err)
	before := domain.DanmakuSeason{Subject: 1}
	next := domain.DanmakuSeason{Subject: 1, MappedWorkID: 8, MappingKey: "new", MappingRevision: 1, RefreshRevision: 1}
	if ok, err := s.RecordDanmakuMapping(ctx, before, next, domain.DanmakuLink{}); ok || err == nil {
		t.Fatal("partial refresh", ok, err)
	}
	if got, err := s.DanmakuSeason(ctx, 1); err != nil || got != before {
		t.Fatal(got, err)
	}
	_, err = s.db.Exec("DROP TRIGGER reject_refresh")
	check(t, err)
	if ok, err := s.RecordDanmakuMapping(ctx, before, next, domain.DanmakuLink{}); !ok || err != nil {
		t.Fatal(ok, err)
	}
	check(t, s.Close())
	s = openDB(t, path)
	if got, err := s.DanmakuSeason(ctx, 1); err != nil || got != next {
		t.Fatal(got, err)
	}
	for i, want := range []int64{0, 72, 73, 74} {
		if got, err := s.DanmakuLink(ctx, domain.AssetID(i+1)); err != nil || got.EpisodeID != want {
			t.Fatal(got, err)
		}
	}
}
