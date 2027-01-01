package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"utsuri/internal/domain"
)

// Pause the late job at the catalog write boundary, after its network work.
type pausedDanmakuCatalog struct {
	Catalog
	started chan struct{}
	resume  chan struct{}
}

func (c *pausedDanmakuCatalog) SaveAutoDanmakuLink(ctx context.Context, link, expected domain.DanmakuLink) (bool, error) {
	close(c.started)
	<-c.resume
	return c.Catalog.SaveAutoDanmakuLink(ctx, link, expected)
}

func TestDanmakuConcurrentEditAtWrite(t *testing.T) {
	for _, action := range []string{"unlink", "manual", "other automatic", "shift", "reassign", "remap"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			f := newDanmakuFixture(t)
			before := f.beginUpgrade(t, DanmakuOptions{}).Link
			owned, err := f.episodesOfAsset(ctx, f.id)
			followOK(t, err)
			m, err := f.Metadata(ctx, owned[0].SeriesID)
			followOK(t, err)
			gate := &pausedDanmakuCatalog{f.Catalog, make(chan struct{}), make(chan struct{})}
			worker := New(f.d)
			worker.Catalog = gate
			done := make(chan error, 1)
			go func() {
				done <- worker.UpgradeDanmaku(ctx, f.path, before)
			}()
			select {
			case err := <-done:
				t.Fatalf("upgrade skipped the write: %v", err)
			case <-gate.started:
			}
			want := before
			var editErr error
			switch action {
			case "unlink":
				want = domain.DanmakuLink{}
				editErr = f.UnlinkDanmaku(ctx, f.path)
			case "manual":
				want.Origin = domain.OriginManual
				editErr = f.SaveDanmakuLink(ctx, want)
			case "other automatic":
				want.EpisodeID++
				editErr = f.SaveDanmakuLink(ctx, want)
			case "shift":
				want.Shift = -time.Second
				editErr = f.SaveDanmakuLink(ctx, want)
			case "reassign":
				editErr = f.AssignAsset(ctx, f.id, nil)
			case "remap":
				m.Episodes[0].ID++
				_, editErr = f.SaveMetadata(ctx, m, "", nil)
			}
			close(gate.resume)
			err = <-done
			followOK(t, editErr)
			if got := f.linked(t); got != want || !errors.Is(err, context.Canceled) {
				t.Fatalf("late upgrade returned %v and left %+v, want %+v", err, got, want)
			}
		})
	}
}

func TestDanmakuReassignDuringDownload(t *testing.T) {
	f := seasonDanmakuFixture(t)
	ctx := t.Context()
	owned, err := f.episodesOfAsset(ctx, f.id)
	followOK(t, err)
	m, err := f.Metadata(ctx, owned[0].SeriesID)
	followOK(t, err)
	m.Subject.Episodes = 2
	m.Episodes = append(m.Episodes, domain.SubjectEpisode{ID: 12, Number: 2, Sort: 2, Kind: domain.EpisodeRegular})
	_, err = f.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	f.onRequest = func(path string) {
		if path == "/api/v2/comment/10000000001" {
			n := 2.0
			followOK(t, f.Assign(ctx, f.id, domain.Episode{SeriesID: m.SeriesID, Number: &n}, nil))
		}
	}
	got, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	if !errors.Is(err, context.Canceled) || got.Source != DanmakuNone || f.linked(t).EpisodeID != 0 {
		t.Fatal("played or saved the old episode", got.Link, err, f.linked(t))
	}
}

func TestDanmakuCheckBeforeFileFallback(t *testing.T) {
	for _, action := range []string{"manual", "reassign", "unlink"} {
		t.Run(action, func(t *testing.T) {
			f := newDanmakuFixture(t)
			ctx := t.Context()
			if action == "unlink" {
				f.save(t, domain.Bilibili, domain.OriginAuto)
			}
			var want domain.DanmakuLink
			f.onRequest = func(path string) {
				if path != "/api/v2/bangumi/bgmtv/1" {
					return
				}
				switch action {
				case "manual":
					followOK(t, f.LinkDanmaku(ctx, f.path, DanmakuEpisode{Service: domain.Bilibili, ID: 101}))
					want = f.linked(t)
				case "reassign":
					followOK(t, f.AssignAsset(ctx, f.id, nil))
				case "unlink":
					followOK(t, f.UnlinkDanmaku(ctx, f.path))
				}
			}
			got, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			if !errors.Is(err, context.Canceled) || got.Source != DanmakuNone || f.linked(t) != want ||
				!slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1"}) {
				t.Fatal(got.Link, err, f.calls, f.linked(t))
			}
		})
	}
}

func TestDanmakuAutoWriteRequiresSameSnapshot(t *testing.T) {
	f := newDanmakuFixture(t)
	ctx := t.Context()
	auto := domain.DanmakuLink{AssetID: f.id, EpisodeID: 5, Service: domain.Dandanplay, Origin: domain.OriginAuto}
	manual := f.save(t, domain.Bilibili, domain.OriginManual)
	for _, expected := range []domain.DanmakuLink{{}, manual} {
		saved, err := f.SaveAutoDanmakuLink(ctx, auto, expected)
		followOK(t, err)
		if saved || f.linked(t) != manual {
			t.Fatalf("accepted stale or manual snapshot: %+v", expected)
		}
	}
	followOK(t, f.UnlinkDanmaku(ctx, f.path))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if saved, err := f.SaveAutoDanmakuLink(canceled, auto, domain.DanmakuLink{}); saved || !errors.Is(err, context.Canceled) || f.linked(t).EpisodeID != 0 {
		t.Fatalf("canceled insert: %v %v", saved, err)
	}
}

func TestDanmakuUpgradeAfterReassignment(t *testing.T) {
	f := newDanmakuFixture(t)
	ctx := t.Context()
	v := f.beginUpgrade(t, DanmakuOptions{})
	followOK(t, f.AssignAsset(ctx, f.id, nil))
	followOK(t, f.UpgradeDanmaku(ctx, f.path, v.Link))
	if len(f.calls) != 0 || f.linked(t) != v.Link {
		t.Fatal("late lookup after reassignment", f.calls, f.linked(t))
	}
}

func TestDanmakuManualChangeDuringDownload(t *testing.T) {
	f := newDanmakuFixture(t)
	ctx := t.Context()
	f.save(t, domain.Bilibili, domain.OriginManual)
	f.onRequest = func(path string) {
		if path == "/101.xml" {
			followOK(t, f.LinkDanmaku(ctx, f.path, DanmakuEpisode{ID: 42}))
		}
	}
	v, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	if !errors.Is(err, context.Canceled) || v.Source != DanmakuNone || f.linked(t).EpisodeID != 42 {
		t.Fatal(v.Link, err, f.linked(t))
	}
}
