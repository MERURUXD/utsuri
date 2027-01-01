package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

const (
	starSubject = `{"success":true,"bangumi":{"animeId":42,"animeTitle":"星海","episodes":[{"episodeNumber":"SP1","episodeId":12},{"episodeNumber":"01","episodeId":10000000001,"episodeTitle":"第一话","seasonId":1}]}}`
	starChoice  = `{"success":true,"bangumi":{"animeId":74,"animeTitle":"繁星","episodes":[{"episodeNumber":"1","episodeId":74,"episodeTitle":"启航","seasonId":1}]}}`
)

func TestDanmakuUsesSubjectBeforeFile(t *testing.T) {
	f := newDanmakuFixture(t)
	f.d.Danmaku.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) string {
		f.calls = append(f.calls, r.URL.Path)
		if r.Method != http.MethodGet || r.Body != nil || r.URL.RawQuery != "" && !r.URL.Query().Has("withRelated") {
			t.Errorf("unexpected file disclosure: %s %s", r.Method, r.URL)
		}
		switch r.URL.Path {
		case "/api/v2/bangumi/bgmtv/1":
			return starSubject
		case "/api/v2/comment/10000000001":
			return dandanComments
		}
		t.Errorf("unexpected request: %s", r.URL)
		return ""
	})}
	v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
	followOK(t, err)
	if v.Link.EpisodeID != 10000000001 || v.Link.Origin != domain.OriginAuto || v.Link != f.linked(t) || len(v.Comments) != 1 || !slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/api/v2/comment/10000000001"}) {
		t.Fatalf("unexpected result: %+v, calls %v", v, f.calls)
	}
}

func seasonDanmakuFixture(t *testing.T) *danmakuFixture {
	t.Helper()
	f := newDanmakuFixture(t)
	f.d.Danmaku.Dir = filepath.Join(t.TempDir(), "responses")
	f.d.Danmaku.HTTP = &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
		path := r.URL.Path
		f.calls = append(f.calls, path)
		if f.onRequest != nil {
			f.onRequest(path)
		}
		switch path {
		case "/api/v2/bangumi/bgmtv/1":
			return 200, starSubject
		case "/api/v2/bangumi/74":
			return 200, starChoice
		case "/api/v2/bangumi/75":
			return 200, `{"bangumi":{"animeId":75,"episodes":[{"episodeId":999,"episodeNumber":"SP1"}]}}`
		case "/api/v2/bangumi/76":
			return 404, ""
		case "/api/v2/comment/74", "/api/v2/comment/10000000001":
			return 200, dandanComments
		case "/api/v2/search/episodes":
			if r.URL.Query().Get("anime") != "银河" {
				t.Errorf("unexpected query: %s", r.URL)
			}
			return 200, `{"animes":[{"animeId":74,"animeTitle":"繁星","episodes":[{"episodeId":74},{"episodeId":74},{"episodeId":77}]},{"animeId":75,"animeTitle":"旧版","episodes":[{"episodeId":88}]},{"animeTitle":"缺少编号","episodes":[{"episodeId":89}]}]}`
		}
		t.Errorf("unexpected request %s", r.URL)
		return 404, ""
	})}
	return f
}

