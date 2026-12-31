package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/numbering"
	"utsuri/internal/parser"
	"utsuri/internal/store/sqlite"
)

func numbered(id domain.EpisodeID, season int, n float64) domain.EpisodeView {
	v := domain.EpisodeView{Episode: domain.Episode{ID: id, Kind: domain.EpisodeRegular, Number: &n}}
	if season > 0 {
		v.Season = &domain.Season{Number: &season}
	}
	return v
}

func TestMatchSubject(t *testing.T) {
	matchSubject := func(s domain.Series, eps []domain.EpisodeView, options []domain.Subject) int {
		season := numbering.LocalSeason(eps)
		return matchSeason(s, season, season, options)
	}
	local := domain.Series{Title: "Blue-Sky", Kind: domain.SeriesTV, Year: 2020, Aliases: []string{"蓝天"}, OriginalTitle: "青空"}
	first := domain.Subject{ID: 1, Title: "Blue SKY", Kind: domain.SeriesTV, AirDate: "2020-01-01"}
	second := domain.Subject{ID: 2, Title: "Blue Sky 第二季"}
	later := []domain.EpisodeView{numbered(1, 2, 1), numbered(2, 2, 2)}
	for _, tc := range []struct {
		name string
		eps  []domain.EpisodeView
		list []domain.Subject
		want int
	}{
		{"tie", nil, []domain.Subject{first, {ID: 2, Original: "青空", Kind: domain.SeriesTV, AirDate: "2020-03-01"}}, 0},
		{"remake", nil, []domain.Subject{{ID: 2, Title: "蓝天", AirDate: "1990-01-01"}, first}, 1},
		{"unknown", nil, []domain.Subject{{ID: 2, Title: "蓝天"}, first}, 1},
		{"aliases", nil, []domain.Subject{{ID: 4, Aliases: []string{"蓝 天"}}}, 4},
		{"partial", nil, []domain.Subject{{ID: 3, Title: "Blue Sky Movie"}, {ID: 5, Title: "Blue Sky Beyond"}, second}, 0},
		{"movie", nil, []domain.Subject{{ID: 3, Title: "蓝天", Kind: domain.SeriesMovie}}, 0},
		{"wrong season", later, []domain.Subject{first}, 0},
		{"mixed", []domain.EpisodeView{later[0], numbered(2, 1, 1)}, []domain.Subject{second, first}, 1},
		{"unseasoned", []domain.EpisodeView{later[0], numbered(2, 0, 1)}, []domain.Subject{second, first}, 1},
	} {
		if got := matchSubject(local, tc.eps, tc.list); got != tc.want {
			t.Errorf("%s got %d", tc.name, got)
		}
	}
	for _, suffix := range []string{"第二季", "第2期", " 2nd Season", " Season 2", " II", " S02", " Ⅱ"} {
		second.Title = "Blue Sky" + suffix
		if got := matchSubject(local, later, []domain.Subject{first, second}); got != 2 {
			t.Errorf("%s got %d", suffix, got)
		}
	}
}

func TestEpisodeTitles(t *testing.T) {
	m := domain.Metadata{Subject: domain.Subject{Episodes: 12}, Episodes: []domain.SubjectEpisode{
		{ID: 1, Kind: domain.EpisodeRegular, Number: 1, Sort: 27}, {ID: 2, Kind: domain.EpisodeRegular, Number: 2, Sort: 28}, {ID: 3, Kind: domain.EpisodeSpecial, Number: 3},
	}}
	eps := []domain.EpisodeView{numbered(1, 2, 1), numbered(2, 2, 28), numbered(3, 2, 3), numbered(4, 2, 2)}
	eps[3].Episode.Kind = domain.EpisodeOpening
	if got := EpisodeTitles(eps, m); len(got) != 2 || got[1].ID != 1 || got[2].ID != 2 {
		t.Fatal(got)
	}
	eps = append(eps, numbered(5, 1, 1), numbered(6, 0, 2))
	if got := EpisodeTitles(eps, m); len(got) != 2 || got[5].ID != 1 || got[6].ID != 2 {
		t.Fatal(got)
	}
	m.Episodes = append(m.Episodes, m.Episodes[0])
	if got := EpisodeTitles(eps, m); len(got) != 1 || got[6].ID != 2 {
		t.Fatal(got)
	}
	if got := EpisodeTitles([]domain.EpisodeView{numbered(1, 0, 2), numbered(2, 1, 2)}, m); len(got) != 0 {
		t.Fatal(got)
	}
}

type subjectHTTP func(*http.Request) (int, string)

