package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/parser"
)

// A show whose second season starts over on Bangumi and whose third comes in
// two parts, the later without a season in its name.
type fakeBangumi struct {
	searches, lists int
	hidden          map[int]bool // not found by a search
	down            map[int]bool
	split           bool // the first season goes on in another subject
}

func (b *fakeBangumi) serve(r *http.Request) (int, string) {
	type subject struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Date     string `json:"date"`
		Eps      int    `json:"eps"`
		Platform string `json:"platform"`
		sort     int
	}
	all := []subject{
		{1, "星海", "2020-01-01", 28, "TV", 1}, {2, "星海 第二季", "2021-01-01", 10, "TV", 1},
		{3, "星海 第三季", "2022-01-01", 12, "TV", 39}, {4, "星海 终章", "2022-07-01", 12, "TV", 51},
		{5, "星海 第二季", "1990-01-01", 13, "TV", 1},
	}
	if b.split {
		all = []subject{
			{1, "星海", "2020-01-01", 12, "TV", 1}, {2, "星海 第2部分", "2020-10-01", 13, "TV", 13},
			{3, "星海 第二季", "2021-10-01", 12, "TV", 26}, {4, "星海 第2部分", "2019-10-01", 13, "TV", 1},
			{5, "星海日记 第2部分", "2020-10-01", 13, "TV", 1},
		}
	}
	if r.URL.Path == "/v0/search/subjects" {
		b.searches++
		var found []subject
		for _, s := range all {
			if !b.hidden[s.ID] {
				found = append(found, s)
			}
		}
		out, _ := json.Marshal(map[string]any{"data": found})
		return 200, string(out)
	}
	for _, s := range all {
		if r.URL.Path == fmt.Sprintf("/v0/subjects/%d", s.ID) {
			if b.down[s.ID] {
				return 404, ""
			}
			out, _ := json.Marshal(s)
			return 200, string(out)
		}
		if r.URL.Path == "/v0/episodes" && r.URL.Query().Get("subject_id") == fmt.Sprint(s.ID) {
			b.lists++
			var rows []string
			for i := range s.Eps {
				rows = append(rows, fmt.Sprintf(`{"id":%d,"type":0,"ep":%d,"sort":%d,"name":"%d-%d"}`, s.ID*100+i+1, i+1, s.sort+i, s.ID, i+1))
			}
			return 200, fmt.Sprintf(`{"total":%d,"data":[%s]}`, s.Eps, strings.Join(rows, ","))
		}
	}
	return 404, ""
}

func seasonApp(t *testing.T) (*App, *fakeBangumi) {
	b := &fakeBangumi{hidden: map[int]bool{}, down: map[int]bool{}}
	return metadataApp(t, b.serve), b
}

// addShow fills the library as a scan does. Season 0 leaves it out.
func addShow(t *testing.T, a *App, title string, numbers ...[2]int) domain.SeriesID {
	t.Helper()
	ctx := t.Context()
	roots, err := a.Roots(ctx)
	followOK(t, err)
	if len(roots) == 0 {
		root, err := a.AddRoot(ctx, t.TempDir())
		followOK(t, err)
		roots = append(roots, root)
	}
	var files []library.File
	for _, n := range numbers {
		p := parser.Result{Title: title, Kind: domain.EpisodeRegular, Episodes: []float64{float64(n[1])}, Confidence: 1}
		if n[0] > 0 {
			p.Season = &n[0]
		}
		name := fmt.Sprintf("%s/%d-%d.mkv", title, n[0], n[1])
		files = append(files, library.File{Source: domain.MediaSource{RelPath: name, Size: 10, ModTime: time.Now()}, Hash: name, Parsed: p})
	}
	followOK(t, a.Catalog.(library.Store).SaveFiles(ctx, roots[0].ID, files))
	cards, err := a.Series(ctx, domain.SeriesQuery{})
	followOK(t, err)
	for _, c := range cards {
		if c.Series.Title == title {
			return c.Series.ID
		}
	}
	t.Fatal("no series")
	return 0
}

// titles are keyed by season and number.
func titles(t *testing.T, a *App, id domain.SeriesID) string {
	t.Helper()
	eps, err := a.Episodes(t.Context(), id)
	followOK(t, err)
	m, err := a.Metadata(t.Context(), id)
	followOK(t, err)
	found := a.EpisodeTitles(eps, m)
	var out []string
	for _, v := range eps {
		season := 0
		if v.Season != nil {
			season = *v.Season.Number
		}
		out = append(out, fmt.Sprintf("%d/%g=%s", season, *v.Episode.Number, found[v.Episode.ID].Title))
	}
	return strings.Join(out, " ")
}