func TestDanmakuSeasonChoiceOverridesAutomaticLinks(t *testing.T) {
	for _, service := range []domain.DanmakuService{domain.Dandanplay, domain.Bilibili} {
		t.Run(string(service), func(t *testing.T) {
			ctx := t.Context()
			f := seasonDanmakuFixture(t)
			f.save(t, service, domain.OriginAuto) // pre-migration, no subject
			choice, err := f.DanmakuSeason(ctx, 1)
			followOK(t, err)
			followOK(t, f.SetDanmakuSeason(ctx, choice, 74))
			if !slices.Equal(f.calls, []string{"/api/v2/bangumi/74"}) {
				t.Fatal("fetched comments eagerly", f.calls)
			}
			f.calls = nil
			after := New(f.d)
			v, err := after.Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			if v.Link != f.linked(t) || v.Link.EpisodeID != 74 || v.Link.SeasonRevision != 1 || v.Link.Subject != 1 || v.Link.SubjectEpisode != 11 || v.Link.Origin != domain.OriginAuto ||
				!slices.Equal(f.calls, []string{"/api/v2/comment/74"}) {
				t.Fatalf("%+v %v", v, f.calls)
			}
			if err := after.SetDanmakuSeason(ctx, choice, 0); domain.CodeOf(err) != domain.CodeConflict {
				t.Fatal("stale reset", err)
			}
			linked, err := after.DanmakuSeason(ctx, 1)
			followOK(t, err)
			if linked.WorkID != 74 || linked.Title != "繁星" {
				t.Fatal(linked)
			}
			followOK(t, after.SetDanmakuSeason(ctx, linked, 0))
			if f.linked(t).EpisodeID != 0 {
				t.Fatal("reset kept the corrected automatic link")
			}
			f.calls = nil
			v, err = after.Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			if v.Link != f.linked(t) || v.Link.EpisodeID != 10000000001 || v.Link.SeasonRevision != 2 || !slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/api/v2/comment/10000000001"}) {
				t.Fatal(v.Link, f.calls)
			}
		})
	}
}

func TestDanmakuSeasonPreservesSidecarAndManual(t *testing.T) {
	f := seasonDanmakuFixture(t)
	ctx := t.Context()
	manual := f.save(t, domain.Bilibili, domain.OriginManual)
	followOK(t, f.SetDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 1}, 74))
	side := strings.TrimSuffix(f.path, filepath.Ext(f.path)) + ".xml"
	followOK(t, os.WriteFile(side, []byte(biliComments), 0600))
	f.calls = nil
	v, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	followOK(t, err)
	if v.Link != manual || f.linked(t) != manual || !slices.Equal(f.calls, []string{"/101.xml"}) {
		t.Fatal(v.Link, f.calls)
	}
	f.calls = nil
	v, err = f.Danmaku(ctx, f.path, DanmakuOptions{Offline: true})
	followOK(t, err)
	if v.Source != DanmakuFile || len(f.calls) != 0 {
		t.Fatal(v, f.calls)
	}
	followOK(t, f.UnlinkDanmaku(ctx, f.path))
	v, err = f.Danmaku(ctx, f.path, DanmakuOptions{})
	followOK(t, err)
	if v.Source != DanmakuFile || len(f.calls) != 0 {
		t.Fatal(v, f.calls)
	}
}

func TestDanmakuSeasonSearchAndValidation(t *testing.T) {
	f := seasonDanmakuFixture(t)
	ctx := t.Context()
	works, err := f.SearchDanmakuWorks(ctx, " 银河 ")
	followOK(t, err)
	if !slices.Equal(works, []DanmakuWork{{74, "繁星", 2}, {75, "旧版", 1}}) {
		t.Fatal(works)
	}
	works, err = f.SearchDanmakuWorks(ctx, "#74")
	followOK(t, err)
	if !slices.Equal(works, []DanmakuWork{{74, "繁星", 1}}) {
		t.Fatal(works)
	}
	followOK(t, f.SetDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 1}, 74))
	old, err := f.DanmakuSeason(ctx, 1)
	followOK(t, err)
	for _, id := range []int64{75, 76, -1} {
		if err := f.SetDanmakuSeason(ctx, old, id); err == nil {
			t.Fatal("accepted invalid work", id)
		}
		if got, err := f.DanmakuSeason(ctx, 1); err != nil || got != old {
			t.Fatal("lost prior choice", got, err)
		}
	}
	f.d.Danmaku = nil
	if _, err := f.SearchDanmakuWorks(ctx, "银河"); domain.CodeOf(err) != domain.CodeUnsupported {
		t.Fatal(err)
	}
	followOK(t, f.SetDanmakuSeason(ctx, old, 0))
}