func (f subjectHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := f(r)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func metadataApp(t *testing.T, f subjectHTTP) *App {
	db, err := sqlite.Open(t.Context(), ":memory:", sqlite.Options{Key: parser.MatchKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(Deps{Catalog: db, Bangumi: &bangumi.Client{HTTP: &http.Client{Transport: f}}, CoverDir: t.TempDir()})
}

func TestMetadataSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		searches, covers := 0, 0
		a := metadataApp(t, func(r *http.Request) (int, string) {
			switch r.URL.Path {
			case "/v0/search/subjects":
				searches++
				return 200, `{"data":[{"id":7,"name":"Sky"}]}`
			case "/v0/subjects/7":
				return 200, `{"id":7,"name":"Sky","images":{"large":"https://lain.bgm.tv/art"}}`
			case "/v0/episodes":
				return 200, `{"data":[{"type":0,"ep":1,"name":"One"}],"total":1}`
			case "/art":
				covers++
				return 200, "GIF89a"
			}
			return 404, ""
		})
		id, err := a.CreateSeries(ctx, "Sky", domain.SeriesTV)
		if err != nil {
			t.Fatal(err)
		}
		other, err := a.CreateSeries(ctx, "Ocean", domain.SeriesTV)
		if err != nil {
			t.Fatal(err)
		}
		preview, err := a.Subject(ctx, 7)
		if err != nil || preview.SeriesID != 0 || len(preview.Episodes) != 1 || covers != 0 {
			t.Fatal(preview, err)
		}
		m, err := a.Metadata(ctx, id)
		if err != nil || m.SeriesID != 0 {
			t.Fatal(m, err)
		}
		done, total := 0, 0
		n, err := a.SyncMetadata(ctx, func(d, t int) { done, total = d, t })
		if err != nil || n != 1 || done != 2 || total != 2 || covers != 1 || searches != 2 {
			t.Fatal(n, done, total, covers, searches, err)
		}
		path, err := a.SubjectCover(ctx, preview.Subject)
		if err != nil || filepath.Dir(path) != a.d.CoverDir || covers != 1 {
			t.Fatal(path, err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != "GIF89a" {
			t.Fatal(err)
		}
		now := time.Now()
		a.d.Clock = func() time.Time { return now.Add(8 * 24 * time.Hour) }
		if _, err = a.SyncMetadata(ctx, nil); err != nil || searches != 3 {
			t.Fatal(searches, err)
		}
		m, err = a.Metadata(ctx, other)
		if err != nil || m.SeriesID != other || m.Subject.ID != 0 {
			t.Fatal(m, err)
		}
		if err = a.UnlinkSubject(ctx, other); err != nil {
			t.Fatal(err)
		}
		a.d.Clock = func() time.Time { return now.Add(16 * 24 * time.Hour) }
		if _, err = a.SyncMetadata(ctx, nil); err != nil || searches != 3 || covers != 1 {
			t.Fatal(searches, err)
		}
		if err = a.LinkSubject(ctx, id, 7); err != nil {
			t.Fatal(err)
		}
		if err = a.RefreshMetadata(ctx, id); err != nil || searches != 3 {
			t.Fatal(searches, err)
		}
		m, err = a.Metadata(ctx, id)
		if err != nil || m.Origin != domain.OriginManual || m.Subject.ID != 7 {
			t.Fatal(m, err)
		}
	})
}

func TestMetadataInFlight(t *testing.T) {
	ctx := t.Context()
	started, release := make(chan struct{}), make(chan struct{})
	a := metadataApp(t, func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/v0/search/subjects":
			close(started)
			<-release
			return 200, `{"data":[]}`
		case "/v0/subjects/5":
			return 200, `{"id":5,"name":"Sky"}`
		default:
			return 200, `{"data":[]}`
		}
	})
	id, err := a.CreateSeries(ctx, "Sky", domain.SeriesTV)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := a.SyncMetadata(ctx, nil); done <- err }()
	<-started
	err = a.LinkSubject(ctx, id, 5)
	close(release)
	if syncErr := <-done; err != nil || syncErr != nil {
		t.Fatal(err, syncErr)
	}
	m, err := a.Metadata(ctx, id)
	if err != nil || m.Subject.ID != 5 || m.Origin != domain.OriginManual {
		t.Fatal(m, err)
	}
}

func TestMetadataFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		a := metadataApp(t, func(r *http.Request) (int, string) { return 503, "" })
		for _, name := range []string{"A", "B", "C", "D"} {
			if _, err := a.CreateSeries(ctx, name, domain.SeriesTV); err != nil {
				t.Fatal(err)
			}
		}
		done := 0
		n, err := a.SyncMetadata(ctx, func(d, total int) { done = d })
		if n != 0 || done != 3 || domain.CodeOf(err) != domain.CodeUnavailable {
			t.Fatal(n, done, err)
		}
		m, err := a.Metadata(ctx, 1)
		if err != nil || m.SeriesID != 0 {
			t.Fatal(m, err)
		}
	})
}