func links(t *testing.T, a *App, id domain.SeriesID) string {
	t.Helper()
	m, err := a.Metadata(t.Context(), id)
	followOK(t, err)
	out := fmt.Sprintf("%d:%d:%s", m.Season, m.Subject.ID, m.Origin)
	for _, l := range m.More {
		out += fmt.Sprintf(" %d:%d:%s", l.Season, l.Subject.ID, l.Origin)
	}
	return out
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func syncAll(t *testing.T, a *App) int {
	t.Helper()
	n, err := a.SyncMetadata(t.Context(), nil)
	followOK(t, err)
	return n
}

func TestSyncSeasons(t *testing.T) { synctest.Test(t, testSyncSeasons) }

func testSyncSeasons(t *testing.T) {
	a, b := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{2, 1}, [2]int{2, 30}, [2]int{3, 1}, [2]int{4, 1})
	if n := syncAll(t, a); n != 1 {
		t.Fatal(n)
	}
	// The remake of 1990 has a second season too.
	expect(t, links(t, a, id), "1:1:auto 2:2:auto 3:3:auto 4:0:auto")
	expect(t, titles(t, a, id), "1/1=1-1 2/1=2-1 2/30=2-2 3/1=3-1 4/1=")
	searches, lists := b.searches, b.lists
	if n := syncAll(t, a); n != 0 || b.searches != searches || b.lists != lists {
		t.Fatal("asked again", n, b.searches, b.lists)
	}
	ids, err := a.SeriesOfSubjects(t.Context(), []int{2, 3})
	followOK(t, err)
	if ids[2] != id || ids[3] != id {
		t.Fatal(ids)
	}
	// A failed refresh takes nothing back, a search that misses neither.
	now := time.Now()
	a.d.Clock = func() time.Time { return now.Add(15 * 24 * time.Hour) }
	b.down[2] = true
	b.hidden[3] = true
	_, err = a.SyncMetadata(t.Context(), nil)
	followOK(t, err)
	expect(t, links(t, a, id), "1:1:auto 2:2:auto 3:3:auto 4:0:auto")
	b.down[2] = false
	syncAll(t, a)
	expect(t, titles(t, a, id), "1/1=1-1 2/1=2-1 2/30=2-2 3/1=3-1 4/1=")
}

func TestSyncContinuingNumbers(t *testing.T) { synctest.Test(t, testSyncContinuingNumbers) }

func testSyncContinuingNumbers(t *testing.T) {
	a, _ := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{0, 28}, [2]int{0, 29}, [2]int{0, 39}, [2]int{0, 51})
	syncAll(t, a)
	// The last part has to be linked by hand.
	expect(t, links(t, a, id), "1:1:auto 2:2:auto 3:3:auto 4:0:auto")
	expect(t, titles(t, a, id), "0/28=1-28 0/29=2-1 0/39=3-1 0/51=")
	followOK(t, a.LinkSeason(t.Context(), id, 3, 4, 3))
	expect(t, titles(t, a, id), "0/28=1-28 0/29=2-1 0/39=3-1 0/51=4-1")
}

func TestSyncEarlierSeason(t *testing.T) { synctest.Test(t, testSyncEarlierSeason) }

func testSyncEarlierSeason(t *testing.T) {
	a, b := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{2, 1})
	b.hidden[5] = true
	syncAll(t, a)
	expect(t, links(t, a, id), "2:2:auto")
	cards, err := a.Series(t.Context(), domain.SeriesQuery{})
	followOK(t, err)
	addShow(t, a, cards[0].Series.Title, [2]int{2, 1})
	one := 1
	n := 1.0
	_, err = a.EnsureEpisode(t.Context(), domain.Episode{SeriesID: id, Number: &n}, &one)
	followOK(t, err)
	syncAll(t, a)
	expect(t, links(t, a, id), "1:1:auto 2:2:auto")
	expect(t, titles(t, a, id), "1/1=1-1 2/1=2-1")
}

func TestLinkSeason(t *testing.T) { synctest.Test(t, testLinkSeason) }

