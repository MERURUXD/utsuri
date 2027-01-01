package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
)

const (
	dandanMatch    = `{"isMatched":true,"matches":[{"episodeId":5,"animeTitle":"星海","episodeTitle":"第1话"}]}`
	dandanComments = `{"comments":[{"p":"1,1,255,u","m":"primary"}]}`
	biliComments   = `<i><d p="1,1,25,1">backup</d></i>`
)

type danmakuFixture struct {
	*App
	path                   string
	id                     domain.AssetID
	calls                  []string
	match, primary, backup string
	onRequest              func(string)
}

func newDanmakuFixture(t *testing.T) *danmakuFixture {
	t.Helper()
	ctx := t.Context()
	a, _ := seasonApp(t)
	root, err := a.AddRoot(ctx, t.TempDir())
	followOK(t, err)
	const name = "星海 01.mkv"
	path := filepath.Join(root.Path, name)
	followOK(t, os.WriteFile(path, []byte("video"), 0600))
	st, err := os.Stat(path)
	followOK(t, err)
	now := time.Now()
	followOK(t, a.Catalog.(library.Store).SaveFiles(ctx, root.ID, []library.File{{
		Source: domain.MediaSource{RelPath: name, Size: st.Size(), ModTime: st.ModTime()}, Hash: name,
		Info:   domain.MediaInfo{Duration: 24 * time.Minute, ProbedAt: &now},
		Parsed: parser.Result{Title: "星海", Kind: domain.EpisodeRegular, Episodes: []float64{1}, Confidence: 1},
	}}))
	cards, err := a.Series(ctx, domain.SeriesQuery{})
	followOK(t, err)
	_, err = a.SaveMetadata(ctx, domain.Metadata{
		SeriesID: cards[0].Series.ID, Origin: domain.OriginAuto,
		Subject:  domain.Subject{ID: 1, Title: "星海", Episodes: 1},
		Episodes: []domain.SubjectEpisode{{ID: 11, Number: 1, Sort: 1, Kind: domain.EpisodeRegular}},
	}, "", nil)
	followOK(t, err)
	f := &danmakuFixture{App: a, path: path, id: mustAsset(t, a, path), match: dandanMatch, primary: dandanComments, backup: biliComments}
	client := &http.Client{Transport: roundTrip(func(r *http.Request) string {
		f.calls = append(f.calls, r.URL.Path)
		if f.onRequest != nil {
			f.onRequest(r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/v2/bangumi/bgmtv/1":
			return `{"success":true,"bangumi":null}`
		case "/api/v2/match":
			return f.match
		case "/api/v2/comment/5":
			return f.primary
		case "/pgc/review/user":
			return `{"code":0,"result":{"media":{"season_id":1}}}`
		case "/pgc/view/web/season":
			return `{"code":0,"result":{"season_id":1,"title":"星海","episodes":[{"cid":101,"title":"1","duration":1440000}]}}`
		case "/101.xml":
			return f.backup
		}
		t.Errorf("unexpected request: %s", r.URL)
		return ""
	})}
	a.d.Danmaku = &danmaku.Client{HTTP: client}
	a.d.Bilibili = &danmaku.Bilibili{Table: "10\t1\t星海\n", HTTP: client}
	return f
}

func (f *danmakuFixture) linked(t *testing.T) domain.DanmakuLink {
	t.Helper()
	link, err := f.DanmakuLink(t.Context(), f.id)
	followOK(t, err)
	return link
}

func (f *danmakuFixture) save(t *testing.T, service domain.DanmakuService, origin domain.Origin) domain.DanmakuLink {
	t.Helper()
	id := int64(5)
	if service == domain.Bilibili {
		id = 101
	}
	l := domain.DanmakuLink{AssetID: f.id, Service: service, EpisodeID: id, Origin: origin}
	followOK(t, f.SaveDanmakuLink(t.Context(), l))
	return l
}

func TestDanmakuFallback(t *testing.T) {
	for _, tc := range []struct {
		name, match, primary string
		linked               bool
	}{
		{"match error", "bad response", "", false},
		{"uncertain", `{"matches":[{"episodeId":5}]}`, "", false},
		{"download error", dandanMatch, "bad response", false},
		{"empty", dandanMatch, `{"comments":[]}`, false},
		{"unsupported modes", dandanMatch, `{"comments":[{"p":"1,7,1","m":"script"}]}`, false},
		{"linked download error", "", "bad response", true},
		{"linked empty", "", `{"comments":[]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDanmakuFixture(t)
			f.match, f.primary = tc.match, tc.primary
			var before domain.DanmakuLink
			if tc.linked {
				before = f.save(t, domain.Dandanplay, domain.OriginAuto)
			}
			f.onRequest = func(path string) {
				if got := f.linked(t); got != before {
					t.Fatalf("link changed before %s completed: %+v", path, got)
				}
			}
			v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
			followOK(t, err)
			if v.Link.Service != domain.Bilibili || v.Link != f.linked(t) || v.CanUpgrade ||
				len(v.Comments) != 1 || v.Comments[0].Text != "backup" || slices.Contains(f.calls, "/api/v2/match") == tc.linked {
				t.Fatalf("got %+v, requests %v", v, f.calls)
			}
		})
	}
}

func TestDanmakuNoFallbackAfterFilteringOrShift(t *testing.T) {
	f := newDanmakuFixture(t)
	for _, shift := range []bool{false, true} {
		if shift {
			followOK(t, f.UnlinkDanmaku(t.Context(), f.path))
			f.match = strings.Replace(dandanMatch, `"episodeId":5`, `"episodeId":5,"shift":-5`, 1)
		}
		v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{Filter: danmaku.Filter{Block: []string{"primary"}}})
		followOK(t, err)
		if v.Link.Service != domain.Dandanplay || len(v.Comments) != 0 || v.Link != f.linked(t) || slices.Contains(f.calls, "/101.xml") {
			t.Fatalf("%+v, requests %v", v, f.calls)
		}
	}
}

func TestDanmakuSavedBilibiliAfterFailedSubject(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"limited", 429, ""},
		{"unavailable", 503, ""},
		{"empty comments", 200, `{"comments":[]}`},
		{"failed comments", 200, "bad"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDanmakuFixture(t)
			before := f.save(t, domain.Bilibili, domain.OriginAuto)
			f.d.Danmaku.HTTP = &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
				f.calls = append(f.calls, r.URL.Path)
				if r.URL.Path == "/api/v2/bangumi/bgmtv/1" {
					return tc.status, starSubject
				}
				return 200, tc.body
			})}
			v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
			followOK(t, err)
			want := []string{"/api/v2/bangumi/bgmtv/1"}
			if tc.status == 200 {
				want = append(want, "/api/v2/comment/10000000001")
			}
			if v.Link != before || f.linked(t) != before || v.CanUpgrade || len(v.Comments) != 1 ||
				!slices.Equal(f.calls, append(want, "/101.xml")) {
				t.Fatal(v, f.calls)
			}
		})
	}
}

func TestDanmakuSameNumberDifferentServices(t *testing.T) {
	f := newDanmakuFixture(t)
	f.match = `{"matches":[{"episodeId":101},{"episodeId":101}]}`
	f.d.Bilibili.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) string {
		if r.URL.Path == "/pgc/review/user" {
			return `{"code":0,"result":{"media":{"season_id":1}}}`
		}
		return `{"code":0,"result":{"season_id":1,"episodes":[{"cid":101,"title":"1"}]}}`
	})}
	got, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
	followOK(t, err)
	c := got.Candidates
	if len(c) != 2 || c[0].Service != domain.Dandanplay || c[1].Service != domain.Bilibili || c[0].ID != 101 || c[1].ID != 101 {
		t.Fatal(c)
	}
}

func TestDanmakuDuplicateBilibiliFeed(t *testing.T) {
	f := newDanmakuFixture(t)
	f.d.Danmaku = nil
	extra := ""
	f.d.Bilibili.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) string {
		f.calls = append(f.calls, r.URL.Path)
		switch r.URL.Path {
		case "/pgc/review/user":
			return `{"code":0,"result":{"media":{"season_id":1}}}`
		case "/pgc/view/web/season":
			return `{"code":0,"result":{"season_id":1,"episodes":[{"cid":101,"title":"1","duration":1440000},{"cid":101,"title":"01","duration":1440000}` + extra + `]}}`
		case "/101.xml":
			return biliComments
		}
		t.Fatal(r.URL)
		return ""
	})}
	got, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
	followOK(t, err)
	if got.Link.EpisodeID != 101 || got.Link != f.linked(t) || !slices.Equal(f.calls, []string{"/pgc/review/user", "/pgc/view/web/season", "/101.xml"}) {
		t.Fatal(got, f.calls)
	}
	followOK(t, f.UnlinkDanmaku(t.Context(), f.path))
	for _, row := range []string{`,{"cid":101,"title":"2","duration":1440000}`, `,{"cid":101,"title":"1","duration":90000}`} {
		extra, f.calls = row, nil
		got, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
		followOK(t, err)
		if got.Source != DanmakuNone || len(got.Candidates) != 1 || f.linked(t).EpisodeID != 0 || len(f.calls) != 2 {
			t.Fatal(got, f.calls)
		}
	}
}

func TestDanmakuDoesNotReplaceChoiceOnFailure(t *testing.T) {
	f := newDanmakuFixture(t)
	for _, origin := range []domain.Origin{domain.OriginAuto, domain.OriginManual} {
		before := f.save(t, domain.Dandanplay, origin)
		for _, body := range []string{"bad", `{"comments":[]}`} {
			f.primary, f.backup, f.calls = body, "<i/>", nil
			v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
			if (err != nil) != (body == "bad") || f.linked(t) != before || origin == domain.OriginManual && len(f.calls) != 1 {
				t.Fatalf("%+v %v %v", v, err, f.calls)
			}
		}
	}
}

func TestDanmakuCanceledBeforeFallback(t *testing.T) {
	f := newDanmakuFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.onRequest = func(path string) {
		if path == "/api/v2/comment/5" {
			cancel()
		}
	}
	_, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	if !errors.Is(err, context.Canceled) || f.linked(t).EpisodeID != 0 || len(f.calls) != 3 {
		t.Fatalf("%v %+v %v", err, f.linked(t), f.calls)
	}
}

// A successful legacy hit keeps the same feed and records the exact
// placement the background lookup is allowed to replace.
func (f *danmakuFixture) beginUpgrade(t *testing.T, o DanmakuOptions) Danmaku {
	t.Helper()
	ctx := t.Context()
	want := f.save(t, domain.Bilibili, domain.OriginAuto)
	owned, err := f.episodesOfAsset(ctx, f.id)
	followOK(t, err)
	want.LocalEpisode, want.Subject, want.SubjectEpisode = owned[0].ID, 1, 11
	current, err := f.Danmaku(ctx, f.path, o)
	followOK(t, err)
	choice, err := f.DanmakuSeason(ctx, want.Subject)
	followOK(t, err)
	want.MappingRevision = choice.MappingRevision
	if !current.CanUpgrade || current.Link != want || f.linked(t) != want ||
		!slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/101.xml"}) {
		t.Fatalf("a mapping miss should defer the file lookup: %+v %v", current, f.calls)
	}
	f.calls = nil
	return current
}

func TestDanmakuUpgradeForNextPlayback(t *testing.T) {
	ctx := t.Context()
	f := newDanmakuFixture(t)
	current := f.beginUpgrade(t, DanmakuOptions{})
	before := current.Link
	for _, tc := range []struct {
		match, comments string
		fails           bool
	}{
		{"bad", "", true},
		{`{"matches":[{"episodeId":5}]}`, "", false},
		{dandanMatch, "bad", true},
		{dandanMatch, `{"comments":[]}`, false},
	} {
		f.match, f.primary = tc.match, tc.comments
		if err := f.UpgradeDanmaku(ctx, f.path, current.Link); (err != nil) != tc.fails || f.linked(t) != before {
			t.Fatalf("failed upgrade changed link: %v %+v", err, f.linked(t))
		}
	}
	f.match, f.primary = dandanMatch, dandanComments
	followOK(t, f.UpgradeDanmaku(ctx, f.path, current.Link))
	if current.Link != before || len(current.Comments) != 1 || current.Comments[0].Text != "backup" {
		t.Fatalf("replaced current playback: %+v", current)
	}
	f.calls = nil
	restarted := New(f.d)
	next, err := restarted.Danmaku(ctx, f.path, DanmakuOptions{})
	followOK(t, err)
	if next.CanUpgrade || next.Link.Service != domain.Dandanplay || next.Link.Origin != domain.OriginAuto ||
		len(next.Comments) != 1 || next.Comments[0].Text != "primary" || !slices.Equal(f.calls, []string{"/api/v2/comment/5"}) {
		t.Fatalf("next playback: %+v %v", next, f.calls)
	}
}

func TestDanmakuLateUpgrade(t *testing.T) {
	for _, action := range []string{"cancel", "manual", "remove"} {
		t.Run(action, func(t *testing.T) {
			f := newDanmakuFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			before := f.beginUpgrade(t, DanmakuOptions{}).Link
			want := before
			f.onRequest = func(path string) {
				if path != "/api/v2/comment/5" {
					return
				}
				switch action {
				case "cancel":
					cancel()
				case "manual":
					followOK(t, f.LinkDanmaku(ctx, f.path, DanmakuEpisode{Service: domain.Bilibili, ID: 42}))
					want = f.linked(t)
				case "remove":
					followOK(t, f.UnlinkDanmaku(ctx, f.path))
					want = domain.DanmakuLink{}
				}
			}
			err := f.UpgradeDanmaku(ctx, f.path, before)
			if !errors.Is(err, context.Canceled) || f.linked(t) != want {
				t.Fatalf("late result: %v %+v want %+v", err, f.linked(t), want)
			}
			if action != "cancel" {
				f.calls = nil
				followOK(t, f.UpgradeDanmaku(ctx, f.path, before))
				if len(f.calls) != 0 {
					t.Fatalf("stale job made requests: %v", f.calls)
				}
			}
		})
	}
}

func TestDanmakuExistingBilibiliPriority(t *testing.T) {
	ctx := t.Context()
	f := newDanmakuFixture(t)
	f.save(t, domain.Bilibili, domain.OriginAuto)
	side := strings.TrimSuffix(f.path, filepath.Ext(f.path)) + ".xml"
	followOK(t, os.WriteFile(side, []byte(biliComments), 0600))
	v, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	followOK(t, err)
	if v.Source != DanmakuFile || v.CanUpgrade || len(f.calls) != 0 {
		t.Fatalf("%+v %v", v, f.calls)
	}
	manual := f.save(t, domain.Bilibili, domain.OriginManual)
	v, err = f.Danmaku(ctx, f.path, DanmakuOptions{})
	followOK(t, err)
	followOK(t, f.UpgradeDanmaku(ctx, f.path, v.Link))
	if v.Link != manual || v.CanUpgrade || !slices.Equal(f.calls, []string{"/101.xml"}) {
		t.Fatalf("%+v %v", v, f.calls)
	}
}

func TestDanmakuLateFallback(t *testing.T) {
	f := newDanmakuFixture(t)
	f.primary = `{"comments":[]}`
	f.onRequest = func(path string) {
		if path == "/101.xml" {
			followOK(t, f.LinkDanmaku(t.Context(), f.path, DanmakuEpisode{ID: 42}))
		}
	}
	v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
	if !errors.Is(err, context.Canceled) || v.Source != DanmakuNone || f.linked(t).EpisodeID != 42 {
		t.Fatalf("late fallback: %+v %v %+v", v, err, f.linked(t))
	}
}

func TestDanmakuUnusableBilibiliTriesPrimaryOnce(t *testing.T) {
	for _, tc := range []struct {
		name, backup, primary string
		wantError             bool
	}{
		{"empty", "<i/>", dandanComments, false},
		{"failed", "broken", dandanComments, false},
		{"both empty", "<i/>", `{"comments":[]}`, false},
		{"both failed", "broken", "broken", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDanmakuFixture(t)
			before := f.save(t, domain.Bilibili, domain.OriginAuto)
			f.backup, f.primary = tc.backup, tc.primary
			got, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
			if (err != nil) != tc.wantError || got.CanUpgrade || !slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/101.xml", "/api/v2/match", "/api/v2/comment/5"}) {
				t.Fatalf("result %+v, error %v, calls %v", got, err, f.calls)
			}
			if tc.primary == dandanComments {
				if got.Link.Service != domain.Dandanplay || got.Link != f.linked(t) || len(got.Comments) != 1 || got.Comments[0].Text != "primary" {
					t.Fatalf("missed immediate replacement: %+v", got)
				}
			} else if f.linked(t) != before {
				t.Fatalf("lost original link: %+v", f.linked(t))
			}
		})
	}
}

func TestDanmakuSavedBilibiliStopsAfterUncertainPrimary(t *testing.T) {
	f := newDanmakuFixture(t)
	before := f.save(t, domain.Bilibili, domain.OriginAuto)
	f.backup, f.match = "broken", `{"matches":[{"episodeId":5}]}`
	v, err := f.Danmaku(t.Context(), f.path, DanmakuOptions{})
	followOK(t, err)
	if v.CanUpgrade || len(v.Candidates) != 1 || f.linked(t) != before || !slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/101.xml", "/api/v2/match"}) {
		t.Fatalf("uncertain primary: %+v %v", v, f.calls)
	}
}

func TestDanmakuSavedBilibiliStopsOnCancellation(t *testing.T) {
	f := newDanmakuFixture(t)
	before := f.save(t, domain.Bilibili, domain.OriginAuto)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.onRequest = func(path string) {
		if path == "/101.xml" {
			cancel()
		}
	}
	v, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
	if !errors.Is(err, context.Canceled) || v.CanUpgrade || f.linked(t) != before || !slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/101.xml"}) {
		t.Fatalf("canceled backup: %+v %v %v", v, err, f.calls)
	}
}

func TestDanmakuSavedBilibiliUsesRawComments(t *testing.T) {
	f := newDanmakuFixture(t)
	v := f.beginUpgrade(t, DanmakuOptions{Filter: danmaku.Filter{Block: []string{"backup"}}})
	if len(v.Comments) != 0 || v.Total != 1 {
		t.Fatalf("filtered backup: %+v %v", v, f.calls)
	}
}

func TestDanmakuSubjectBeatsSavedBilibiliOnFirstPlay(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		f := seasonDanmakuFixture(t)
		ctx := t.Context()
		if legacy {
			f.save(t, domain.Bilibili, domain.OriginAuto)
		} else {
			client := f.d.Danmaku
			f.d.Danmaku = nil
			first, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
			followOK(t, err)
			if first.Link.Service != domain.Bilibili || first.Link.Subject != 1 {
				t.Fatal(first.Link)
			}
			f.d.Danmaku = client
			f.calls = nil
		}
		got, err := New(f.d).Danmaku(ctx, f.path, DanmakuOptions{})
		followOK(t, err)
		if got.Link != f.linked(t) || got.Link.Service != domain.Dandanplay || got.Link.EpisodeID != 10000000001 ||
			got.CanUpgrade || !slices.Equal(f.calls, []string{"/api/v2/bangumi/bgmtv/1", "/api/v2/comment/10000000001"}) {
			t.Fatal(legacy, got.Link, f.calls)
		}
	}
}

func TestDanmakuBilibiliDefersFileOnly(t *testing.T) {
	for _, mapped := range []bool{true, false} {
		f := newDanmakuFixture(t)
		ctx := t.Context()
		var want []string
		before := f.save(t, domain.Bilibili, domain.OriginAuto)
		owned, err := f.episodesOfAsset(ctx, f.id)
		followOK(t, err)
		before.LocalEpisode = owned[0].ID
		if mapped {
			before.Subject, before.SubjectEpisode = 1, 11
			want = append(want, "/api/v2/bangumi/bgmtv/1")
		} else {
			_, err = f.SaveMetadata(ctx, domain.Metadata{SeriesID: owned[0].SeriesID, Origin: domain.OriginAuto}, "", nil)
			followOK(t, err)
		}
		v, err := f.Danmaku(ctx, f.path, DanmakuOptions{})
		followOK(t, err)
		want = append(want, "/101.xml")
		if !v.CanUpgrade || v.Link != before || !slices.Equal(f.calls, want) {
			t.Fatal(v.Link, f.calls)
		}
		followOK(t, f.UpgradeDanmaku(ctx, f.path, v.Link))
		want = append(want, "/api/v2/match", "/api/v2/comment/5")
		if f.linked(t).EpisodeID != 5 || !slices.Equal(f.calls, want) {
			t.Fatal(f.linked(t), f.calls)
		}
	}
}