func TestMetadataOffline(t *testing.T) {
	a := New(Deps{})
	ctx := t.Context()
	_, e1 := a.SearchSubjects(ctx, "x")
	_, e2 := a.Subject(ctx, 1)
	_, e3 := a.SubjectCover(ctx, domain.Subject{})
	_, e4 := a.SyncMetadata(ctx, nil)
	for _, err := range []error{e1, e2, e3, e4, a.LinkSubject(ctx, 1, 2), a.RefreshMetadata(ctx, 1)} {
		if domain.CodeOf(err) != domain.CodeUnsupported {
			t.Fatal(err)
		}
	}
}

func TestMetadataFailureStreakResets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		calls := 0
		a := metadataApp(t, func(r *http.Request) (int, string) {
			calls++
			if calls == 7 {
				return 200, `{"data":[]}`
			}
			return 503, ""
		})
		for _, name := range []string{"A", "B", "C", "D", "E"} {
			if _, err := a.CreateSeries(ctx, name, domain.SeriesTV); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := a.SyncMetadata(ctx, nil); err != nil || calls != 13 {
			t.Fatal(calls, err)
		}
		for id := domain.SeriesID(1); id <= 5; id++ {
			m, err := a.Metadata(ctx, id)
			if err != nil || (m.SeriesID != 0) != (id == 3) {
				t.Fatal(id, m, err)
			}
		}
	})
}

func TestMetadataWithoutPictures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		found, pictures, searches := true, false, 0
		a := metadataApp(t, func(r *http.Request) (int, string) {
			switch r.URL.Path {
			case "/v0/search/subjects":
				if searches++; found {
					return 200, `{"data":[{"id":7,"name":"Sky","name_cn":"天"}]}`
				}
				return 200, `{"data":[]}`
			case "/v0/subjects/7":
				return 200, `{"id":7,"name":"Sky","name_cn":"天","summary":"s","images":{"large":"https://lain.bgm.tv/art"}}`
			case "/v0/episodes":
				return 200, `{"data":[],"total":0}`
			case "/art":
				if pictures {
					return 200, "GIF89a"
				}
			}
			return 503, ""
		})
		id, err := a.CreateSeries(ctx, "Sky", domain.SeriesTV)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := a.SyncMetadata(ctx, nil); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if m, err := a.Metadata(ctx, id); err != nil || m.Subject.Summary != "s" {
			t.Fatal(m, err)
		}
		// The picture is asked for again a day later, by the known id: a
		// search that now finds nothing takes nothing back.
		found, pictures = false, true
		now := time.Now()
		a.d.Clock = func() time.Time { return now.Add(25 * time.Hour) }
		if _, err := a.SyncMetadata(ctx, nil); err != nil || searches != 1 {
			t.Fatal(searches, err)
		}
		card, err := a.SeriesByID(ctx, id)
		if err != nil || card.Series.CoverPath == "" {
			t.Fatal(card, err)
		}
	})
}

func TestMetadataWithoutEpisodes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		up, slow := false, false
		a := metadataApp(t, func(r *http.Request) (int, string) {
			if slow && r.URL.Path == "/v0/episodes" {
				select {
				case <-time.After(53 * time.Second): // as measured
					return 200, `{"data":[{"type":0,"ep":1,"name":"One"},{"type":0,"ep":2,"name":"Two"}],"total":2}`
				case <-r.Context().Done():
					return 503, ""
				}
			}
			switch r.URL.Path {
			case "/v0/subjects/7":
				return 200, `{"id":7,"name":"Sky","images":{"large":"https://lain.bgm.tv/art"}}`
			case "/v0/episodes":
				if up {
					return 200, `{"data":[{"type":0,"ep":1,"name":"One"}],"total":1}`
				}
				<-r.Context().Done()
			case "/art":
				return 200, "GIF89a"
			}
			return 503, ""
		})
		id, err := a.CreateSeries(ctx, "Sky", domain.SeriesTV)
		if err != nil {
			t.Fatal(err)
		}
		check := func(episodes int, complete bool) {
			t.Helper()
			m, err := a.Metadata(ctx, id)
			if err != nil || m.Subject.ID != 7 || m.Origin != domain.OriginManual || len(m.Episodes) != episodes || m.CheckedAt.IsZero() == complete {
				t.Fatal(m, err)
			}
			if card, err := a.SeriesByID(ctx, id); err != nil || card.Series.CoverPath == "" {
				t.Fatal("no cover", err)
			}
		}
		began := time.Now()
		if err = a.LinkSubject(ctx, id, 7); err != nil || time.Since(began) > episodesWait {
			t.Fatal(time.Since(began), err)
		}
		check(0, false)
		up = true
		if _, err = a.SyncMetadata(ctx, nil); err != nil {
			t.Fatal(err)
		}
		check(1, true)
		up = false
		if err = a.RefreshMetadata(ctx, id); err != nil {
			t.Fatal(err)
		}
		check(1, false) // what was known stays
		slow = true
		if _, err = a.SyncMetadata(ctx, nil); err != nil {
			t.Fatal(err)
		}
		check(1, false)
		found := 0
		for range 2 {
			if err = a.CompleteEpisodes(ctx, func() { found++ }); err != nil || found != 1 {
				t.Fatal(found, err)
			}
			check(2, true)
		}
	})
}

