package desktop

import (
	"context"
	"image/color"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/settings"
	"utsuri/internal/watch"
)

func TestDetailResumeMatchesPlayback(t *testing.T) {
	const length = 23*time.Minute + 45*time.Second
	for _, tc := range []struct {
		name     string
		position time.Duration
		disable  bool
		start    time.Duration
	}{
		{"short stop", 5339 * time.Millisecond, false, 0},
		{"end zone", length - time.Minute, false, 0},
		{"disabled while open", 8 * time.Minute, true, 0},
		{"in progress", 8 * time.Minute, false, 8 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _, _ := customRig(t, map[string]string{"纸船/[组] 纸船 - 01 [1080p].mkv": "one"}, nil)
			r.see("最近添加")
			c := r.desk.shelf.Peek().cards[0]
			ep, err := r.app.EpisodeByID(t.Context(), c.Next.ID)
			if err != nil {
				t.Fatal(err)
			}
			db := r.app.Catalog.(watch.Store)
			now := time.Now()
			p := domain.PlaybackProgress{AssetID: ep.Assets[0].Asset.ID, Position: tc.position, Duration: length}
			h := domain.WatchHistory{
				AssetID: p.AssetID, EpisodeID: &ep.Episode.ID, StartedAt: now.Add(-tc.position),
				EndedAt: &now, EndPos: tc.position, Reason: domain.EndStopped,
			}
			h.ID, err = db.StartHistory(t.Context(), h)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.SaveCheckpoint(t.Context(), watch.Checkpoint{History: h, Progress: p, At: now}); err != nil {
				t.Fatal(err)
			}

			r.desk.openSeries(c.Series.ID, "")
			r.until("loaded episode card", func() bool { return r.shows("第 1 集") })
			r.rest()
			if tc.disable {
				r.see("继续第 1 集")
				r.desk.set(func(s *settings.Settings) { s.Resume = false })
				r.rest()
			}
			label := "播放第 1 集"
			if tc.start > 0 {
				label = "继续第 1 集"
				if !r.HasExactText("在看") || !r.HasExactText("还剩 16 分钟") || !r.HasExactText("看到 8:00") {
					t.Errorf("missing resume information: %q", r.Texts())
				}
			} else if !r.HasExactText("未看") || r.HasText("还剩") || r.HasText("看到 ") {
				t.Errorf("unexpected resume information: %q", r.Texts())
			}
			if missed := r.Untracked(); len(missed) > 0 {
				t.Errorf("untracked reads: %q", missed)
			}
			if static := r.StaticEffects(); len(static) > 0 {
				t.Errorf("static effects: %q", static)
			}
			checkDetailStart(r, label, tc.start)
		})
	}
}

func TestDetailResumeRewatch(t *testing.T) {
	at := time.Unix(1000, 0)
	r := newRigWith(t, func(d *app.Deps, _ string) {
		d.Clock = func() time.Time { return at }
		d.Policy = watch.DefaultPolicy()
		d.Policy.ResumeRewind = 7 * time.Second
	}, "纸船")
	r.see("最近添加")
	id := r.desk.shelf.Peek().cards[0].Series.ID
	eps, err := r.app.Episodes(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	// Only progress newer than the watched mark belongs to a new viewing.
	for i, watched := range []time.Time{at, at.Add(-time.Minute)} {
		ep := eps[i].Episode.ID
		if err := r.app.Catalog.(watch.Store).SetWatched(t.Context(), ep, true, watched); err != nil {
			t.Fatal(err)
		}
		saveProgress(t, r, app.PlayRequest{EpisodeID: ep}, 8*time.Minute)
	}
	still := writeSolidPNG(t, r.dir, "still.png", 160, 90, color.NRGBA{A: 255})
	r.desk.requests.Wait()
	r.desk.calls.artwork = func(context.Context, domain.SeriesID) (domain.Artwork, error) {
		return domain.Artwork{Stills: map[domain.EpisodeID]domain.Still{eps[1].Episode.ID: {File: still}}}, nil
	}
	r.desk.openSeries(id, "")
	r.see("全部剧集")
	r.rest()
	for name, want := range map[string]string{"第 1 集": "24:00", "第 2 集": "看到 7:53"} {
		if a, ok := r.AccessNamed(name); !ok || a.Description != want {
			t.Errorf("%s: got %q, want %q", name, a.Description, want)
		}
	}
	checkDetailStart(r, "第 2 集", 8*time.Minute-7*time.Second)
}

func checkDetailStart(r *rig, label string, want time.Duration) {
	r.Helper()
	r.press(label)
	m := nextMock(r)
	r.until("player opened", func() bool { return len(m.State().Opens) > 0 })
	if got := m.State().Opens[0].Start; got != want {
		r.Errorf("%s started at %v, want %v", label, got, want)
	}
}

func TestDetailResumeSkipsOfflineNext(t *testing.T) {
	r, _, _ := customRig(t, map[string]string{
		"海雾与口琴/[组] 海雾与口琴 - 01 [1080p].mkv": "episode one",
		"海雾与口琴/[组] 海雾与口琴 - 03 [1080p].mkv": "episode three",
	}, nil)
	offlineSecondEpisode(r)
	id := seriesByTitle(t, r.app, "海雾与口琴").Series.ID
	eps, err := r.app.Episodes(t.Context(), id)
	if err != nil || len(eps) != 3 {
		t.Fatalf("episodes: %d, %v", len(eps), err)
	}
	if err := r.app.SetWatched(t.Context(), eps[0].Episode.ID, true); err != nil {
		t.Fatal(err)
	}
	saveProgress(t, r, app.PlayRequest{EpisodeID: eps[2].Episode.ID}, 8*time.Minute)
	r.reload()
	if next := r.desk.shelf.Peek().cards[0].Next; next == nil || next.ID != eps[1].Episode.ID {
		t.Fatal("expected the catalog to point at the offline episode")
	}
	// While the episodes load, the poster only knows that some are unavailable.
	ready := make(chan struct{})
	seasons := r.desk.calls.seasons
	r.desk.calls.seasons = func(eps []domain.EpisodeView, meta domain.Metadata) []app.Season {
		<-ready
		return seasons(eps, meta)
	}
	func() {
		defer close(ready)
		r.desk.openSeries(id, "")
		r.see("看过 1 集")
		if !r.shows("播放") || r.shows("播放第 2 集") {
			t.Errorf("premature episode label: %q", r.Texts())
		}
	}()
	r.until("offline second episode", func() bool {
		card, ok := r.AccessNamed("第 2 集")
		return ok && card.Disabled
	})
	r.rest()
	if !r.shows("继续第 3 集") || !r.HasExactText("还剩 16 分钟") {
		t.Fatalf("detail did not identify the playable episode: %q", r.Texts())
	}
	r.desk.set(func(s *settings.Settings) { s.Resume = false })
	r.rest()
	if !r.shows("播放第 3 集") || r.HasText("还剩") {
		t.Fatalf("disabling resume changed the target or kept its position: %q", r.Texts())
	}
	r.desk.set(func(s *settings.Settings) { s.Resume = true })
	r.rest()
	r.press("继续第 3 集")
	m := nextMock(r)
	r.until("series playback", func() bool { return len(m.State().Opens) > 0 })
	got := m.State().Opens[0]
	if got.Path != eps[2].Assets[0].Path || got.Start != 8*time.Minute {
		t.Errorf("expected episode three at eight minutes, got %+v", got)
	}
}
