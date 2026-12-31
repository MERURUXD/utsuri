//go:build mpv && !windows

package mpv

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
	"utsuri/internal/playback"
	"utsuri/internal/store/sqlite"
)

func TestSeasonPlayback(t *testing.T) {
	ctx := t.Context()
	first, ass := clip(t)
	dir := filepath.Dir(first)
	second := filepath.Join(dir, "second.mkv")
	video, err := os.ReadFile(first)
	must(t, err)
	must(t, os.WriteFile(second, video, 0600))
	sub, err := os.ReadFile(ass)
	must(t, err)
	nextSub := filepath.Join(dir, "second.cht.ass")
	must(t, os.WriteFile(nextSub, sub, 0600))
	db, err := sqlite.Open(ctx, ":memory:", sqlite.Options{Key: parser.MatchKey})
	must(t, err)
	defer db.Close()
	b := newEngine(t)
	a := app.New(app.Deps{Catalog: db, Store: db, Engine: func() (playback.Backend, error) { return b, nil }})
	root, err := a.AddRoot(ctx, dir)
	must(t, err)
	season := 1
	for i, path := range []string{first, second} {
		st, err := os.Stat(path)
		must(t, err)
		must(t, db.SaveFiles(ctx, root.ID, []library.File{{
			Source: domain.MediaSource{RelPath: st.Name(), Size: st.Size(), ModTime: st.ModTime()}, Hash: st.Name(),
			Parsed: parser.Result{Title: "Sky", Confidence: 1, Season: &season, Kind: domain.EpisodeRegular, Episodes: []float64{float64(i + 1)}},
		}}))
	}
	must(t, db.FinishScan(ctx, root.ID, true, nil))
	p, err := a.OpenPlayer(ctx, app.PlayRequest{Path: first, SubtitleLanguages: []string{"en"}})
	must(t, err)
	defer p.Close()
	loaded := func(g playback.Generation) {
		t.Helper()
		must(t, p.Pause(ctx))
		timeout := time.After(5 * time.Second)
		for {
			select {
			case u := <-p.Updates:
				if u.Snapshot.Generation == g && u.Snapshot.State == playback.StatePaused {
					return
				}
			case <-timeout:
				t.Fatal(p.Snapshot())
			}
		}
	}
	loaded(1)
	tracks, err := p.Tracks(ctx)
	must(t, err)
	must(t, p.SelectTrack(ctx, playback.TrackAudio, tracks[2].ID))
	must(t, p.AddSubtitle(ctx, ass, "", "zh-Hant", true))
	must(t, p.SetSubtitleDelay(ctx, -time.Second))
	must(t, p.Next(ctx))
	loaded(2)
	timeout := time.After(5 * time.Second)
	for {
		var ready bool
		must(t, b.with(ctx, func() error {
			ready = b.str("current-tracks/audio/lang") == "jpn" && b.str("current-tracks/sub/external-filename") == nextSub && b.number("sub-delay") == 0
			return nil
		}))
		if ready {
			break
		}
		select {
		case <-p.Updates:
		case <-timeout:
			tracks, err := p.Tracks(ctx)
			t.Fatal(tracks, err)
		}
	}
	// Selecting the restored track also checks that the application bound
	// the new opaque ID to this episode's path before saving it.
	tracks, err = p.Tracks(ctx)
	must(t, err)
	for _, tr := range tracks {
		if tr.Selected && tr.External && tr.Kind == playback.TrackSubtitle {
			must(t, p.SelectTrack(ctx, playback.TrackSubtitle, tr.ID))
		}
	}
	asset, err := db.AssetByPath(ctx, second)
	must(t, err)
	v, err := db.Prefs(ctx, asset.Asset.ID)
	must(t, err)
	if v.SubtitlePath != nextSub || v.SubtitleDelay != 0 {
		t.Fatal(v)
	}
	must(t, p.Close())
}