func testLinkSeason(t *testing.T) {
	ctx := t.Context()
	a, b := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{2, 1}, [2]int{3, 1}, [2]int{3, 13})
	syncAll(t, a)
	followOK(t, a.LinkSeason(ctx, id, 3, 3, 4))
	expect(t, titles(t, a, id), "1/1=1-1 2/1=2-1 3/1=3-1 3/13=4-1")
	followOK(t, a.LinkSeason(ctx, id, 2))
	followOK(t, a.RefreshMetadata(ctx, id))
	now := time.Now()
	a.d.Clock = func() time.Time { return now.Add(30 * 24 * time.Hour) }
	syncAll(t, a)
	expect(t, links(t, a, id), "1:1:auto 2:0:manual 3:3:manual 3:4:manual")

	// Another first season; the others stay.
	followOK(t, a.LinkSeason(ctx, id, 1, 5))
	expect(t, links(t, a, id), "1:5:manual 2:0:manual 3:3:manual 3:4:manual")
	// A subject moves with the choice.
	followOK(t, a.LinkSeason(ctx, id, 2, 4))
	expect(t, links(t, a, id), "1:5:manual 2:4:manual 3:3:manual")
	followOK(t, a.LinkSeason(ctx, id, 1))
	expect(t, links(t, a, id), "1:0:manual 2:4:manual 3:3:manual")
	syncAll(t, a)
	expect(t, links(t, a, id), "1:0:manual 2:4:manual 3:3:manual")

	b.down[1] = true
	if err := a.LinkSeason(ctx, id, 1, 1); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	for _, err := range []error{a.LinkSeason(ctx, id, 0, 1), a.LinkSeason(ctx, id, 1, 0), a.LinkSeason(ctx, id, 1, 2, 2)} {
		if domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatal(err)
		}
	}
	followOK(t, a.UnlinkSubject(ctx, id))
	syncAll(t, a)
	expect(t, links(t, a, id), "0:0:manual")
}

// The dialog that picks one subject for a series knows nothing of seasons.
func TestLinkSubjectOfAnotherSeason(t *testing.T) { synctest.Test(t, testLinkSubjectOfAnotherSeason) }

func testLinkSubjectOfAnotherSeason(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{2, 1})
	followOK(t, a.LinkSubject(ctx, id, 1))
	followOK(t, a.LinkSubject(ctx, id, 2))
	expect(t, links(t, a, id), "2:2:manual 1:1:manual")
	expect(t, titles(t, a, id), "1/1=1-1 2/1=2-1")
	followOK(t, a.LinkSubject(ctx, id, 5))
	expect(t, links(t, a, id), "2:5:manual 1:1:manual")
	followOK(t, a.LinkSubject(ctx, id, 1))
	expect(t, links(t, a, id), "1:1:manual 2:5:manual")
}

func TestSeasonChosenDuringSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &fakeBangumi{}
		entered, gate := make(chan struct{}), make(chan struct{})
		first := true
		a := metadataApp(t, func(r *http.Request) (int, string) {
			if r.URL.Path == "/v0/subjects/2" && first {
				first = false
				close(entered)
				<-gate
			}
			return b.serve(r)
		})
		id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{2, 1})
		done := make(chan error, 1)
		go func() { _, err := a.SyncMetadata(t.Context(), nil); done <- err }()
		<-entered
		followOK(t, a.LinkSeason(t.Context(), id, 2, 5))
		close(gate)
		followOK(t, <-done)
		expect(t, links(t, a, id), "1:1:auto 2:5:manual")
	})
}

func TestImportSeason(t *testing.T) { synctest.Test(t, testImportSeason) }

func testImportSeason(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	dl := &fakeDownloads{}
	a.d.Downloads, a.d.Releases = dl, fakeReleases{}
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{2, 1})
	followOK(t, a.LinkSubject(ctx, id, 1))
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	folder := strings.TrimSuffix(eps[1].Assets[0].Path, "2-1.mkv")
	d := domain.Download{Hash: "x", Subject: 2, Series: "星海 第二季", Folder: folder, Files: []string{"2-1.mkv"}}
	wrong := d
	wrong.Series = "星海 第三季"
	followOK(t, a.ImportDownload(ctx, wrong))
	expect(t, links(t, a, id), "1:1:manual")
	followOK(t, a.ImportDownload(ctx, d))
	expect(t, links(t, a, id), "1:1:manual 2:2:manual")
	d.Subject = 5
	followOK(t, a.ImportDownload(ctx, d))
	expect(t, links(t, a, id), "1:1:manual 2:2:manual")
}

// The files number on from the first season, where Bangumi starts over.
func TestFollowContinuingLibrary(t *testing.T) { synctest.Test(t, testFollowContinuingLibrary) }

func testFollowContinuingLibrary(t *testing.T) {
	x := newFollowFixture(t)
	b := &fakeBangumi{}
	x.d.Bangumi.HTTP = &http.Client{Transport: subjectHTTP(b.serve)}
	id := addShow(t, x.App, "星海", [2]int{0, 1}, [2]int{0, 2}, [2]int{0, 30})
	followOK(t, x.LinkSubject(t.Context(), id, 1))
	f := domain.Follow{Subject: domain.Subject{ID: 2, Title: "星海 第二季"}}
	for i := range 10 {
		f.Episodes = append(f.Episodes, domain.FollowEpisode{Number: float64(i + 1), Sort: float64(i + 1), State: domain.FollowWaiting})
	}
	for range 2 { // before and after the season has its link
		got := f
		got.Episodes = append([]domain.FollowEpisode(nil), f.Episodes...)
		followOK(t, x.markOwned(t.Context(), &got, nil))
		for i, e := range got.Episodes {
			if (e.State == domain.FollowOwned) != (i == 1) || e.Sort != float64(i+29) {
				t.Fatalf("%+v", e)
			}
		}
		syncAll(t, x.App)
	}
	expect(t, links(t, x.App, id), "1:1:manual 2:2:auto")
}

