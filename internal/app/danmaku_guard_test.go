package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
)

// Both parts start at 1 on Bangumi. Dandanplay can list them together
// (1, 2, 3), stop at 2, or give the second part its own work.
func splitDanmaku(t *testing.T, third bool, firstWork, secondWork int64) (*danmakuFixture, domain.AssetView) {
	t.Helper()
	ctx := t.Context()
	a, _ := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{1, 2}, [2]int{1, 3})
	_, err := a.SaveMetadata(ctx, domain.Metadata{
		SeriesID: id, Origin: domain.OriginManual, Season: 1,
		Subject: domain.Subject{ID: 1, AirDate: "2024-01-01", Episodes: 2},
		Episodes: []domain.SubjectEpisode{
			{ID: 11, Kind: domain.EpisodeRegular, Number: 1, Sort: 1},
			{ID: 12, Kind: domain.EpisodeRegular, Number: 2, Sort: 2},
		},
		More: []domain.SeasonSubject{{
			Origin: domain.OriginManual, Season: 1, Subject: domain.Subject{ID: 2, AirDate: "2024-04-01", Episodes: 1},
			Episodes: []domain.SubjectEpisode{{ID: 21, Kind: domain.EpisodeRegular, Number: 1, Sort: 3}},
		}},
	}, "", nil)
	followOK(t, err)
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	var assets []domain.AssetView
	for _, ep := range eps {
		v := ep.Assets[0]
		followOK(t, os.MkdirAll(filepath.Dir(v.Path), 0700))
		followOK(t, os.WriteFile(v.Path, []byte("0123456789"), 0600))
		at := v.Sources[0].ModTime
		followOK(t, os.Chtimes(v.Path, at, at))
		assets = append(assets, v)
	}
	f := &danmakuFixture{App: a, path: assets[2].Path, id: assets[2].Asset.ID}
	a.d.Danmaku = &danmaku.Client{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
		f.calls = append(f.calls, r.URL.Path)
		switch r.URL.Path {
		case "/api/v2/bangumi/42", "/api/v2/bangumi/bgmtv/1", "/api/v2/bangumi/bgmtv/2":
			more := ""
			if third {
				more = `,{"episodeId":103,"episodeNumber":3}`
			}
			return `{"bangumi":{"animeId":42,"episodes":[{"episodeId":101,"episodeNumber":"01"},{"episodeId":102,"episodeNumber":2}` + more + `]}}`
		case "/api/v2/bangumi/74":
			return starChoice
		case "/api/v2/match":
			return `{"matches":[]}`
		case "/api/v2/comment/101", "/api/v2/comment/102", "/api/v2/comment/103", "/api/v2/comment/74":
			return dandanComments
		}
		t.Errorf("unexpected request %s", r.URL)
		return ""
	})}}
	for i, work := range []int64{firstWork, secondWork} {
		if work != 0 {
			followOK(t, a.SetDanmakuSeason(ctx, domain.DanmakuSeason{Subject: i + 1}, work))
		}
	}
	return f, assets[0]
}

func TestDanmakuSharedWork(t *testing.T) {
	for _, tc := range []struct {
		name                string
		first, second, want int64
		playFirst, third    bool
	}{
		{"automatic", 0, 0, 0, true, false},
		{"bound", 42, 42, 0, false, false},
		{"unknown first part", 0, 0, 0, false, false},
		{"separate", 42, 74, 74, false, false},
		{"continuing", 0, 0, 103, true, true},
		{"mixed", 42, 0, 103, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f, first := splitDanmaku(t, tc.third, tc.first, tc.second)
			if tc.playFirst {
				v, err := f.Danmaku(ctx, first.Path, DanmakuOptions{})
				followOK(t, err)
				saved, err := f.DanmakuLink(ctx, first.Asset.ID)
				followOK(t, err)
				if v.Link.EpisodeID != 101 || v.Link.WorkID != 42 || saved != v.Link {
					t.Errorf("first part: %+v", v.Link)
				}
			}
			f.calls = nil
			v, err := New(f.d).Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			saved := f.linked(t)
			if saved != v.Link || v.Link.EpisodeID != tc.want || slices.Contains(f.calls, "/api/v2/comment/101") || slices.Contains(f.calls, "/api/v2/bangumi/bgmtv/1") {
				t.Fatalf("second part: %+v, saved %+v, calls %v", v, saved, f.calls)
			}
			if tc.want == 0 && (len(v.Candidates) != 1 || v.Candidates[0].ID != 101 || v.Candidates[0].Work != 42) {
				t.Fatal("lost ambiguous reading", v)
			}
		})
	}
}

