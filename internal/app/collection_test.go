package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"utsuri/internal/domain"
)

// weekly lists n episodes, one a week from first on.
func weekly(first string, n int) []domain.SubjectEpisode {
	at, _ := time.Parse(time.DateOnly, first)
	var out []domain.SubjectEpisode
	for i := range n {
		out = append(out, domain.SubjectEpisode{ID: i + 1, Kind: domain.EpisodeRegular, Number: float64(i + 1), Sort: float64(i + 1), AirDate: at.AddDate(0, 0, 7*i).Format(time.DateOnly)})
	}
	return out
}

func following(list []domain.SubjectEpisode, states ...domain.FollowState) []domain.FollowEpisode {
	var out []domain.FollowEpisode
	for i, e := range list {
		s := domain.FollowWaiting
		if i < len(states) {
			s = states[i]
		}
		out = append(out, domain.FollowEpisode{Number: e.Number, Sort: e.Sort, AirDate: e.AirDate, State: s})
	}
	return out
}

func (x *followFixture) link(t *testing.T, id domain.SeriesID, m domain.Metadata) {
	t.Helper()
	m.SeriesID, m.Origin, m.CheckedAt = id, domain.OriginManual, x.now
	if ok, err := x.SaveMetadata(t.Context(), m, "", nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
}

// see marks the first n regular episodes as watched.
func (x *followFixture) see(t *testing.T, id domain.SeriesID, n int) {
	t.Helper()
	eps, err := x.Episodes(t.Context(), id)
	followOK(t, err)
	for i, v := range eps {
		followOK(t, x.db.SetWatched(t.Context(), v.Episode.ID, i < n, x.now))
	}
}

func (x *followFixture) title(t *testing.T, name string) Title {
	t.Helper()
	list, err := x.Collection(t.Context(), "", domain.SortTitle)
	followOK(t, err)
	i := slices.IndexFunc(list, func(v Title) bool { return v.Card.Series.Title == name })
	if i < 0 {
		t.Fatalf("no %q in %+v", name, list)
	}
	return list[i]
}

func pairs(season, n int) (out [][2]int) {
	for i := range n {
		out = append(out, [2]int{season, i + 1})
	}
	return out
}

// The clock of the fixture stands at 2000-01-01.
func TestCaughtUpIsNotWatchedToTheEnd(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	id := addShow(t, x.App, "Sky", pairs(0, 3)...)
	x.see(t, id, 3)
	if v := x.title(t, "Sky"); v.Stage != domain.FilterWatched || v.Missing != 0 || v.Upcoming != nil {
		t.Errorf("without a list only the library counts: %+v", v)
	}
	list := weekly("1999-12-13", 12) // the fourth airs on January 3rd
	x.link(t, id, domain.Metadata{Subject: domain.Subject{ID: 7, Title: "Sky", Episodes: 12, AirDate: "1999-12-13"}, Episodes: list})
	v := x.title(t, "Sky")
	if v.Stage != domain.FilterWatching || v.Missing != 9 || v.Upcoming == nil || v.Upcoming.Number != 4 {
		t.Errorf("caught up: %+v", v)
	}
	for f, want := range map[domain.SeriesFilter]int{domain.FilterWatched: 0, domain.FilterWatching: 1, domain.FilterUnwatched: 0, domain.FilterAll: 1} {
		cards, err := x.Series(ctx, domain.SeriesQuery{Filter: f, Limit: 5})
		if err != nil || len(cards) != want {
			t.Errorf("%q: %+v, %v", f, cards, err)
		}
	}
	if cards, _ := x.Series(ctx, domain.SeriesQuery{Filter: domain.FilterWatching, Offset: 1}); len(cards) != 0 {
		t.Error("offset", cards)
	}
	// An episode that aired and is not there comes before the next to air.
	x.now = x.now.AddDate(0, 0, 4)
	if v := x.title(t, "Sky"); v.Upcoming != nil || v.Missing != 9 || v.Stage != domain.FilterWatching {
		t.Errorf("behind: %+v", v)
	}
	// Not all of the list is there yet.
	x.link(t, id, domain.Metadata{Subject: domain.Subject{ID: 7, Title: "Sky", Episodes: 12}, Episodes: list[:3]})
	if v := x.title(t, "Sky"); v.Missing != 9 || v.Upcoming != nil {
		t.Errorf("announced: %+v", v)
	}
	x.link(t, id, domain.Metadata{Subject: domain.Subject{ID: 7, Title: "Sky", Episodes: 3}, Episodes: list[:3]})
	if v := x.title(t, "Sky"); v.Stage != domain.FilterWatched {
		t.Errorf("the end: %+v", v)
	}
	x.see(t, id, 0)
	if v := x.title(t, "Sky"); v.Stage != domain.FilterUnwatched || len(v.Ready) != 3 {
		t.Errorf("unwatched: %+v", v)
	}
}

func TestFollowKeepsASeriesOpen(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	id := addShow(t, x.App, "Sky", pairs(0, 2)...)
	x.see(t, id, 2)
	list := weekly("1999-12-01", 4)
	f := x.f
	f.Subject.Episodes, f.Subject.AirDate, f.CreatedAt = 4, "1999-12-01", x.now
	save := func(states ...domain.FollowState) Title {
		t.Helper()
		f.Episodes = following(list, states...)
		followOK(t, x.db.SaveFollow(ctx, f))
		return x.title(t, "Sky")
	}
	// It belongs to the series by its name alone.
	if v := save(domain.FollowOwned, domain.FollowOwned); v.Stage != domain.FilterWatching || v.Follow == nil || v.Missing != 2 || v.AirDate != "1999-12-01" {
		t.Errorf("waiting: %+v", v)
	}
	if v := save(domain.FollowOwned, domain.FollowOwned, domain.FollowTaken, domain.FollowTaken); v.Stage != domain.FilterWatching || v.Follow != nil || v.Missing != 2 {
		t.Errorf("on the way: %+v", v)
	}
	if v := save(domain.FollowOwned, domain.FollowOwned, domain.FollowSkipped, domain.FollowSkipped); v.Stage != domain.FilterWatched || v.Missing != 0 {
		t.Errorf("the rest is not wanted: %+v", v)
	}
	last := following(list, domain.FollowOwned, domain.FollowOwned, domain.FollowSkipped, domain.FollowTaken)
	last[3].Candidates = []domain.TorrentRelease{releaseFor(4, 0)}
	f.Episodes = last
	followOK(t, x.db.SaveFollow(ctx, f))
	if v := x.title(t, "Sky"); v.Follow == nil {
		t.Errorf("a corrected version after the end: %+v", v)
	}
	f.Paused = true
	if v := save(domain.FollowOwned, domain.FollowOwned); v.Stage != domain.FilterWatching || v.Follow == nil || !v.Follow.Paused {
		t.Errorf("paused: %+v", v)
	}
	// An unwatched series that is followed is being watched.
	x.see(t, id, 0)
	if v := x.title(t, "Sky"); v.Stage != domain.FilterWatching || len(v.Ready) != 2 {
		t.Errorf("new episodes: %+v", v)
	}
}

func TestNewestSeasonPlacesASeries(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	long := addShow(t, x.App, "Long", append(pairs(1, 2), [2]int{2, 1})...)
	x.link(t, long, domain.Metadata{
		Subject: domain.Subject{ID: 1, Title: "Long", Episodes: 2, AirDate: "1997-04-05"}, Season: 1, Episodes: weekly("1997-04-05", 2),
		More: []domain.SeasonSubject{{Season: 2, Subject: domain.Subject{ID: 2, Title: "Long 第二季", Episodes: 1, AirDate: "1999-10-02"}, Episodes: weekly("1999-10-02", 1)}},
	})
	short := addShow(t, x.App, "Short", pairs(0, 1)...)
	x.link(t, short, domain.Metadata{Subject: domain.Subject{ID: 3, Title: "Short", AirDate: "1998-07-01"}})
	vague := addShow(t, x.App, "Vague", pairs(0, 1)...)
	x.link(t, vague, domain.Metadata{Subject: domain.Subject{ID: 4, Title: "Vague", AirDate: "1999"}})
	addShow(t, x.App, "Alone", pairs(0, 1)...)
	// Followed, with no file yet; the season of a series that has it already
	// belongs to another subject.
	for _, sub := range []domain.Subject{
		{ID: 8, Title: "New", Original: "Atarashii", AirDate: "2000-01-08", CoverURL: "https://example.com/8.jpg"},
		{ID: 9, Title: "Long 第三季", AirDate: "2000-04-01"},
		{ID: 10, Title: "Long 第二季", AirDate: "1999-10-02"},
	} {
		followOK(t, x.db.SaveFollow(ctx, domain.Follow{Subject: sub, Rule: domain.FollowRule{Group: "Team"}, Root: x.root.Path, CreatedAt: x.now}))
	}
	order := func(text string) []string {
		t.Helper()
		list, err := x.Collection(ctx, text, domain.SortTitle)
		followOK(t, err)
		var out []string
		for _, v := range list {
			out = append(out, fmt.Sprintf("%s %s %v", v.Card.Series.Title, v.AirDate, v.Card.Series.ID != 0))
		}
		return out
	}
	want := []string{"Long 2000-04-01 true", "New 2000-01-08 false", "Long 第二季 1999-10-02 false", "Short 1998-07-01 true", "Alone  true", "Vague  true"}
	if got := order(""); !slices.Equal(got, want) {
		t.Errorf("order %q", got)
	}
	if got := order("atara"); !slices.Equal(got, want[1:2]) {
		t.Errorf("by the original name: %q", got)
	}
	// What belongs to a series of the library stays with it in a search.
	if got := order("第三季"); len(got) != 0 {
		t.Errorf("a follow stands beside its series: %q", got)
	}
	if v := x.title(t, "New"); v.Stage != domain.FilterWatching || v.Follow == nil || v.Follow.Subject.CoverURL == "" {
		t.Errorf("without files: %+v", v)
	}
	if v := x.title(t, "Long"); v.Follow == nil || v.Follow.Subject.ID != 9 {
		t.Errorf("the newest follow: %+v", v.Follow)
	}
}

func TestDoubtCountsAsLittleMissingAsPossible(t *testing.T) {
	x := newFollowFixture(t)
	// 13 of the second season may be its thirteenth or its first.
	id := addShow(t, x.App, "Sky", append(pairs(1, 12), [2]int{2, 13})...)
	x.link(t, id, domain.Metadata{
		Subject: domain.Subject{ID: 1, Title: "Sky", Episodes: 12, AirDate: "1998-01-01"}, Season: 1, Episodes: weekly("1998-01-01", 12),
		More: []domain.SeasonSubject{{Season: 2, Subject: domain.Subject{ID: 2, Episodes: 14, AirDate: "1999-11-20"}, Episodes: weekly("1999-11-20", 14)}},
	})
	x.see(t, id, 13)
	v := x.title(t, "Sky")
	if v.Missing != 13 || v.Upcoming != nil || v.Stage != domain.FilterWatching {
		t.Errorf("%d missing, next %+v, %s", v.Missing, v.Upcoming, v.Stage)
	}
	// Numbers that no subject lists must not make up missing episodes.
	odd := addShow(t, x.App, "Odd", [2]int{0, 101}, [2]int{0, 102})
	x.link(t, odd, domain.Metadata{Subject: domain.Subject{ID: 3, Title: "Odd", Episodes: 2, AirDate: "1998-01-01"}, Episodes: weekly("1998-01-01", 2)})
	x.see(t, odd, 2)
	if v := x.title(t, "Odd"); v.Missing != 0 || v.Stage != domain.FilterWatched {
		t.Errorf("%+v", v)
	}
}

func TestFinishedFollowWithoutFilesLeaves(t *testing.T) {
	x := newFollowFixture(t)
	f := x.f
	f.Subject.Episodes = 1
	f.Episodes = []domain.FollowEpisode{{Number: 1, AirDate: "1999-12-01", State: domain.FollowTaken}}
	followOK(t, x.db.SaveFollow(t.Context(), f))
	x.dl.list = []domain.Download{{Subject: 7}}
	if v := x.title(t, "Sky"); v.Follow == nil {
		t.Error("its download is still there")
	}
	x.dl.list = nil
	if list, err := x.Collection(t.Context(), "", ""); err != nil || len(list) != 0 {
		t.Errorf("%+v, %v", list, err)
	}
}
