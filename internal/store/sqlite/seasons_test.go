package sqlite

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestSeasonsMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	check(t, err)
	for _, name := range []string{"0001_init.sql", "0002_danmaku.sql", "0003_metadata.sql", "0004_downloads.sql", "0005_follows.sql"} {
		script, err := migrations.ReadFile("migrations/" + name)
		check(t, err)
		_, err = db.Exec(string(script))
		check(t, err)
	}
	_, err = db.Exec(`INSERT INTO series(id,title,match_key,created_at,updated_at) VALUES(5,'天','sky',0,0);
INSERT INTO seasons(id,series_id,number) VALUES(3,5,2);
INSERT INTO episodes(id,series_id,season_id,number,origin) VALUES(9,5,3,1,'manual');
INSERT INTO episode_watch(episode_id,watched,count,updated_at) VALUES(9,1,2,7);
INSERT INTO assets(id,size,hash,original_name,match,created_at) VALUES(4,1,'x','a.mkv','manual',0);
INSERT INTO episode_assets VALUES(9,4,0);
INSERT INTO history(asset_id,episode_id,started_at) VALUES(4,9,1);
INSERT INTO series_metadata VALUES(5,2,'manual',10000,'{"Subject":{"ID":2,"Title":"天"},"Episodes":[{"ID":1,"Title":"One"}]}','{"Title":"天","Previous":"Sky"}');
PRAGMA user_version=5`)
	check(t, err)
	check(t, db.Close())

	s := openDB(t, path)
	ctx := t.Context()
	m, err := s.Metadata(ctx, 5)
	check(t, err)
	if m.Subject.ID != 2 || m.Season != 0 || m.Origin != domain.OriginManual || len(m.Episodes) != 1 || len(m.More) != 0 || !m.CheckedAt.Equal(time.Unix(10, 0)) {
		t.Fatalf("%+v", m)
	}
	eps, err := s.Episodes(ctx, 5)
	check(t, err)
	if len(eps) != 1 || !eps[0].Watch.Watched || eps[0].Watch.Count != 2 || eps[0].Episode.Origin != domain.OriginManual || eps[0].Assets[0].Asset.Match != domain.MatchManual {
		t.Fatalf("%+v", eps)
	}
	history, err := s.History(ctx, 0, 0)
	check(t, err)
	if len(history) != 1 {
		t.Fatal(history)
	}
	// Unlinking still gives the title back that was there before.
	_, err = s.SaveMetadata(ctx, domain.Metadata{SeriesID: 5, Origin: domain.OriginManual}, "", nil)
	check(t, err)
	card, err := s.SeriesByID(ctx, 5)
	check(t, err)
	if card.Series.Title != "Sky" {
		t.Fatal(card)
	}
}

func TestSaveSeasons(t *testing.T) {
	s := openDB(t, ":memory:")
	ctx := t.Context()
	id, err := s.CreateSeries(ctx, "Sky", domain.SeriesTV)
	check(t, err)
	at := time.UnixMilli(5000)
	_, err = s.SaveMetadata(ctx, domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: 1, Title: "天", Original: "Sora"}, Origin: domain.OriginAuto, CheckedAt: at}, "cover", nil)
	check(t, err)
	before, err := s.SeriesByID(ctx, id)
	check(t, err)
	old, err := s.Metadata(ctx, id)
	check(t, err)
	m := old
	m.Season = 1
	m.More = []domain.SeasonSubject{{Season: 2, Subject: domain.Subject{ID: 2}, Episodes: []domain.SubjectEpisode{{Title: "Two"}}, Origin: domain.OriginManual, CheckedAt: at}}
	if ok, err := s.SaveSeasons(ctx, m, old); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.SaveSeasons(ctx, old, old); ok || err != nil {
		t.Fatal("replaced a newer choice", err)
	}
	if ok, err := s.SaveMetadata(ctx, old, "", &old); ok || err != nil {
		t.Fatal("replaced a newer choice", err)
	}
	got, err := s.Metadata(ctx, id)
	check(t, err)
	if got.Season != 1 || got.Subject.ID != 1 || len(got.More) != 1 || got.More[0].Episodes[0].Title != "Two" || got.More[0].Origin != domain.OriginManual {
		t.Fatalf("%+v", got)
	}
	after, err := s.SeriesByID(ctx, id)
	check(t, err)
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal(before, after)
	}
	ids, err := s.SeriesOfSubjects(ctx, []int{1, 2, 3})
	check(t, err)
	if len(ids) != 2 || ids[2] != id {
		t.Fatal(ids)
	}
	if _, err = s.SaveSeasons(ctx, domain.Metadata{SeriesID: 99}, domain.Metadata{}); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatal(err)
	}
	_, err = s.db.Exec("DELETE FROM series")
	check(t, err)
	if ids, err = s.SeriesOfSubjects(ctx, []int{1, 2}); err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
}