func TestDanmakuRefreshInvalidatesAutomaticLinks(t *testing.T) {
	for _, tc := range []struct {
		name       string
		show       string
		episode    int64
		candidates int
	}{
		{"detail", starChoice, 74, 0},
		{"same work, new feed", `{"bangumi":{"animeId":42,"episodes":[{"episodeId":74,"episodeNumber":1}]}}`, 74, 0},
		{"player", `{"bangumi":{"animeId":42,"episodes":[{"episodeId":10000000001,"episodeNumber":1},{"episodeId":74,"episodeNumber":"01"}]}}`, 0, 2},
		{"removed", `{"bangumi":null}`, 0, 0},
		{"HTTP 404", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f := seasonDanmakuFixture(t)
			f.d.Bilibili = nil
			_, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			f.d.Danmaku.HTTP = &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
				switch r.URL.Path {
				case "/api/v2/bangumi/bgmtv/1":
					if tc.show == "" {
						return 404, ""
					}
					return 200, tc.show
				case "/api/v2/match":
					return 200, `{"matches":[]}`
				case "/api/v2/comment/74":
					return 200, dandanComments
				}
				t.Fatalf("unexpected request %s", r.URL)
				return 404, ""
			})}
			if tc.candidates > 0 {
				got, err := f.Danmaku(ctx, f.path, DanmakuOptions{Refresh: true})
				if err != nil || len(got.Candidates) != tc.candidates {
					t.Fatal(got, err)
				}
			} else {
				choice, err := f.DanmakuSeason(ctx, 1)
				followOK(t, err)
				_, err = f.ResolveDanmakuSeason(ctx, choice, true)
				if (err != nil && domain.CodeOf(err) != domain.CodeNotFound) || (err == nil) != (tc.episode != 0) {
					t.Fatal(err)
				}
			}
			if saved := f.linked(t); saved.EpisodeID != 0 {
				t.Errorf("stale feed after refresh: %+v", saved)
			}
			got, err := New(f.d).Danmaku(ctx, f.path, DanmakuOptions{})
			if err != nil || got.Link.EpisodeID != tc.episode || len(got.Candidates) != tc.candidates {
				t.Fatal(got, err)
			}
		})
	}
}

type editingDanmakuCatalog struct {
	Catalog
	edit func()
}

func (c editingDanmakuCatalog) SaveAutoDanmakuLink(ctx context.Context, link, previous domain.DanmakuLink) (bool, error) {
	c.edit()
	return c.Catalog.SaveAutoDanmakuLink(ctx, link, previous)
}

func TestDanmakuOtherPartReboundAtWrite(t *testing.T) {
	ctx := t.Context()
	f, _ := splitDanmaku(t, false, 74, 42)
	worker := New(f.d)
	worker.Catalog = editingDanmakuCatalog{f.Catalog, func() {
		first, err := f.DanmakuSeason(ctx, 1)
		followOK(t, err)
		followOK(t, f.SetDanmakuSeason(ctx, first, 42))
	}}
	got, err := worker.Danmaku(ctx, f.path, DanmakuOptions{})
	saved := f.linked(t)
	if !errors.Is(err, context.Canceled) || got.Source != DanmakuNone || saved.EpisodeID != 0 {
		t.Fatal("late match", got, err, saved)
	}
}

