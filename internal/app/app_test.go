package app_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/store/sqlite"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (*app.App, *playback.Mock, []domain.EpisodeView) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "test.db"), sqlite.Options{Key: parser.MatchKey})
	check(t, err)
	t.Cleanup(func() { check(t, db.Close()) })
	m := playback.NewMock()
	// SQLite timestamps have millisecond precision. Give consecutive mock
	// updates distinct times even when a version switch completes in one tick.
	var ticks atomic.Int64
	used := false
	a := app.New(app.Deps{Clock: func() time.Time { return time.UnixMilli(ticks.Add(1)) }, Catalog: db, Store: db, PreferredLanguages: []string{"zh-Hans", "en"}, Engine: func() (playback.Backend, error) {
		// Later players get an engine of their own: closing one is final.
		b := m
		if used {
			b = playback.NewMock()
		}
		used = true
		return b, nil
	}})
	root, err := a.AddRoot(ctx, t.TempDir())
	check(t, err)
	var files []library.File
	for i, name := range []string{"one.mkv", "alternative.mkv", "pair.mkv", "opening.mkv", "four.mkv"} {
		check(t, os.WriteFile(filepath.Join(root.Path, name), []byte(name), 0600))
		parsed := parser.Result{Title: "空", Confidence: 1, Kind: domain.EpisodeRegular, Episodes: [][]float64{{1}, {1}, {2, 3}, {1}, {4}}[i]}
		if i == 3 {
			parsed.Kind = domain.EpisodeOpening
		}
		st, err := os.Stat(filepath.Join(root.Path, name))
		check(t, err)
		files = append(files, library.File{Source: domain.MediaSource{RelPath: name, Size: st.Size(), ModTime: st.ModTime()}, Hash: name, Parsed: parsed})
	}
	check(t, db.SaveFiles(ctx, root.ID, files))
	check(t, db.FinishScan(ctx, root.ID, true, nil))
	cards, err := a.Series(ctx, domain.SeriesQuery{})
	check(t, err)
	if len(cards) != 1 {
		t.Fatal(cards)
	}
	eps, err := a.Episodes(ctx, cards[0].Series.ID)
	check(t, err)
	if len(eps) != 5 || len(eps[0].Assets) != 2 {
		t.Fatal(eps)
	}
	return a, m, eps
}

func wait(t *testing.T, p *app.Playback, g playback.Generation, k playback.UpdateKind) playback.Update {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case u, ok := <-p.Updates:
			if !ok {
				t.Fatal("closed before update")
			}
			if u.Snapshot.Generation == g && u.Kind == k && (k != playback.UpdateState || u.Snapshot.State == playback.StatePlaying) {
				return u
			}
		case <-timer.C:
			t.Fatalf("missing update %d: %+v", k, p.Snapshot())
		}
	}
}

func TestInitialPlaybackSettings(t *testing.T) {
	a, m, eps := fixture(t)
	m.Shaders = true
	initial := &app.PlaybackSettings{Volume: 15, Speed: 1.25, Muted: true, Upscale: playback.UpscaleLight}
	p, err := a.OpenPlayer(t.Context(), app.PlayRequest{EpisodeID: eps[0].Episode.ID, Initial: initial})
	check(t, err)
	defer p.Close()
	var first playback.Update
	select {
	case first = <-p.Updates:
	case <-time.After(3 * time.Second):
		t.Fatal("missing opening update")
	}
	s := first.Snapshot
	if first.Kind != playback.UpdateState || s.State != playback.StateOpening ||
		s.Volume != 15 || s.Speed != 1.25 || !s.Muted || s.UpscaleActive != playback.UpscaleLight {
		t.Fatalf("first update = %+v", first)
	}
	wait(t, p, 1, playback.UpdateState)
	check(t, p.Next(t.Context()))
	s = wait(t, p, 2, playback.UpdateState).Snapshot
	if s.Volume != 15 || s.Speed != 1.25 || !s.Muted || s.UpscaleActive != playback.UpscaleLight {
		t.Fatalf("next item = %+v", s)
	}
}