func TestDanmakuSubjectFetchesOnlyPlayingEpisode(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{1, 2})
	_, err := a.SaveMetadata(ctx, domain.Metadata{
		SeriesID: id, Season: 1, Origin: domain.OriginManual,
		Subject: domain.Subject{ID: 42, Title: "星海", Episodes: 2},
		Episodes: []domain.SubjectEpisode{
			{ID: 101, Kind: domain.EpisodeRegular, Number: 1, Sort: 1},
			{ID: 102, Kind: domain.EpisodeRegular, Number: 2, Sort: 2},
		},
	}, "", nil)
	followOK(t, err)
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	var calls []string
	a.d.Danmaku = &danmaku.Client{Dir: t.TempDir(), HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/api/v2/bangumi/bgmtv/42":
			return `{"bangumi":{"episodes":[{"episodeId":72,"episodeNumber":"02"},{"episodeId":71,"episodeNumber":1}]}}`
		case "/api/v2/comment/71", "/api/v2/comment/72":
			return dandanComments
		}
		t.Errorf("unexpected request %s", r.URL)
		return ""
	})}}
	want := []string{"/api/v2/bangumi/bgmtv/42"}
	for i, e := range eps {
		av := e.Assets[0]
		followOK(t, os.MkdirAll(filepath.Dir(av.Path), 0700))
		followOK(t, os.WriteFile(av.Path, []byte("0123456789"), 0600))
		at := av.Sources[0].ModTime
		followOK(t, os.Chtimes(av.Path, at, at))
		v, err := a.Danmaku(ctx, av.Path, DanmakuOptions{})
		followOK(t, err)
		want = append(want, fmt.Sprintf("/api/v2/comment/%d", 71+i))
		if v.Link.EpisodeID != int64(71+i) || !slices.Equal(calls, want) {
			t.Fatal(v.Link, calls)
		}
	}
	v, err := New(a.d).Danmaku(ctx, eps[0].Assets[0].Path, DanmakuOptions{})
	followOK(t, err)
	if v.Link.EpisodeID != 71 || !slices.Equal(calls, want) || len(calls) != 3 {
		t.Fatal(v.Link, calls)
	}
}

func TestDanmakuSubjectUsesSafeSeasonNumbers(t *testing.T) {
	a, _ := seasonApp(t)
	ctx := t.Context()
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{2, 29}, [2]int{2, 30})
	m := domain.Metadata{SeriesID: id, Origin: domain.OriginManual, Season: 2,
		Subject:  domain.Subject{ID: 2, Title: "星海 第二季", Episodes: 2},
		Episodes: []domain.SubjectEpisode{{ID: 201, Kind: domain.EpisodeRegular, Number: 1, Sort: 29}, {ID: 202, Kind: domain.EpisodeRegular, Number: 2, Sort: 30}},
		More:     []domain.SeasonSubject{{Season: 1, Subject: domain.Subject{ID: 1, Title: "星海", Episodes: 28}, Origin: domain.OriginManual}}}
	_, err := a.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	path := eps[2].Assets[0].Path
	followOK(t, os.MkdirAll(filepath.Dir(path), 0700))
	followOK(t, os.WriteFile(path, []byte("0123456789"), 0600))
	at := eps[2].Assets[0].Sources[0].ModTime
	followOK(t, os.Chtimes(path, at, at))
	if saved, err := a.SaveDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 2, WorkID: 93}); err != nil || !saved {
		t.Fatal(saved, err)
	}
	for _, tc := range []struct {
		name, items        string
		wanted, candidates int
	}{
		{"local", `{"episodeId":71,"episodeNumber":"2","seasonId":35}`, 71, 0},
		{"continuous", `{"episodeId":72,"episodeNumber":"30"}`, 72, 0},
		{"conflicting numbers", `{"episodeId":71,"episodeNumber":"2"},{"episodeId":72,"episodeNumber":"30"}`, 0, 2},
		{"different seasons", `{"episodeId":70,"episodeNumber":"02","seasonId":1},{"episodeId":71,"episodeNumber":"2","seasonId":2}`, 0, 2},
		{"second season missing episode", `{"episodeId":71,"episodeNumber":"2","seasonId":88},{"episodeId":72,"episodeNumber":"1","seasonId":99}`, 0, 1},
		{"same feed twice", `{"episodeId":71,"episodeNumber":"02","seasonId":35},{"episodeId":71,"episodeNumber":2,"seasonId":"35"}`, 71, 0},
		{"conflicting feed number", `{"episodeId":71,"episodeNumber":"2"},{"episodeId":71,"episodeNumber":"1"}`, 0, 1},
		{"extras", `{"episodeId":71,"episodeTitle":"第2话","episodeNumber":"SP2"},{"episodeId":72,"episodeNumber":"2.5"},{"episodeId":73,"episodeNumber":"2A"}`, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			a.d.Danmaku = &danmaku.Client{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
				calls = append(calls, r.URL.Path)
				switch r.URL.Path {
				case "/api/v2/bangumi/93":
					return fmt.Sprintf(`{"bangumi":{"animeId":93,"animeTitle":"星海","episodes":[%s]}}`, tc.items)
				case "/api/v2/comment/71", "/api/v2/comment/72":
					return dandanComments
				}
				t.Errorf("changed a manual season: %s", r.URL)
				return ""
			})}}
			v, err := a.Danmaku(ctx, path, DanmakuOptions{})
			followOK(t, err)
			if v.Link.EpisodeID != int64(tc.wanted) || len(v.Candidates) != tc.candidates || len(calls) == 0 || calls[0] != "/api/v2/bangumi/93" {
				t.Fatal(v, calls)
			}
			followOK(t, a.UnlinkDanmaku(ctx, path))
		})
	}
}

