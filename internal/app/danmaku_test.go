package app_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResponse(code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code,
		Status:     http.StatusText(code),
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestDanmaku(t *testing.T) {
	ctx := t.Context()
	exact := false
	matches := 0
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if id, ok := strings.CutPrefix(r.URL.Path, "/api/v2/comment/"); ok {
			return jsonResponse(http.StatusOK, `{"comments":[{"p":"5,1,1,u","m":"online `+id+`"}]}`), nil
		}
		matches++
		if exact {
			return jsonResponse(http.StatusOK, `{"isMatched":true,"matches":[{"episodeId":1,"animeTitle":"A","episodeTitle":"1","shift":2}]}`), nil
		}
		return jsonResponse(http.StatusOK, `{"isMatched":false,"matches":[{"episodeId":1},{"episodeId":2}]}`), nil
	})
	offline, _, eps := fixture(t)
	path := eps[0].Assets[0].Path
	a := app.New(app.Deps{
		Catalog: offline.Catalog,
		Danmaku: &danmaku.Client{Base: "https://api.example", HTTP: &http.Client{Transport: rt}},
	})
	if offline.DanmakuAvailable() || !a.DanmakuAvailable() {
		t.Fatalf("DanmakuAvailable: offline=%v online=%v", offline.DanmakuAvailable(), a.DanmakuAvailable())
	}
	get := func(a *app.App, path string) app.Danmaku {
		t.Helper()
		v, err := a.Danmaku(ctx, path, app.DanmakuOptions{})
		check(t, err)
		return v
	}

	if v := get(offline, path); v.Source != app.DanmakuNone || matches != 0 {
		t.Fatal(v)
	}
	if v := get(a, path); v.Source != app.DanmakuNone || len(v.Candidates) != 2 {
		t.Fatal("guessed", v)
	}
	exact = true
	if v := get(a, path); v.Source != app.DanmakuOnline || v.Comments[0].Time != 7*time.Second || v.Link.Origin != domain.OriginAuto {
		t.Fatal(v)
	}
	matches = 0
	if get(a, path); matches != 0 {
		t.Fatal("matched a linked file again")
	}
	side := strings.TrimSuffix(path, filepath.Ext(path)) + ".xml"
	check(t, os.WriteFile(side, []byte(`<i><d p="1,1,25,1,1,0,a,1">local</d></i>`), 0600))
	if v := get(a, path); v.Source != app.DanmakuFile || v.Path != side || v.Comments[0].Text != "local" {
		t.Fatal(v)
	}
	check(t, a.LinkDanmaku(ctx, path, danmaku.Episode{ID: 2, Shift: -time.Second}))
	if v := get(a, path); v.Source != app.DanmakuOnline || v.Comments[0].Text != "online 2" || v.Comments[0].Time != 4*time.Second {
		t.Fatal(v)
	}
	// Offline option makes no request and lets the sidecar show even with a manual link.
	noNet := app.New(app.Deps{
		Catalog: offline.Catalog,
		Danmaku: &danmaku.Client{Base: "https://api.example", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			t.Fatalf("unexpected network call while offline: %s", r.URL)
			return nil, nil
		})}},
	})
	v, err := noNet.Danmaku(ctx, path, app.DanmakuOptions{Offline: true})
	check(t, err)
	if v.Source != app.DanmakuFile || v.Path != side || len(v.Comments) != 1 || v.Comments[0].Text != "local" {
		t.Fatalf("offline hid sidecar: %+v", v)
	}
	// A manual choice outlives automatic ones.
	check(t, a.SaveDanmakuLink(ctx, domain.DanmakuLink{AssetID: eps[0].Assets[0].Asset.ID, EpisodeID: 9, Origin: domain.OriginAuto}))
	if v := get(a, path); v.Link.EpisodeID != 2 {
		t.Fatal(v.Link)
	}
	check(t, a.UnlinkDanmaku(ctx, path))
	check(t, os.WriteFile(side, []byte(`<movie/>`), 0600))
	if v := get(a, path); v.Link.EpisodeID != 1 {
		t.Fatal(v)
	}
	// Offline without valid sidecar returns none and makes no request.
	v, err = noNet.Danmaku(ctx, path, app.DanmakuOptions{Offline: true})
	check(t, err)
	if v.Source != app.DanmakuNone {
		t.Fatalf("offline returned online data: %+v", v)
	}

	loose := filepath.Join(t.TempDir(), "loose.mkv")
	check(t, os.WriteFile(loose, []byte("x"), 0600))
	if v := get(a, loose); v.Source != app.DanmakuOnline {
		t.Fatal(v)
	}
	if err := a.LinkDanmaku(ctx, loose, danmaku.Episode{ID: 1}); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	if _, err := offline.SearchDanmaku(ctx, "title", ""); domain.CodeOf(err) != domain.CodeUnsupported {
		t.Fatal(err)
	}
}