func TestDanmakuRefreshAtWrite(t *testing.T) {
	ctx := t.Context()
	f := seasonDanmakuFixture(t)
	worker := New(f.d)
	worker.Catalog = editingDanmakuCatalog{f.Catalog, func() {
		choice, err := f.DanmakuSeason(ctx, 1)
		followOK(t, err)
		f.d.Danmaku.HTTP = &http.Client{Transport: roundTrip(func(*http.Request) string { return starChoice })}
		_, err = f.ResolveDanmakuSeason(ctx, choice, true)
		followOK(t, err)
	}}
	got, err := worker.Danmaku(ctx, f.path, DanmakuOptions{})
	if !errors.Is(err, context.Canceled) || got.Source != DanmakuNone || f.linked(t).EpisodeID != 0 {
		t.Fatal("stale first insert", got, err, f.linked(t))
	}
}

func TestDanmakuRefreshKeepsWorkingFeedOnOutage(t *testing.T) {
	for _, stage := range []string{"detail", "mapping", "comments"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			f := seasonDanmakuFixture(t)
			old, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			f.d.Danmaku.HTTP = &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
				if stage == "comments" && r.URL.Path == "/api/v2/bangumi/bgmtv/1" {
					return 200, starSubject
				}
				return 503, ""
			})}
			if stage == "detail" {
				choice, err := f.DanmakuSeason(ctx, 1)
				followOK(t, err)
				if _, err = f.ResolveDanmakuSeason(ctx, choice, true); err == nil {
					t.Fatal("no refresh error")
				}
			} else {
				got, err := f.Danmaku(ctx, f.path, DanmakuOptions{Refresh: true})
				if err != nil || got.Link.Service != domain.Bilibili {
					t.Fatal("no temporary fallback", got, err)
				}
			}
			if saved := f.linked(t); saved != old.Link {
				t.Fatal("lost good link", saved)
			}
			again, err := New(f.d).Danmaku(ctx, f.path, DanmakuOptions{})
			if err != nil || again.Link != old.Link {
				t.Fatal("could not reuse last good response", again, err)
			}
		})
	}
}

func TestDanmakuEditDuringRefresh(t *testing.T) {
	for _, edit := range []string{"unlink", "manual", "binding"} {
		t.Run(edit, func(t *testing.T) {
			ctx := t.Context()
			f := seasonDanmakuFixture(t)
			_, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			var want domain.DanmakuLink
			f.onRequest = func(path string) {
				if path != "/api/v2/bangumi/bgmtv/1" {
					return
				}
				switch edit {
				case "unlink":
					followOK(t, f.UnlinkDanmaku(ctx, f.path))
				case "manual":
					want = f.save(t, domain.Dandanplay, domain.OriginManual)
				case "binding":
					followOK(t, f.SetDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 1}, 74))
				}
			}
			got, err := f.Danmaku(ctx, f.path, DanmakuOptions{Refresh: true})
			if !errors.Is(err, context.Canceled) || got.Source != DanmakuNone || f.linked(t) != want {
				t.Fatal("accepted superseded refresh", got, err, f.linked(t))
			}
		})
	}
}

// The same feed can be labelled differently by the two subject endpoints.
func TestDanmakuConflictingFeedAcrossSubjects(t *testing.T) {
	for _, stage := range []string{"already claimed", "claimed at write", "corrected subject"} {
		t.Run(stage, func(t *testing.T) {
			late := stage == "claimed at write"
			ctx := t.Context()
			f, first := splitDanmaku(t, true, 42, 0)
			owner := first.Asset.ID
			if stage == "corrected subject" {
				owner = f.id // the same asset used to be placed in part one
			}
			local, err := f.episodesOfAsset(ctx, owner)
			followOK(t, err)
			claim := func() {
				followOK(t, f.SaveDanmakuLink(ctx, domain.DanmakuLink{
					AssetID: owner, LocalEpisode: local[0].ID, Service: domain.Dandanplay, WorkID: 42, EpisodeID: 103,
					Origin: domain.OriginAuto, Subject: 1, SubjectEpisode: 11, SeasonRevision: 1,
				}))
			}
			worker := New(f.d)
			if late {
				worker.Catalog = editingDanmakuCatalog{f.Catalog, claim}
			} else {
				claim()
			}
			v, err := worker.Danmaku(ctx, f.path, DanmakuOptions{})
			if stage == "corrected subject" {
				if err != nil || v.Link.EpisodeID != 103 || v.Link.Subject != 2 || f.linked(t) != v.Link {
					t.Fatal("blocked by the file's own prior placement", v, err)
				}
				return
			}
			if late != errors.Is(err, context.Canceled) || v.Source != DanmakuNone || !late && len(v.Candidates) == 0 {
				t.Fatal("same feed used twice", v, err)
			}
			if saved := f.linked(t); saved.EpisodeID != 0 {
				t.Fatal(saved)
			}
		})
	}
}