func TestInvalidPlaybackSettingsCloseBeforeOpen(t *testing.T) {
	a, m, eps := fixture(t)
	p, err := a.OpenPlayer(t.Context(), app.PlayRequest{
		EpisodeID: eps[0].Episode.ID,
		Initial:   &app.PlaybackSettings{Volume: 101, Speed: 1},
	})
	if p != nil {
		p.Close()
		t.Fatal("accepted out-of-range volume")
	}
	if s := m.State(); domain.CodeOf(err) != domain.CodeInvalidArgument || len(s.Opens) != 0 || !s.Closed {
		t.Fatalf("initial settings failure: %v, engine %+v", err, s)
	}
}

func TestPlaylistAndSwitch(t *testing.T) {
	ctx := t.Context()
	a, m, eps := fixture(t)
	first, alt := eps[0].Assets[0], eps[0].Assets[1]
	p, err := a.OpenPlayer(ctx, app.PlayRequest{SeriesID: eps[0].Episode.SeriesID})
	check(t, err)
	defer p.Close()
	list := p.Playlist()
	if len(list) != 3 || list[0].Path != first.Path || list[1].Path != eps[1].Assets[0].Path || list[2].Path != eps[3].Assets[0].Path {
		t.Fatal(list)
	}
	wait(t, p, 1, playback.UpdateState)
	if err = p.SwitchVersion(ctx, eps[1].Assets[0].Asset.ID); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	check(t, m.Emit(ctx, playback.Event{Kind: playback.EventPosition, Generation: 1, Position: 23 * time.Second}))
	wait(t, p, 1, playback.UpdatePosition)
	check(t, p.SwitchVersion(ctx, alt.Asset.ID))
	s := wait(t, p, 2, playback.UpdateState).Snapshot
	if s.Position != 23*time.Second || s.Item.Path != alt.Path {
		t.Fatal(s)
	}
	check(t, m.Emit(ctx, playback.Event{Kind: playback.EventPosition, Generation: 2, Position: 24 * time.Second}))
	wait(t, p, 2, playback.UpdatePosition)
	check(t, p.Close())
	check(t, p.Close())
	h, err := a.History(ctx, 0, 0)
	check(t, err)
	if len(h) != 2 || h[0].History.EndPos != 24*time.Second || h[1].History.EndPos != 23*time.Second || !m.State().Closed {
		t.Fatal(h)
	}
	v, err := a.Continue(ctx, 1)
	check(t, err)
	if len(v) != 1 || v[0].Resume != 24*time.Second {
		t.Fatal(v)
	}
}

func TestTracks(t *testing.T) {
	ctx := t.Context()
	a, m, eps := fixture(t)
	m.Streams = []playback.Track{{ID: "en", Kind: playback.TrackSubtitle, Language: "eng"}, {ID: "ja", Kind: playback.TrackAudio, Language: "ja"}}
	v := eps[0].Assets[0]
	path := v.Path[:len(v.Path)-4] + ".chs.srt"
	check(t, os.WriteFile(path, []byte("test"), 0600))
	check(t, a.SavePrefs(ctx, domain.AssetPrefs{AssetID: eps[1].Assets[0].Asset.ID, SubtitleOff: true, SubtitleDelay: time.Second}))
	p, err := a.OpenPlayer(ctx, app.PlayRequest{Path: v.Path})
	check(t, err)
	defer p.Close()
	wait(t, p, 1, playback.UpdateTracks)
	ts, err := p.Tracks(ctx)
	check(t, err)
	if len(ts) != 3 || !ts[2].Selected || !ts[2].External {
		t.Fatal(ts)
	}
	check(t, p.SelectTrack(ctx, playback.TrackSubtitle, ts[2].ID))
	check(t, p.SelectTrack(ctx, playback.TrackAudio, "ja"))
	check(t, p.SetSubtitleDelay(ctx, -time.Second))
	prefs, err := a.Prefs(ctx, v.Asset.ID)
	check(t, err)
	if prefs.AudioLang != "ja" || prefs.SubtitlePath != path || prefs.SubtitleDelay != -time.Second {
		t.Fatal(prefs)
	}
	check(t, p.SelectTrack(ctx, playback.TrackSubtitle, "en"))
	prefs, err = a.Prefs(ctx, v.Asset.ID)
	check(t, err)
	if prefs.SubtitleLang != "eng" || prefs.SubtitlePath != "" {
		t.Fatal(prefs)
	}
	check(t, m.Emit(ctx, playback.Event{Generation: 1, Kind: playback.EventEnded, Outcome: playback.OutcomeEOF}))
	wait(t, p, 2, playback.UpdateTracks)
	ts, err = p.Tracks(ctx)
	check(t, err)
	if ts[0].Selected || ts[2].Selected || m.State().SubtitleDelay != time.Second {
		t.Fatal(ts, m.State())
	}
}

