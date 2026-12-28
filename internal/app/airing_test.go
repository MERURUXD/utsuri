package app

import (
	"net/http"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestAiring(t *testing.T) {
	a := metadataApp(t, func(*http.Request) (int, string) { t.Error("asked online"); return 404, "" })
	id := addShow(t, a, "Sky", [2]int{0, 1}, [2]int{0, 2})
	ctx := t.Context()
	if _, ok, err := a.Airing(ctx, id, 7, time.Now()); ok || err != nil {
		t.Fatal("an episode without a list", err)
	}
	m := domain.Metadata{SeriesID: id, Subject: domain.Subject{ID: 7, Title: "Sky"}, Origin: domain.OriginManual, CheckedAt: time.Now(), Episodes: []domain.SubjectEpisode{
		{ID: 71, Kind: domain.EpisodeRegular, Number: 1, Sort: 1, Title: "One", AirDate: "2024-03-04"},
		{ID: 72, Kind: domain.EpisodeRegular, Number: 2, Sort: 2, Title: "Two", AirDate: "2024-03-11"},
		{ID: 73, Kind: domain.EpisodeRegular, Number: 3, Sort: 3, Title: "Three", AirDate: "2024-03-19"},
		{ID: 74, Kind: domain.EpisodeRegular, Number: 4, Sort: 4, Title: "Four", AirDate: "2024-03-19"},
	}}
	if ok, err := a.SaveMetadata(ctx, m, "", nil); !ok || err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		day   string
		title string
		local bool
	}{
		{"2024-03-04", "One", true}, {"2024-03-12", "Two", true}, {"2024-03-18", "Three", false}, {"2024-02-26", "", false}, {"2024-04-01", "", false},
	} {
		// Late in the evening it is still that day.
		day, err := time.ParseInLocation(time.DateTime, c.day+" 23:30:00", time.FixedZone("", -8*3600))
		followOK(t, err)
		e, ok, err := a.Airing(ctx, id, 7, day)
		if err != nil || ok != (c.title != "") || e.Online.Title != c.title || (e.Local != nil) != c.local {
			t.Errorf("%s: %+v %v %v", c.day, e, ok, err)
		}
	}
	if _, ok, _ := a.Airing(ctx, id, 8, time.Date(2024, 3, 4, 0, 0, 0, 0, time.UTC)); ok {
		t.Error("an episode of another subject")
	}

	f := domain.Follow{Episodes: []domain.FollowEpisode{{Number: 1, AirDate: "2024-03-04"}, {Number: 2, AirDate: "2024-03-11"}, {Number: 3}}}
	if e, ok := a.FollowAiring(f, time.Date(2024, 3, 10, 0, 0, 0, 0, time.UTC)); !ok || e.Number != 2 {
		t.Error(e, ok)
	}
	if e, ok := a.FollowAiring(f, time.Date(2024, 3, 20, 0, 0, 0, 0, time.UTC)); ok {
		t.Error(e)
	}
}