func TestDanmakuSeasonDoesNotResurrectLateResponses(t *testing.T) {
	for _, test := range []string{"new", "cached", "legacy", "reset", "cancel"} {
		t.Run(test, func(t *testing.T) {
			f := seasonDanmakuFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f.d.Danmaku.Dir = ""
			switch test {
			case "legacy":
				f.save(t, domain.Bilibili, domain.OriginAuto)
			case "cached":
				_, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
				followOK(t, err)
			}
			f.onRequest = func(path string) {
				if path != "/api/v2/comment/10000000001" && path != "/101.xml" {
					return
				}
				if test == "cancel" {
					cancel()
					return
				}
				followOK(t, f.SetDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 1}, 74))
				if test == "reset" {
					choice, err := f.DanmakuSeason(ctx, 1)
					followOK(t, err)
					followOK(t, f.SetDanmakuSeason(ctx, choice, 0))
				}
			}
			v, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			if !errors.Is(err, context.Canceled) || v.Source != DanmakuNone || f.linked(t).EpisodeID == 10000000001 {
				t.Fatal("accepted stale request", v, err, f.calls)
			}
		})
	}
}

func TestDanmakuSubjectRejectedGoesToBackup(t *testing.T) {
	for _, status := range []int{401, 403, 429, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newDanmakuFixture(t)
			f.d.Danmaku.HTTP = &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
				f.calls = append(f.calls, r.URL.Path)
				if r.URL.Path != "/api/v2/bangumi/bgmtv/1" {
					t.Errorf("retried dandanplay %s", r.URL)
				}
				return status, ""
			})}
			v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
			followOK(t, err)
			if v.Link.Service != domain.Bilibili || v.Link != f.linked(t) || v.CanUpgrade {
				t.Fatal(v, f.calls)
			}
		})
	}
}

