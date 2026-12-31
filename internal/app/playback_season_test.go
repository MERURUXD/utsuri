package app_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/store/sqlite"
)

// Use fresh streams on every open so selections cannot survive in the mock.
type seasonEngine struct {
	*playback.Mock
	added chan string
}

func (m *seasonEngine) Open(ctx context.Context, req playback.OpenRequest) error {
	m.Streams = []playback.Track{
		{ID: "en", Kind: playback.TrackAudio, Language: "eng"},
		{ID: "ja", Kind: playback.TrackAudio, Language: "jpn"},
		{ID: "sub", Kind: playback.TrackSubtitle, Language: "eng"},
		{ID: "zh", Kind: playback.TrackSubtitle, Language: "zh-Hant"},
	}
	return m.Mock.Open(ctx, req)
}

func (m *seasonEngine) AddSubtitle(ctx context.Context, path, title, lang string, selected bool) error {
	if err := m.Mock.AddSubtitle(ctx, path, title, lang, selected); err != nil {
		return err
	}
	m.added <- path
	return nil
}

func TestSeasonTrackChoices(t *testing.T) {
	ctx := t.Context()
	a, _, eps := fixture(t)
	db := a.Catalog.(*sqlite.Store)
	assets := []domain.AssetView{eps[0].Assets[0], eps[1].Assets[0], eps[3].Assets[0], eps[0].Assets[1]}
	var paths []string
	for i, v := range assets {
		season, number := 1, float64(i+1)
		if i == 3 {
			season = 2
			number = 1
		}
		check(t, a.Assign(ctx, v.Asset.ID, domain.Episode{SeriesID: eps[0].Episode.SeriesID, Number: &number}, &season))
		path := strings.TrimSuffix(v.Path, filepath.Ext(v.Path)) + ".cht.ass"
		paths = append(paths, path)
		check(t, os.WriteFile(path, []byte("test"), 0600))
	}
	m := &seasonEngine{Mock: playback.NewMock(), added: make(chan string, 10)}
	a = app.New(app.Deps{Catalog: db, Store: db, Engine: func() (playback.Backend, error) { return m, nil }})
	check(t, a.SavePrefs(ctx, domain.AssetPrefs{AssetID: assets[2].Asset.ID, AudioLang: "en", SubtitleLang: "eng", SubtitleDelay: time.Second}))
	p, err := a.OpenPlayer(ctx, app.PlayRequest{Path: assets[0].Path, AudioLanguages: []string{"en"}, SubtitleLanguages: []string{"en"}})
	check(t, err)
	defer p.Close()
	assert := func(g playback.Generation, delay time.Duration, want ...playback.TrackID) {
		t.Helper()
		// Configuration makes one audio and one subtitle selection.
		wait(t, p, g, playback.UpdateTracks)
		wait(t, p, g, playback.UpdateTracks)
		tracks, err := p.Tracks(ctx)
		check(t, err)
		var got []playback.TrackID
		for _, tr := range tracks {
			if tr.Selected {
				got = append(got, tr.ID)
			}
		}
		if !slices.Equal(got, want) || m.State().SubtitleDelay != delay {
			t.Fatalf("generation %d: got %v at %v, want %v at %v", g, got, m.State().SubtitleDelay, want, delay)
		}
	}
	assert(1, 0, "en", "sub")
	check(t, p.SelectTrack(ctx, playback.TrackAudio, "ja"))
	check(t, p.AddSubtitle(ctx, paths[0], "", "zh-Hant", true))
	check(t, p.SetSubtitleDelay(ctx, -time.Second))
	if err := p.SelectTrack(ctx, playback.TrackSubtitle, "missing"); err == nil {
		t.Fatal("accepted missing track")
	}
	check(t, m.Emit(ctx, playback.Event{Generation: 1, Kind: playback.EventEnded, Outcome: playback.OutcomeEOF}))
	assert(2, 0, "ja", "external-4")
	for _, want := range paths[:2] {
		select {
		case got := <-m.added:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		default:
			t.Fatal("missing subtitle")
		}
	}
	prefs, err := a.Prefs(ctx, assets[1].Asset.ID)
	check(t, err)
	if prefs != (domain.AssetPrefs{}) {
		t.Fatal("inherited choice became an override", prefs)
	}
	check(t, p.Pause(ctx))
	check(t, p.Play(ctx))
	check(t, p.SelectTrack(ctx, playback.TrackSubtitle, ""))
	check(t, p.Next(ctx))
	assert(3, time.Second, "en", "sub")
	check(t, p.SetSubtitleDelay(ctx, 2*time.Second))
	check(t, p.Jump(ctx, 0))
	assert(4, -time.Second, "ja", "external-4")
	season, err := db.SeasonTracks(ctx, assets[0].Asset.ID)
	check(t, err)
	if season != (domain.SeasonTracks{AudioLang: "jpn", SubtitleOff: true}) {
		t.Fatal("replay overwrote season choices", season)
	}
	check(t, p.Jump(ctx, 3))
	assert(5, 0, "en", "sub")

	// A timing-only override must still inherit both track choices.
	check(t, a.SavePrefs(ctx, domain.AssetPrefs{AssetID: assets[1].Asset.ID, SubtitleDelay: 500 * time.Millisecond}))
	check(t, p.Jump(ctx, 1))
	assert(6, 500*time.Millisecond, "ja")
	check(t, p.AddSubtitle(ctx, paths[1], "", "zh-Hant", false))
	season, err = db.SeasonTracks(ctx, assets[1].Asset.ID)
	check(t, err)
	if !season.SubtitleOff {
		t.Fatal("adding an unselected sidecar enabled subtitles", season)
	}
	check(t, p.SelectTrack(ctx, playback.TrackSubtitle, "sub"))
	season, err = db.SeasonTracks(ctx, assets[1].Asset.ID)
	check(t, err)
	if season != (domain.SeasonTracks{AudioLang: "jpn", SubtitleLang: "eng"}) {
		t.Fatal(season)
	}
}