func TestRefreshPreservesManualSeasonWithoutFiles(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{2, 1})
	followOK(t, a.LinkSeason(ctx, id, 2, 2))
	followOK(t, a.LinkSeason(ctx, id, 1, 2))
	followOK(t, a.RefreshMetadata(ctx, id))
	expect(t, links(t, a, id), "1:2:manual 2:0:auto")
}

func TestPromoteSplitPartKeepsSiblings(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{3, 1}, [2]int{3, 13})
	followOK(t, a.LinkSeason(ctx, id, 1, 1))
	followOK(t, a.LinkSeason(ctx, id, 3, 3, 4))
	followOK(t, a.LinkSubject(ctx, id, 4)) // title does not name a season
	followOK(t, a.RefreshMetadata(ctx, id))
	expect(t, links(t, a, id), "3:4:manual 1:1:manual 3:3:manual")
	expect(t, titles(t, a, id), "1/1=1-1 3/1=3-1 3/13=4-1")
	followOK(t, a.LinkSubject(ctx, id, 3))
	expect(t, links(t, a, id), "3:3:manual 1:1:manual 3:4:manual")
	m, err := a.Metadata(ctx, id)
	followOK(t, err)
	eps, err := a.Episodes(ctx, id)
	followOK(t, err)
	places := numbering.New(m, eps)
	for _, v := range eps {
		subject, ep, ok := places.SyncTarget(v)
		want := numbering.SeasonOf(v)
		if *v.Episode.Number == 13 {
			want = 4
		}
		if !ok || subject != want || ep != want*100+1 {
			t.Fatalf("local %d: %d/%d, %t", v.Episode.ID, subject, ep, ok)
		}
	}
}

func TestManualMainRefusalSurvivesNewMain(t *testing.T) {
	ctx := t.Context()
	a, _ := seasonApp(t)
	id := addShow(t, a, "星海", [2]int{1, 1}, [2]int{2, 1})
	followOK(t, a.LinkSeason(ctx, id, 1))
	followOK(t, a.LinkSubject(ctx, id, 2))
	followOK(t, a.RefreshMetadata(ctx, id))
	expect(t, links(t, a, id), "2:2:manual 1:0:manual")
}

func TestMatchPartRequiresUniqueNextPart(t *testing.T) {
	first := domain.Subject{ID: 1, Title: "Sky", Episodes: 12, AirDate: "2020-01-01"}
	next := domain.Subject{ID: 2, Title: "Sky Part 2", Episodes: 12, AirDate: "2020-07-01"}
	if id := matchSeason(domain.Series{Title: "Sky"}, 2, 1, []domain.Subject{{ID: 8, Title: "Sky 第二季 前半部分"}}); id != 8 {
		t.Fatalf("failed to identify the first part of season two: %d", id)
	}
	other := next
	other.ID = 3
	if id := matchPart([]domain.Subject{first}, []domain.Subject{next, other}); id != 0 {
		t.Fatalf("picked one of two candidates: %d", id)
	}
	next.Aliases = []string{"Sky Part 3"}
	if id := matchPart([]domain.Subject{first}, []domain.Subject{next}); id != 0 {
		t.Fatalf("ignored contradictory part name: %d", id)
	}
	if id := matchSeason(domain.Series{Title: "Sky"}, 1, 1, []domain.Subject{{ID: 4, Title: "Sky Part 2", Aliases: []string{"Sky"}}}); id != 0 {
		t.Fatalf("matched a later part as the whole season: %d", id)
	}
}

func TestSeasonRefusedBeforeFirstSync(t *testing.T) {
	ctx := t.Context()
	a, b := seasonApp(t)
	b.hidden[5] = true
	id := addShow(t, a, "星海", [2]int{2, 1})
	followOK(t, a.LinkSeason(ctx, id, 1))
	_, err := a.EnsureEpisode(ctx, domain.Episode{SeriesID: id, Number: new(1.0)}, new(1))
	followOK(t, err)
	syncAll(t, a)
	expect(t, links(t, a, id), "0:0:auto 1:0:manual 2:2:auto")
}
