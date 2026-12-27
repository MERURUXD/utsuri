package app_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
)

func TestDanmaku(t *testing.T) {
	ctx := t.Context()
	exact := false
	matches := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := strings.CutPrefix(r.URL.Path, "/api/v2/comment/"); ok {
			w.Write([]byte(`{"comments":[{"p":"5,1,1,u","m":"online ` + id + `"}]}`))
			return
		}
		matches++
		if exact {
			w.Write([]byte(`{"isMatched":true,"matches":[{"episodeId":1,"animeTitle":"A","episodeTitle":"1","shift":2}]}`))
		} else {
			w.Write([]byte(`{"isMatched":false,"matches":[{"episodeId":1},{"episodeId":2}]}`))
		}
	}))
	defer api.Close()
	offline, _, eps := fixture(t)
	path := eps[0].Assets[0].Path
	a := app.New(app.Deps{Catalog: offline.Catalog, Danmaku: &danmaku.Client{Base: api.URL}})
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