func TestDanmakuSubjectRechecksExpiredFeed(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		t.Run(fmt.Sprintf("refresh-%t", refresh), func(t *testing.T) {
			f := seasonDanmakuFixture(t)
			ctx := t.Context()
			now := time.Unix(1700000000, 0)
			f.d.Danmaku.Now = func() time.Time { return now }
			initial, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			if initial.Link.EpisodeID != 10000000001 {
				t.Fatal(initial)
			}
			now = now.Add(14 * time.Hour)
			f.calls = nil
			f.d.Danmaku.HTTP = &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
				f.calls = append(f.calls, r.URL.Path)
				switch r.URL.Path {
				case "/api/v2/comment/10000000001":
					return 404, ""
				case "/api/v2/bangumi/bgmtv/1":
					return 200, starChoice
				case "/api/v2/comment/74":
					return 200, dandanComments
				}
				t.Errorf("unexpected request %s", r.URL)
				return 400, ""
			})}
			v, err := f.Danmaku(ctx, f.path, DanmakuOptions{Refresh: refresh})
			followOK(t, err)
			want := []string{"/api/v2/bangumi/bgmtv/1", "/api/v2/comment/74"}
			if !refresh {
				want = append([]string{"/api/v2/comment/10000000001"}, want...)
			}
			if v.Link.EpisodeID != 74 || v.Link != f.linked(t) || !slices.Equal(f.calls, want) {
				t.Fatal(v.Link, f.calls)
			}
		})
	}
}

func TestDanmakuSubjectReassignment(t *testing.T) {
	f := seasonDanmakuFixture(t)
	ctx := t.Context()
	old, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	followOK(t, err)
	eps, err := f.episodesOfAsset(ctx, f.id)
	followOK(t, err)
	m, err := f.Metadata(ctx, eps[0].SeriesID)
	followOK(t, err)
	m.Subject.ID = 2
	m.Episodes[0].ID = 111
	m.Origin = domain.OriginManual
	saved, err := f.SaveMetadata(ctx, m, "", nil)
	if err != nil || !saved {
		t.Fatal(err, saved)
	}
	followOK(t, f.SetDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 2}, 74))
	v, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	followOK(t, err)
	if old.Link == v.Link || v.Link.EpisodeID != 74 || v.Link.Subject != 2 || v.Link.SubjectEpisode != 111 || v.Link != f.linked(t) {
		t.Fatal(old.Link, v.Link, f.calls)
	}
}

func TestDanmakuSubjectWithContinuousBangumiNumber(t *testing.T) {
	ctx := t.Context()
	f := newDanmakuFixture(t)
	eps, err := f.episodesOfAsset(ctx, f.id)
	followOK(t, err)
	m, err := f.Metadata(ctx, eps[0].SeriesID)
	followOK(t, err)
	m.Subject.Episodes = 2
	m.Episodes = []domain.SubjectEpisode{
		{ID: 11, Number: 29, Sort: 29, Kind: domain.EpisodeRegular},
		{ID: 12, Number: 30, Sort: 30, Kind: domain.EpisodeRegular},
	}
	_, err = f.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	f.d.Danmaku.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) string {
		f.calls = append(f.calls, r.URL.Path)
		switch r.URL.Path {
		case "/api/v2/bangumi/bgmtv/1":
			return starSubject
		case "/api/v2/comment/10000000001":
			return dandanComments
		}
		return ""
	})}
	got, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	followOK(t, err)
	if got.Link.EpisodeID != 10000000001 || got.Link.SubjectEpisode != 11 || slices.Contains(f.calls, "/api/v2/match") {
		t.Fatalf("ignored local season number: %+v %v", got.Link, f.calls)
	}
}

