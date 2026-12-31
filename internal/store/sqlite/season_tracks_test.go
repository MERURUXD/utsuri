package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestSeasonTracks(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tracks.db")
	s := openDB(t, path)
	_, err := s.db.ExecContext(ctx, `INSERT INTO series(id,title,match_key,created_at,updated_at) VALUES(1,'A','a',0,0),(2,'B','b',0,0);
INSERT INTO seasons(id,series_id,number) VALUES(1,1,1),(2,1,2),(3,2,1);
INSERT INTO episodes(id,series_id,season_id,number) VALUES(1,1,1,1),(2,1,1,2),(3,1,2,1),(4,2,3,1),(5,1,NULL,3);
INSERT INTO assets(id,size,hash,original_name,match,created_at)
 SELECT id,1,id,'x','manual',0 FROM episodes;
INSERT INTO episode_assets SELECT id,id,0 FROM episodes;
INSERT INTO assets(id,size,hash,original_name,match,created_at) VALUES(6,1,'6','pair','manual',0),(7,1,'7','mixed','manual',0),(8,1,'8','unknown','manual',0);
INSERT INTO episode_assets VALUES(1,6,0),(2,6,1),(1,7,0),(3,7,1),(1,8,0),(5,8,1);`)
	check(t, err)
	check(t, s.SavePrefs(ctx, domain.AssetPrefs{AssetID: 1, SubtitleDelay: -time.Second}))
	check(t, s.SaveAudioChoice(ctx, 1, "jpn"))
	check(t, s.SaveSubtitleChoice(ctx, domain.AssetPrefs{AssetID: 1, SubtitleLang: "zh-Hant", SubtitlePath: "first.ass"}))
	check(t, s.Close())
	s = openDB(t, path)
	want := domain.SeasonTracks{AudioLang: "jpn", SubtitleLang: "zh-Hant", SubtitleExternal: true}
	assert := func(id domain.AssetID, expected domain.SeasonTracks) {
		t.Helper()
		got, err := s.SeasonTracks(ctx, id)
		check(t, err)
		if got != expected {
			t.Fatalf("asset %d: %+v, want %+v", id, got, expected)
		}
	}
	for _, id := range []domain.AssetID{3, 4, 5, 7, 8} {
		assert(id, domain.SeasonTracks{})
		check(t, s.SaveAudioChoice(ctx, id, "eng"))
	}
	for _, id := range []domain.AssetID{1, 2, 6} {
		assert(id, want)
	}
	prefs, err := s.Prefs(ctx, 1)
	check(t, err)
	if prefs != (domain.AssetPrefs{AssetID: 1, AudioLang: "jpn", SubtitleLang: "zh-Hant", SubtitlePath: "first.ass", SubtitleDelay: -time.Second}) {
		t.Fatal(prefs)
	}
	check(t, s.SaveSubtitleChoice(ctx, domain.AssetPrefs{AssetID: 6, SubtitleOff: true}))
	assert(2, domain.SeasonTracks{AudioLang: "jpn", SubtitleOff: true})
	check(t, s.SaveSubtitleChoice(ctx, domain.AssetPrefs{AssetID: 1, SubtitleIndex: 2}))
	check(t, s.Close())
	s = openDB(t, path)
	assert(2, domain.SeasonTracks{AudioLang: "jpn"})
	prefs, err = s.Prefs(ctx, 1)
	check(t, err)
	if prefs != (domain.AssetPrefs{AssetID: 1, AudioLang: "jpn", SubtitleIndex: 2, SubtitleDelay: -time.Second}) {
		t.Fatal(prefs)
	}
	check(t, s.SaveSubtitleChoice(ctx, domain.AssetPrefs{AssetID: 6, SubtitleOff: true}))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.SaveAudioChoice(canceled, 2, "eng"); domain.CodeOf(err) != domain.CodeCanceled {
		t.Fatal(err)
	}
	_, err = s.db.ExecContext(ctx, `CREATE TRIGGER reject_season BEFORE UPDATE ON season_tracks BEGIN SELECT RAISE(ABORT,'test'); END`)
	check(t, err)
	if err := s.SaveAudioChoice(ctx, 2, "eng"); err == nil {
		t.Fatal("expected rollback")
	}
	if err := s.SaveSubtitleChoice(ctx, domain.AssetPrefs{AssetID: 2, SubtitleIndex: 1}); err == nil {
		t.Fatal("expected subtitle selection to roll back with the season update")
	}
	prefs, err = s.Prefs(ctx, 2)
	check(t, err)
	if prefs != (domain.AssetPrefs{}) {
		t.Fatal(prefs)
	}
	assert(1, domain.SeasonTracks{AudioLang: "jpn", SubtitleOff: true})
}