func TestDanmakuRefreshOvertakesOlderLookup(t *testing.T) {
	for _, latest := range []string{starSubject, starChoice} {
		ctx := t.Context()
		f := seasonDanmakuFixture(t)
		old, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
		followOK(t, err)
		choice, err := f.DanmakuSeason(ctx, 1)
		followOK(t, err)
		started := false
		f.d.Danmaku.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) string {
			switch r.URL.Path {
			case "/api/v2/bangumi/bgmtv/1":
				if started {
					return latest
				}
				started = true
				_, err := f.ResolveDanmakuSeason(ctx, choice, true)
				followOK(t, err)
				if latest == starSubject {
					return starChoice
				}
				return starSubject
			default:
				return dandanComments
			}
		})}
		v, err := f.Danmaku(ctx, f.path, DanmakuOptions{Refresh: true})
		if !errors.Is(err, context.Canceled) || v.Source != DanmakuNone {
			t.Error("accepted late response", v, err)
		}
		if got := f.linked(t); latest == starSubject && got != old.Link || latest == starChoice && got.EpisodeID != 0 {
			t.Error("late response replaced newer mapping", got)
		}
	}
}

func TestDanmakuSecondPartRechecksSharedWork(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after int64
		third         bool
	}{
		{"now shared", 74, 42, false},
		{"no longer shared", 42, 74, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f, _ := splitDanmaku(t, tc.third, tc.before, 42)
			old, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			if err != nil || old.Link.EpisodeID == 0 {
				t.Fatal("no initial hit", old, err)
			}
			first, err := f.DanmakuSeason(ctx, 1)
			followOK(t, err)
			followOK(t, f.SetDanmakuSeason(ctx, first, tc.after))
			got, err := New(f.d).Danmaku(ctx, f.path, DanmakuOptions{})
			if err != nil || got.Source != DanmakuNone || len(got.Candidates) == 0 {
				t.Fatal("kept old numbering", got, err)
			}
		})
	}
}

func TestDanmakuRefreshOfSharedWork(t *testing.T) {
	ctx := t.Context()
	f, _ := splitDanmaku(t, true, 42, 42)
	old, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	if err != nil || old.Link.EpisodeID != 103 {
		t.Fatal(old, err)
	}
	first, err := f.DanmakuSeason(ctx, 1)
	followOK(t, err)
	f.d.Danmaku.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) string {
		if r.URL.Path != "/api/v2/bangumi/42" {
			t.Errorf("reused obsolete feed %s", r.URL.Path)
		}
		return `{"bangumi":{"animeId":42,"episodes":[{"episodeId":103,"episodeNumber":3},{"episodeId":203,"episodeNumber":"03"}]}}`
	})}
	_, err = f.ResolveDanmakuSeason(ctx, first, true)
	followOK(t, err)
	got, err := New(f.d).Danmaku(ctx, f.path, DanmakuOptions{})
	if err != nil || got.Source != DanmakuNone || len(got.Candidates) != 2 {
		t.Fatal(got, err)
	}
}

func TestDanmakuRefreshWhenOnlyFileMatched(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
	}{
		{"unavailable", "bad"},
		{"ambiguous", `{"matches":[{"episodeId":5},{"episodeId":6}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f := newDanmakuFixture(t)
			f.d.Bilibili = nil
			old, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			f.match = tc.reply
			v, err := f.Danmaku(ctx, f.path, DanmakuOptions{Refresh: true})
			if tc.name == "unavailable" {
				if err == nil || f.linked(t) != old.Link {
					t.Fatal("lost prior file match", v, err, f.linked(t))
				}
			} else if err != nil || len(v.Candidates) != 2 || f.linked(t).EpisodeID != 0 {
				t.Fatal("reused obsolete file match", v, err, f.linked(t))
			}
		})
	}
}
