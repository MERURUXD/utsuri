package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
)

func TestBilibiliDanmaku(t *testing.T) { synctest.Test(t, testBilibiliDanmaku) }

func testBilibiliDanmaku(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	var asked []string
	seasons := map[string]string{}
	down := false
	set := func(season int, first, count int, extra string) {
		rows := extra
		for i := range count {
			rows += fmt.Sprintf(`{"cid":%d,"title":"%d","section_type":0,"duration":1440000},`, season*100+first+i, first+i)
		}
		seasons[fmt.Sprint(season)] = fmt.Sprintf(`{"code":0,"result":{"season_id":%d,"title":"季%d","episodes":[%s]}}`, season, season, strings.TrimSuffix(rows, ","))
	}
	a.d.Bilibili = &danmaku.Bilibili{
		// Subject 1 is the first season of the show and 2 the second.
		Table: "10\t1\t星海\n20\t2\t星海 第二季\n30\t0\t月河\n",
		HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
			asked = append(asked, r.URL.RequestURI())
			if down {
				return `{"code":-500}`
			}
			if id := r.URL.Query().Get("media_id"); id != "" {
				return fmt.Sprintf(`{"code":0,"result":{"media":{"season_id":%s}}}`, strings.TrimSuffix(id, "0"))
			}
			if id := r.URL.Query().Get("season_id"); id != "" {
				if v, ok := seasons[id]; ok {
					return v
				}
				return `{"code":-404}`
			}
			return `<i><d p="1,1,25,1,1,0,a,1">` + strings.Trim(r.URL.Path, "/") + `</d></i>`
		})},
	}
	set(1, 1, 28, `{"cid":7,"title":"1","section_type":1,"duration":30000},`)
	set(2, 29, 10, "") // continues the numbers of the first

	root := t.TempDir()
	r, err := a.AddRoot(ctx, root)
	followOK(t, err)
	add := func(title string, number float64, length time.Duration, kind domain.EpisodeKind) string {
		t.Helper()
		name := fmt.Sprintf("%s %s %g.mkv", title, kind, number)
		path := filepath.Join(root, name)
		followOK(t, os.WriteFile(path, []byte(name), 0o600))
		st, err := os.Stat(path)
		followOK(t, err)
		probed := time.Now()
		followOK(t, a.Catalog.(library.Store).SaveFiles(ctx, r.ID, []library.File{{
			Source: domain.MediaSource{RelPath: name, Size: st.Size(), ModTime: st.ModTime()}, Hash: name,
			Info:   domain.MediaInfo{Duration: length, ProbedAt: &probed},
			Parsed: parser.Result{Title: title, Kind: kind, Episodes: []float64{number}, Confidence: 1},
		}}))
		return path
	}
	get := func(path string) Danmaku {
		t.Helper()
		v, err := a.Danmaku(ctx, path, DanmakuOptions{})
		followOK(t, err)
		return v
	}
	const usual = 24*time.Minute + 5*time.Second
	first := add("星海", 1, usual, domain.EpisodeRegular)
	later := add("星海", 30, usual, domain.EpisodeRegular)
	short := add("星海", 3, 12*time.Minute, domain.EpisodeRegular)
	extra := add("星海", 1, usual, domain.EpisodeOpening)

	// Before its subject is known the title is all there is: only a guess.
	if v := get(first); v.Source != DanmakuNone || len(v.Candidates) != 1 || v.Candidates[0].ID != 101 {
		t.Fatalf("%+v", v)
	}
	syncAll(t, a)
	if v := get(first); v.Source != DanmakuOnline || v.Link.EpisodeID != 101 || v.Link.Service != domain.Bilibili || v.Link.Origin != domain.OriginAuto || v.Comments[0].Text != "101.xml" {
		t.Fatalf("%+v", v)
	}
	// Episode 30 of the files is the second of season 2, which Bilibili counts on.
	if v := get(later); v.Link.EpisodeID != 230 {
		t.Fatalf("%+v", v)
	}
	// Another length is another cut.
	if v := get(short); v.Source != DanmakuNone || len(v.Candidates) != 1 || v.Candidates[0].ID != 103 {
		t.Fatalf("%+v", v)
	}
	n := len(asked)
	if v := get(extra); v.Source != DanmakuNone || v.Unlisted || len(asked) != n {
		t.Fatalf("%+v %q", v, asked[n:])
	}
	// Two episodes under one number cannot be told apart.
	set(1, 1, 28, `{"cid":7,"title":"2","section_type":0,"duration":1440000},`)
	twice := add("星海", 2, usual, domain.EpisodeRegular)
	if v := get(twice); v.Source != DanmakuNone || len(v.Candidates) != 2 {
		t.Fatalf("%+v", v)
	}

	// Not in the table, and in it but not to be had here.
	n = len(asked)
	unknown := add("无名", 1, usual, domain.EpisodeRegular)
	if v := get(unknown); !v.Unlisted || len(asked) != n {
		t.Fatalf("%+v %q", v, asked[n:])
	}
	river := add("月河", 1, usual, domain.EpisodeRegular)
	river2 := add("月河", 2, usual, domain.EpisodeRegular)
	if v := get(river); !v.Unlisted {
		t.Fatalf("%+v", v)
	}
	down = true
	if _, err := a.Danmaku(ctx, river, DanmakuOptions{}); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal("a failure is not an absence:", err)
	}
	down = false

	// A season chosen for one episode, by its address, serves the others.
	set(4, 1, 12, "")
	found, err := a.SearchDanmaku(ctx, "https://www.bilibili.com/bangumi/play/ss4", "1")
	followOK(t, err)
	if len(found) != 1 || found[0].ID != 401 {
		t.Fatal(found)
	}
	followOK(t, a.LinkDanmaku(ctx, river, found[0]))
	if v := get(river); v.Link.EpisodeID != 401 || v.Link.Origin != domain.OriginManual {
		t.Fatalf("%+v", v)
	}
	if v := get(river2); v.Link.EpisodeID != 402 || v.Link.Origin != domain.OriginAuto {
		t.Fatalf("%+v", v)
	}
	if found, err = a.SearchDanmaku(ctx, "星海", ""); err != nil || len(found) != 39 {
		t.Fatal(len(found), err)
	}

	// Without Bilibili its numbers mean nothing to dandanplay.
	var paths []string
	a.d.Bilibili = nil
	a.d.Danmaku = &danmaku.Client{Base: "https://api.example", HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
		paths = append(paths, r.URL.Path)
		return `{"isMatched":false,"matches":[]}`
	})}}
	if v := get(river); v.Source != DanmakuNone || len(paths) != 1 || paths[0] != "/api/v2/match" {
		t.Fatalf("%+v %q", v, paths)
	}
	if l, err := a.DanmakuLink(ctx, mustAsset(t, a, river)); err != nil || l.EpisodeID != 401 {
		t.Fatal("the choice was lost", l, err)
	}
}

