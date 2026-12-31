package app

import (
	"context"
	"errors"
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
	for _, action := range []string{"unlink", "manual", "other automatic", "shift"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			f := newDanmakuFixture(t)
			before := f.save(t, domain.Bilibili, domain.OriginAuto)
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
			}
			close(gate.resume)
			err := <-done
			followOK(t, editErr)
			if got := f.linked(t); got != want || !errors.Is(err, context.Canceled) {
				t.Fatalf("late upgrade returned %v and left %+v, want %+v", err, got, want)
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