func TestOutsideAndFailure(t *testing.T) {
	for _, failed := range []bool{false, true} {
		a, m, eps := fixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		req := app.PlayRequest{Path: filepath.Join(t.TempDir(), "outside.mkv")}
		if failed {
			m.OpenError = domain.E(domain.CodeOpenFailed, "mock", nil)
			req = app.PlayRequest{EpisodeID: eps[0].Episode.ID}
		}
		p, err := a.OpenPlayer(ctx, req)
		cancel()
		check(t, err)
		if failed {
			if u := wait(t, p, 1, playback.UpdateItemEnded); u.Outcome != playback.OutcomeError {
				t.Fatal(u)
			}
		} else {
			wait(t, p, 1, playback.UpdateState)
			check(t, p.SetSubtitleDelay(t.Context(), time.Second))
		}
		check(t, p.Close())
		h, err := a.History(t.Context(), 0, 0)
		check(t, err)
		if len(h) != 0 {
			t.Fatal(h)
		}
	}
}

func TestStoredPreferencesAndWatchedStart(t *testing.T) {
	ctx := t.Context()
	a, m, eps := fixture(t)
	v := eps[0].Assets[1]
	m.Streams = []playback.Track{{ID: "en", Kind: playback.TrackSubtitle, Language: "eng"}, {ID: "ja", Kind: playback.TrackAudio, Language: "jpn"}}
	check(t, os.WriteFile(v.Path[:len(v.Path)-4]+".chs.srt", []byte("test"), 0600))
	check(t, a.SavePrefs(ctx, domain.AssetPrefs{AssetID: v.Asset.ID, SubtitleLang: "en", AudioLang: "ja"}))
	check(t, a.SetWatched(ctx, eps[0].Episode.ID, true))
	p, err := a.OpenPlayer(ctx, app.PlayRequest{EpisodeID: eps[0].Episode.ID, AssetID: v.Asset.ID, NoNext: true})
	check(t, err)
	defer p.Close()
	if list := p.Playlist(); len(list) != 1 || list[0].Path != v.Path || list[0].Start != 0 {
		t.Fatal(list)
	}
	wait(t, p, 1, playback.UpdateTracks)
	wait(t, p, 1, playback.UpdateTracks)
	tracks, err := p.Tracks(ctx)
	check(t, err)
	if len(tracks) != 2 || !tracks[0].Selected || !tracks[1].Selected {
		t.Fatal(tracks)
	}
	if err := p.SelectTrack(ctx, playback.TrackSubtitle, "missing"); err == nil {
		t.Fatal("accepted missing track")
	}
	prefs, err := a.Prefs(ctx, v.Asset.ID)
	check(t, err)
	if prefs.SubtitleLang != "en" {
		t.Fatal(prefs)
	}
}

