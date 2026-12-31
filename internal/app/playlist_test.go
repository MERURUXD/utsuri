package app_test

import (
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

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