func TestDanmakuFollowsManualChoice(t *testing.T) {
	ctx := t.Context()
	base, _, eps := fixture(t)
	// eps: [0]=ep1 (one.mkv, alternative.mkv), [1]=ep2 (pair.mkv), [2]=ep3 (pair.mkv), [3]=ep4 (four.mkv), [4]=ncop (opening.mkv)
	ep1Path := eps[0].Assets[0].Path
	ep4Path := eps[3].Assets[0].Path
	ep4Asset := eps[3].Assets[0].Asset.ID
	pairPath := eps[1].Assets[0].Path
	opPath := eps[4].Assets[0].Path

	var searches int
	searchBody := `{"animes":[
		{"animeTitle":"星海 2024 第二季","episodes":[{"episodeId":9004,"episodeTitle":"第4话 季2"}]},
		{"animeTitle":"星海 2024","episodes":[{"episodeId":5001,"episodeTitle":"第1话"},{"episodeId":5004,"episodeTitle":"第4话 星空"},{"episodeId":5099,"episodeTitle":"SP 4"}]}
	]}`
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Path == "/api/v2/match":
			return jsonResponse(http.StatusOK, `{"isMatched":false,"matches":[{"episodeId":111,"animeTitle":"别的","episodeTitle":"第1话"}]}`), nil
		case r.URL.Path == "/api/v2/search/episodes":
			searches++
			if got := r.URL.Query().Get("anime"); got != "星海 2024" {
				t.Errorf("searched anime=%q, want exact linked title", got)
			}
			return jsonResponse(http.StatusOK, searchBody), nil
		case strings.HasPrefix(r.URL.Path, "/api/v2/comment/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v2/comment/")
			return jsonResponse(http.StatusOK, `{"comments":[{"p":"1,1,255,u","m":"c`+id+`"}]}`), nil
		}
		return jsonResponse(http.StatusNotFound, ""), nil
	})
	client := &danmaku.Client{Base: "https://api.example", HTTP: &http.Client{Transport: rt}}
	a := app.New(app.Deps{Catalog: base.Catalog, Danmaku: client})

	// Linking ep 1 manually must NOT fetch or link ep 4 in bulk.
	check(t, a.LinkDanmaku(ctx, ep1Path, danmaku.Episode{ID: 5001, Anime: "星海 2024", Title: "第1话"}))
	if searches != 0 {
		t.Fatalf("LinkDanmaku made %d search calls", searches)
	}
	if l, err := a.DanmakuLink(ctx, ep4Asset); err != nil || l.EpisodeID != 0 {
		t.Fatalf("ep 4 linked in bulk: %+v, %v", l, err)
	}

	// Simulate app restart with a fresh App instance over the same catalog.
	a2 := app.New(app.Deps{Catalog: base.Catalog, Danmaku: client})

	// Opening ep 4 when match is unsure follows the exact work title and ep number 4.
	got, err := a2.Danmaku(ctx, ep4Path, app.DanmakuOptions{})
	check(t, err)
	if got.Source != app.DanmakuOnline || got.Link.EpisodeID != 5004 || got.Link.Origin != domain.OriginAuto {
		t.Fatalf("ep 4 did not follow: %+v", got)
	}
	if len(got.Comments) != 1 || got.Comments[0].Text != "c5004" {
		t.Fatalf("unexpected comments: %+v", got.Comments)
	}
	if searches != 1 {
		t.Fatalf("expected 1 search, got %d", searches)
	}

	// Combined multi-episode file and extra opening do not guess a single regular episode.
	pair, err := a2.Danmaku(ctx, pairPath, app.DanmakuOptions{})
	check(t, err)
	if pair.Source != app.DanmakuNone || len(pair.Candidates) != 1 {
		t.Fatalf("multi-episode file should not auto-follow: %+v", pair)
	}
	op, err := a2.Danmaku(ctx, opPath, app.DanmakuOptions{})
	check(t, err)
	if op.Source != app.DanmakuNone || len(op.Candidates) != 1 {
		t.Fatalf("extra should not auto-follow: %+v", op)
	}

	// Ambiguous: two episodes in the exact work have number 4 -> do not link.
	check(t, a2.UnlinkDanmaku(ctx, ep4Path))
	searchBody = `{"animes":[{"animeTitle":"星海 2024","episodes":[{"episodeId":5004,"episodeTitle":"第4话 TV"},{"episodeId":5104,"episodeTitle":"第4话 BD"}]}]}`
	got, err = a2.Danmaku(ctx, ep4Path, app.DanmakuOptions{})
	check(t, err)
	if got.Source != app.DanmakuNone || len(got.Candidates) != 1 {
		t.Fatalf("ambiguous episode number should not auto-link: %+v", got)
	}

	// Different title only (no exact title match) -> do not link.
	searchBody = `{"animes":[{"animeTitle":"星海 2024 第二季","episodes":[{"episodeId":9004,"episodeTitle":"第4话"}]}]}`
	got, err = a2.Danmaku(ctx, ep4Path, app.DanmakuOptions{})
	check(t, err)
	if got.Source != app.DanmakuNone || len(got.Candidates) != 1 {
		t.Fatalf("inexact anime title should not auto-link: %+v", got)
	}

	// Unlinking ep 1 stops following for ep 4 even when exact match would exist.
	check(t, a2.UnlinkDanmaku(ctx, ep1Path))
	searchBody = `{"animes":[{"animeTitle":"星海 2024","episodes":[{"episodeId":5004,"episodeTitle":"第4话"}]}]}`
	before := searches
	got, err = a2.Danmaku(ctx, ep4Path, app.DanmakuOptions{})
	check(t, err)
	if got.Source != app.DanmakuNone || searches != before {
		t.Fatalf("followed after manual link removed: %+v, searches %d->%d", got, before, searches)
	}
}