func TestRewatchResumes(t *testing.T) {
	a, m, eps := fixture(t)
	ctx := t.Context()
	id := eps[0].Episode.ID
	check(t, a.SetWatched(ctx, id, true))
	p, err := a.OpenPlayer(ctx, app.PlayRequest{EpisodeID: id})
	check(t, err)
	if wait(t, p, 1, playback.UpdateState).Snapshot.Item.Start != 0 {
		t.Fatal("a watched episode must start over")
	}
	check(t, p.SeekTo(ctx, 20*time.Second, playback.SeekExact))
	wait(t, p, 1, playback.UpdateSeeked)
	check(t, m.Emit(ctx, playback.Event{Generation: 1, Kind: playback.EventPosition, Position: 20 * time.Second}))
	wait(t, p, 1, playback.UpdatePosition)
	check(t, p.Close())
	view, err := a.EpisodeByID(ctx, id)
	check(t, err)
	if !view.Watch.Watched {
		t.Fatal("rewatching must not clear the watched state")
	}
	items, err := a.Continue(ctx, 1)
	check(t, err)
	if len(items) != 1 || items[0].Resume != 20*time.Second {
		t.Fatalf("%+v", items)
	}
	p, err = a.OpenPlayer(ctx, app.PlayRequest{Continue: true})
	check(t, err)
	defer p.Close()
	if got := wait(t, p, 1, playback.UpdateState).Snapshot.Item.Start; got != 20*time.Second {
		t.Fatalf("rewatch resumed at %v", got)
	}
}

func TestReplacedFile(t *testing.T) {
	a, _, eps := fixture(t)
	v := eps[3].Assets[0]
	check(t, os.WriteFile(v.Path, []byte("unrelated video"), 0600))
	p, err := a.OpenPlayer(t.Context(), app.PlayRequest{Path: v.Path})
	check(t, err)
	defer p.Close()
	if list := p.Playlist(); len(list) != 1 || list[0].Key != "" {
		t.Fatal("a new file inherited the identity of the old one", list)
	}
}

func TestSwitchKeepsLaterEpisodes(t *testing.T) {
	a, _, eps := fixture(t)
	ctx := t.Context()
	one, combined := eps[0].Assets[1].Asset.ID, eps[1].Assets[0].Asset.ID
	check(t, a.AssignAsset(ctx, combined, []domain.EpisodeID{eps[0].Episode.ID, eps[1].Episode.ID}))
	p, err := a.OpenPlayer(ctx, app.PlayRequest{EpisodeID: eps[0].Episode.ID, AssetID: combined})
	check(t, err)
	defer p.Close()
	wait(t, p, 1, playback.UpdateState)
	check(t, p.SwitchVersion(ctx, one))
	var keys []string
	for _, i := range p.Playlist() {
		keys = append(keys, i.Key)
	}
	if want := []string{fmt.Sprint(one), fmt.Sprint(combined)}; len(keys) < 2 || !slices.Equal(keys[:2], want) {
		t.Fatalf("playlist %v must continue with the second episode %v", keys, want)
	}
}

func TestUnavailableNext(t *testing.T) {
	a, _, eps := fixture(t)
	ctx := t.Context()
	// Only the combined file holds episodes 2 and 3; episode 4 is still there.
	check(t, a.SetWatched(ctx, eps[0].Episode.ID, true))
	check(t, a.AssignAsset(ctx, eps[1].Assets[0].Asset.ID, []domain.EpisodeID{eps[0].Episode.ID}))
	list, err := a.Episodes(ctx, eps[0].Episode.SeriesID)
	check(t, err)
	p, err := a.OpenPlayer(ctx, app.PlayRequest{SeriesID: eps[0].Episode.SeriesID})
	check(t, err)
	defer p.Close()
	var four string
	for _, e := range list {
		if e.Episode.Number != nil && *e.Episode.Number == 4 {
			four = fmt.Sprint(e.Assets[0].Asset.ID)
		}
	}
	if got := p.Playlist()[0].Key; four == "" || got != four {
		t.Fatalf("started %s, want the next playable episode %s", got, four)
	}
}