func TestDanmakuSubjectWithSplitSeasonNumber(t *testing.T) {
	m := domain.Metadata{
		Season: 2, Subject: domain.Subject{ID: 2, AirDate: "2025-01-01", Episodes: 2},
		Episodes: []domain.SubjectEpisode{
			{ID: 21, Kind: domain.EpisodeRegular, Number: 1},
			{ID: 22, Kind: domain.EpisodeRegular, Number: 2},
		},
		More: []domain.SeasonSubject{{
			Season: 2, Subject: domain.Subject{ID: 3, AirDate: "2025-04-01", Episodes: 1},
			Episodes: []domain.SubjectEpisode{{ID: 31, Kind: domain.EpisodeRegular, Number: 1}},
		}},
	}
	places := numbering.New(m, nil)
	place, ok := places.Find(2, 3, 0)
	if !ok || place.Doubt || place.Subject != 3 {
		t.Fatal(place, ok)
	}
	plan := danmakuPlan{target: danmakuTarget{known: m, places: places, place: place, placed: true}}
	work := danmaku.Bangumi{Episodes: []danmaku.BangumiEpisode{{ID: 103, Number: "3"}}}
	if match := plan.among(work); !match.sure || match.chosen.ID != 103 {
		t.Fatal("lost the number within the season", match)
	}
	work.Episodes = append(work.Episodes, danmaku.BangumiEpisode{ID: 101, Number: "1"})
	if match := plan.among(work); match.sure || len(match.guesses) != 2 {
		t.Fatal("guessed part or season numbering", match)
	}

	// Now number 3 names both the first episode of part two (in the
	// season) and the third (in the part). A partial feed cannot decide.
	m.More[0].Subject.Episodes = 3
	work.Episodes = work.Episodes[:1]
	plan.target.places = numbering.New(m, nil)
	plan.target.place, ok = plan.target.places.Find(2, 3, 0)
	if !ok || plan.target.place.Doubt || plan.target.place.Episode.ID != 31 {
		t.Fatal(plan.target.place, ok)
	}
	if match := plan.among(work); match.sure || len(match.guesses) != 1 {
		t.Fatal("the announced third episode isn't listed yet", match)
	}
	m.More[0].Episodes = append(m.More[0].Episodes,
		domain.SubjectEpisode{ID: 32, Kind: domain.EpisodeRegular, Number: 2},
		domain.SubjectEpisode{ID: 33, Kind: domain.EpisodeRegular, Number: 3})
	places = numbering.New(m, nil)
	for _, n := range []float64{3, 5} {
		p, ok := places.Find(2, n, 0)
		if !ok || p.Doubt || p.Subject != 3 {
			t.Fatal(p, ok)
		}
		plan.target = danmakuTarget{known: m, places: places, place: p, placed: true}
		if match := plan.among(work); match.sure || len(match.guesses) != 1 {
			t.Fatal("overlapping part numbers", n, match)
		}
	}
}

func TestDanmakuSubjectChangesDuringLookup(t *testing.T) {
	f := seasonDanmakuFixture(t)
	ctx := t.Context()
	eps, err := f.episodesOfAsset(ctx, f.id)
	followOK(t, err)
	m, err := f.Metadata(ctx, eps[0].SeriesID)
	followOK(t, err)
	f.onRequest = func(path string) {
		if path == "/api/v2/comment/10000000001" {
			m.Subject.ID, m.Episodes[0].ID, m.Origin = 2, 22, domain.OriginManual
			saved, err := f.SaveMetadata(ctx, m, "", nil)
			if !saved || err != nil {
				t.Fatal(saved, err)
			}
		}
	}
	got, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	if !errors.Is(err, context.Canceled) || got.Source != DanmakuNone || f.linked(t).EpisodeID != 0 {
		t.Fatal("accepted the previous subject", got.Link, err)
	}
}

func TestDanmakuSeasonChangeBeforeFileFallback(t *testing.T) {
	f := newDanmakuFixture(t)
	ctx := t.Context()
	f.onRequest = func(path string) {
		if path == "/api/v2/bangumi/bgmtv/1" {
			saved, err := f.SaveDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 1, WorkID: 74})
			if !saved || err != nil {
				t.Fatal(saved, err)
			}
		}
	}
	got, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	if !errors.Is(err, context.Canceled) || got.Source != DanmakuNone || !slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1"}) {
		t.Fatal("looked up file after a manual correction", got.Link, err, f.calls)
	}
}