func mustAsset(t *testing.T, a *App, path string) domain.AssetID {
	t.Helper()
	v, err := a.AssetByPath(t.Context(), path)
	followOK(t, err)
	return v.Asset.ID
}

func TestDanmakuServicesInTurn(t *testing.T) { synctest.Test(t, testDanmakuServicesInTurn) }

func testDanmakuServicesInTurn(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	exact, refuse := false, false
	a.d.Danmaku = &danmaku.Client{Base: "https://api.example", HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
		switch {
		case refuse:
			return `{"success":false,"errorCode":1}`
		case strings.HasPrefix(r.URL.Path, "/api/v2/comment/"):
			return `{"comments":[]}`
		}
		return fmt.Sprintf(`{"isMatched":%v,"matches":[{"episodeId":5,"animeTitle":"别的","episodeTitle":"第1话"}]}`, exact)
	})}}
	a.d.Bilibili = &danmaku.Bilibili{Table: "10\t0\t星海\n", HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
		if r.URL.Query().Has("media_id") {
			return `{"code":0,"result":{"media":{"season_id":1}}}`
		}
		return `{"code":0,"result":{"season_id":1,"title":"星海","episodes":[{"cid":101,"title":"1"}]}}`
	})}}
	id := addShow(t, a, "星海", [2]int{0, 1})
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	path := eps[0].Assets[0].Path
	followOK(t, os.MkdirAll(filepath.Dir(path), 0o700))
	followOK(t, os.WriteFile(path, []byte("0123456789"), 0o600))
	followOK(t, os.Chtimes(path, eps[0].Assets[0].Sources[0].ModTime, eps[0].Assets[0].Sources[0].ModTime))

	v, err := a.Danmaku(ctx, path, DanmakuOptions{})
	if err != nil || len(v.Candidates) != 2 || v.Candidates[0].Service != domain.Dandanplay || v.Candidates[1].Service != domain.Bilibili {
		t.Fatalf("%+v %v", v, err)
	}
	refuse = true
	if v, err = a.Danmaku(ctx, path, DanmakuOptions{}); err != nil || len(v.Candidates) != 1 {
		t.Fatalf("one service failing hid the other: %+v %v", v, err)
	}
	refuse, exact = false, true
	if v, err = a.Danmaku(ctx, path, DanmakuOptions{}); err != nil || v.Link.Service != domain.Dandanplay || v.Link.EpisodeID != 5 {
		t.Fatalf("%+v %v", v, err)
	}
}