// Two series that turn out to be the seasons of one keep both subjects.
func TestMergeSeasons(t *testing.T) {
	type link struct {
		season, id int
		origin     domain.Origin
	}
	const auto, manual = domain.OriginAuto, domain.OriginManual
	for _, tc := range []struct {
		name               string
		into, from         link
		intoMore, fromMore []link
		want               link
		wantMore           []link
	}{
		{"seasons", link{0, 1, auto}, link{0, 2, manual}, nil, nil, link{1, 1, auto}, []link{{2, 2, manual}}},
		{"same subject", link{0, 1, manual}, link{0, 1, auto}, nil, nil, link{1, 1, manual}, nil},
		{"manual over auto", link{1, 1, auto}, link{3, 3, auto}, []link{{2, 2, auto}}, []link{{2, 5, manual}}, link{1, 1, auto}, []link{{2, 5, manual}, {3, 3, auto}}},
		{"destination first", link{1, 1, auto}, link{3, 3, auto}, []link{{2, 2, manual}}, []link{{2, 5, manual}}, link{1, 1, auto}, []link{{2, 2, manual}, {3, 3, auto}}},
		{"over nothing found", link{1, 1, auto}, link{2, 2, auto}, []link{{2, 0, auto}}, nil, link{1, 1, auto}, []link{{2, 2, auto}}},
		{"over none wanted", link{1, 1, auto}, link{2, 2, manual}, []link{{2, 0, manual}}, nil, link{1, 1, auto}, []link{{2, 0, manual}}},
		{"nothing wanted at all", link{0, 0, manual}, link{2, 2, manual}, nil, nil, link{0, 0, manual}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openDB(t, ":memory:")
			ctx := t.Context()
			add := func(name string, season int, l link, more []link) domain.SeriesID {
				id, err := s.CreateSeries(ctx, name, domain.SeriesTV)
				check(t, err)
				n := 1.0
				_, err = s.EnsureEpisode(ctx, domain.Episode{SeriesID: id, Kind: domain.EpisodeRegular, Number: &n}, &season)
				check(t, err)
				m := domain.Metadata{SeriesID: id, Season: l.season, Subject: domain.Subject{ID: l.id}, Origin: l.origin, CheckedAt: time.UnixMilli(1)}
				for _, x := range more {
					m.More = append(m.More, domain.SeasonSubject{Season: x.season, Subject: domain.Subject{ID: x.id}, Origin: x.origin, CheckedAt: time.UnixMilli(1)})
				}
				_, err = s.SaveMetadata(ctx, m, "", nil)
				check(t, err)
				return id
			}
			into := add("Sky", 1, tc.into, tc.intoMore)
			from := add("Sky Two", max(2, tc.from.season), tc.from, tc.fromMore)
			check(t, s.MergeSeries(ctx, into, from))
			m, err := s.Metadata(ctx, into)
			check(t, err)
			var more []link
			for _, l := range m.More {
				more = append(more, link{l.Season, l.Subject.ID, l.Origin})
			}
			if (link{m.Season, m.Subject.ID, m.Origin}) != tc.want || fmt.Sprint(more) != fmt.Sprint(tc.wantMore) {
				t.Fatalf("%d/%d/%s %v", m.Season, m.Subject.ID, m.Origin, more)
			}
		})
	}
}