func TestDanmakuAcrossNumbering(t *testing.T) { synctest.Test(t, testDanmakuAcrossNumbering) }

func testDanmakuAcrossNumbering(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	var asked []string
	a.d.Danmaku = &danmaku.Client{Base: "https://api.example", HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) string {
		switch r.URL.Path {
		case "/api/v2/match":
			return `{"isMatched":false,"matches":[]}`
		case "/api/v2/search/episodes":
			asked = append(asked, r.URL.Query().Get("anime")+" "+r.URL.Query().Get("episode"))
			return `{"animes":[{"animeTitle":"星海 S2","episodes":[{"episodeId":72,"episodeTitle":"第2话"},{"episodeId":73,"episodeTitle":"第3话"}]}]}`
		}
		return `{"comments":[]}`
	})}}
	id := addShow(t, a, "星海", [2]int{0, 1}, [2]int{0, 29}, [2]int{0, 30})
	syncAll(t, a)
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	link := func(i int) domain.DanmakuLink {
		t.Helper()
		v := eps[i].Assets[0]
		ep, ok, err := a.followDanmaku(ctx, v.Asset.ID, a.d.Danmaku)
		followOK(t, err)
		if !ok {
			return domain.DanmakuLink{}
		}
		return linkTo(v.Asset.ID, ep, domain.OriginAuto)
	}
	v := eps[1].Assets[0]
	followOK(t, a.SaveDanmakuLink(ctx, linkTo(v.Asset.ID, danmaku.Episode{ID: 71, Anime: "星海 S2", Title: "第1话"}, domain.OriginManual)))
	if l := link(2); l.EpisodeID != 72 || !slices.Equal(asked, []string{"星海 S2 2", "星海 S2 30"}) {
		t.Fatal("expected both season and series numbers for the second season", l, asked)
	}
	asked = nil
	if l := link(0); l.EpisodeID != 0 || len(asked) != 0 {
		t.Fatal("the first season followed the second", l, asked)
	}
}

type roundTrip func(*http.Request) string

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(f(r)))}, nil
}

func TestSyncParts(t *testing.T) { synctest.Test(t, testSyncParts) }

func testSyncParts(t *testing.T) {
	a, b := seasonApp(t)
	b.split = true
	named := addShow(t, a, "星海", [2]int{1, 1}, [2]int{1, 13}, [2]int{1, 25}, [2]int{2, 1})
	syncAll(t, a)
	expect(t, links(t, a, named), "1:1:auto 1:2:auto 2:3:auto")
	expect(t, titles(t, a, named), "1/1=1-1 1/13=2-1 1/25=2-13 2/1=3-1")
	searches := b.searches
	if syncAll(t, a); b.searches != searches {
		t.Fatal("asked again")
	}
	// It stays through a refresh, also when no search finds it.
	b.hidden[2] = true
	now := time.Now()
	a.d.Clock = func() time.Time { return now.Add(15 * 24 * time.Hour) }
	syncAll(t, a)
	expect(t, links(t, a, named), "1:1:auto 1:2:auto 2:3:auto")
	// What the user leaves out stays out.
	b.hidden[2] = false
	followOK(t, a.LinkSeason(t.Context(), named, 1, 1))
	syncAll(t, a)
	expect(t, links(t, a, named), "1:1:manual 2:3:auto")
}

func TestSyncPartsWithoutSeasons(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := seasonApp(t)
		b.split = true
		id := addShow(t, a, "星海", [2]int{0, 1}, [2]int{0, 13}, [2]int{0, 26})
		syncAll(t, a)
		expect(t, links(t, a, id), "1:1:auto 1:2:auto 2:3:auto")
		expect(t, titles(t, a, id), "0/1=1-1 0/13=2-1 0/26=3-1")
	})
}

func TestSyncPartsInVain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := seasonApp(t)
		b.split = true
		b.hidden[2] = true
		id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{1, 13})
		syncAll(t, a)
		expect(t, links(t, a, id), "1:1:auto 1:0:auto")
		searches := b.searches
		if syncAll(t, a); b.searches != searches {
			t.Fatal("asked again")
		}
		b.hidden[2] = false
		now := time.Now()
		a.d.Clock = func() time.Time { return now.Add(8 * 24 * time.Hour) }
		syncAll(t, a)
		expect(t, links(t, a, id), "1:1:auto 1:2:auto")
	})
}
