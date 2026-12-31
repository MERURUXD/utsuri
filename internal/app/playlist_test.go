package app_test

import (
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/watch"
)

func TestNoResumeAfterVersionSwitch(t *testing.T) {
	ctx := t.Context()
	a, m, eps := fixture(t)
	combined := eps[1].Assets[0]
	check(t, a.AssignAsset(ctx, combined.Asset.ID, []domain.EpisodeID{eps[0].Episode.ID, eps[1].Episode.ID}))
	db := a.Catalog.(watch.Store)
	at := time.Unix(0, 0)
	h := domain.WatchHistory{AssetID: combined.Asset.ID, StartedAt: at, EndedAt: &at, Reason: domain.EndStopped}
	var err error
	h.ID, err = db.StartHistory(ctx, h)
	check(t, err)
	progress := domain.PlaybackProgress{AssetID: h.AssetID, Position: 8 * time.Minute, Duration: 48 * time.Minute}
	check(t, db.SaveCheckpoint(ctx, watch.Checkpoint{History: h, Progress: progress, At: at}))

	// Switching to a single episode keeps the live position. The combined
	// file returns to the playlist for episode two, without its saved start.
	const from = 15 * time.Second
	p, err := a.OpenPlayer(ctx, app.PlayRequest{Path: combined.Path, NoResume: true, From: from})
	check(t, err)
	defer p.Close()
	wait(t, p, 1, playback.UpdateState)
	check(t, p.SwitchVersion(ctx, eps[0].Assets[1].Asset.ID))
	if got := wait(t, p, 2, playback.UpdateState).Snapshot.Position; got != from {
		t.Fatalf("switched version at %v, want %v", got, from)
	}
	check(t, m.Emit(ctx, playback.Event{Generation: 2, Kind: playback.EventEnded, Outcome: playback.OutcomeEOF}))
	if got := wait(t, p, 3, playback.UpdateState).Snapshot.Item; got.Path != combined.Path || got.Start != 0 {
		t.Fatalf("auto-advanced to %+v, want the combined file from the start", got)
	}
}

func TestSeriesTarget(t *testing.T) {
	a := app.New(app.Deps{})
	progress := func(at int64) *domain.PlaybackProgress {
		return &domain.PlaybackProgress{Position: 8 * time.Minute, Duration: 24 * time.Minute, UpdatedAt: time.Unix(at, 0)}
	}
	eps := []domain.EpisodeView{
		{Episode: domain.Episode{ID: 1}, Assets: []domain.AssetView{{Path: "first", Progress: progress(1)}}},
		{Episode: domain.Episode{ID: 2}, Assets: []domain.AssetView{{Progress: progress(4)}}},
		{Episode: domain.Episode{ID: 3, Kind: domain.EpisodeOpening}, Assets: []domain.AssetView{{Path: "opening", Progress: progress(3)}}},
		{Episode: domain.Episode{ID: 4}, Assets: []domain.AssetView{{Path: "default"}, {Path: "other", Progress: progress(2)}}},
	}
	checkTarget := func(next domain.EpisodeID, path string, start time.Duration) {
		t.Helper()
		got := a.SeriesTarget(eps, next)
		if got.Asset == nil || got.Asset.Path != path || got.Start != start {
			t.Fatalf("next %d: got %+v at %v, want %s at %v", next, got.Asset, got.Start, path, start)
		}
	}
	checkTarget(4, "default", 0)
	checkTarget(2, "other", 8*time.Minute)
	checkTarget(0, "other", 8*time.Minute)
	eps[3].Assets[1].Progress.Completed = true
	checkTarget(2, "first", 8*time.Minute)
	eps[0].Assets[0].Progress = nil
	checkTarget(2, "default", 0)
	eps[3].Watch.Watched = true
	checkTarget(2, "first", 0)
	if got := a.SeriesTarget(eps[1:3], 2); got.Asset != nil || got.Episode != nil {
		t.Fatalf("expected no playable episode, got %+v", got)
	}
}