func TestDanmakuRepeatedCandidates(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		f := newDanmakuFixture(t)
		f.d.Bilibili = nil
		f.d.Danmaku.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) string {
			f.calls = append(f.calls, r.URL.Path)
			switch r.URL.Path {
			case "/api/v2/bangumi/bgmtv/1":
				more := ""
				if conflict {
					more = `,{"episodeId":90,"episodeNumber":"01"}`
				}
				return `{"bangumi":{"animeId":42,"episodes":[{"episodeId":89,"episodeNumber":1},{"episodeId":89,"episodeNumber":"01"}` + more + `]}}`
			case "/api/v2/match":
				return `{"matches":[{"episodeId":89,"shift":2},{"episodeId":90},{"episodeId":89}]}`
			case "/api/v2/comment/89":
				return dandanComments
			}
			t.Fatal(r.URL)
			return ""
		})}
		work, err := f.ResolveDanmakuSeason(t.Context(), domain.DanmakuSeason{Subject: 1}, false)
		followOK(t, err)
		f.calls = nil
		v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
		followOK(t, err)
		if conflict {
			if work.Episodes != 2 || len(v.Candidates) != 2 || v.Candidates[0].ID != 89 || v.Candidates[1].ID != 90 ||
				v.Candidates[0].Work != 42 || v.Candidates[0].Shift != 2*time.Second ||
				!slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/api/v2/match"}) {
				t.Fatal(work, v.Candidates, f.calls)
			}
		} else if work.Episodes != 1 || v.Link.EpisodeID != 89 || !slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/api/v2/comment/89"}) {
			t.Fatal(work, v.Link, f.calls)
		}
	}
}

func TestDanmakuFirstDownloadRechecksCachedMapping(t *testing.T) {
	for _, replacement := range []string{starChoice, starSubject, `{"bangumi":null}`} {
		f := seasonDanmakuFixture(t)
		ctx := t.Context()
		_, err := f.ResolveDanmakuSeason(ctx, domain.DanmakuSeason{Subject: 1}, false)
		followOK(t, err)
		f.d.Bilibili = nil
		f.calls = nil
		f.d.Danmaku.HTTP = &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
			f.calls = append(f.calls, r.URL.Path)
			switch r.URL.Path {
			case "/api/v2/comment/10000000001":
				return 404, ""
			case "/api/v2/bangumi/bgmtv/1":
				return 200, replacement
			case "/api/v2/comment/74":
				return 200, dandanComments
			}
			t.Fatal(r.URL)
			return 400, ""
		})}
		v, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
		want := []string{"/api/v2/comment/10000000001", "/api/v2/bangumi/bgmtv/1"}
		if replacement == starChoice {
			want = append(want, "/api/v2/comment/74")
			followOK(t, err)
			if v.Link.EpisodeID != 74 || v.Link != f.linked(t) {
				t.Fatal(v.Link, f.linked(t))
			}
		} else if domain.CodeOf(err) != domain.CodeNotFound || f.linked(t).EpisodeID != 0 {
			t.Fatal(v.Link, err, f.linked(t))
		}
		if !slices.Equal(f.calls, want) {
			t.Fatal(f.calls, want)
		}
	}
}

func TestDanmakuRefreshPreservesFileShiftOnlyOnSameFeed(t *testing.T) {
	for _, id := range []int64{5, 6} {
		f := newDanmakuFixture(t)
		ctx := t.Context()
		f.match = strings.Replace(dandanMatch, `"episodeId":5`, `"episodeId":5,"shift":4`, 1)
		before, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
		followOK(t, err)
		if before.Link.Shift != 4*time.Second {
			t.Fatal(before.Link)
		}
		f.d.Danmaku.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) string {
			switch r.URL.Path {
			case "/api/v2/bangumi/bgmtv/1":
				return fmt.Sprintf(`{"bangumi":{"animeId":42,"episodes":[{"episodeId":%d,"episodeNumber":"1"}]}}`, id)
			case "/api/v2/comment/5", "/api/v2/comment/6":
				return dandanComments
			}
			t.Fatal(r.URL)
			return ""
		})}
		after, err := f.Danmaku(ctx, f.path, DanmakuOptions{Refresh: true})
		followOK(t, err)
		var shift time.Duration
		if id == 5 {
			shift = 4 * time.Second
		}
		if after.Link.EpisodeID != id || after.Link.Shift != shift || after.Link != f.linked(t) ||
			len(after.Comments) != 1 || after.Comments[0].Time != time.Second+shift {
			t.Fatal(after, f.linked(t))
		}
	}
}
