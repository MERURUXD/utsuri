package app

import (
	"testing"
	"time"

	"utsuri/internal/domain"
)

func regularEpisode(id int, n float64, date string) domain.SubjectEpisode {
	return domain.SubjectEpisode{Kind: domain.EpisodeRegular, ID: id, Number: n, AirDate: date}
}

func TestSeasons(t *testing.T) {
	a := New(Deps{Clock: func() time.Time { return time.Date(2026, 7, 3, 15, 0, 0, 0, time.UTC) }})
	m := domain.Metadata{Season: 1, Subject: domain.Subject{ID: 1, Episodes: 2}, Episodes: []domain.SubjectEpisode{regularEpisode(11, 1, ""), regularEpisode(12, 2, "2026-07-04")},
		More: []domain.SeasonSubject{
			{Season: 2, Subject: domain.Subject{ID: 3, AirDate: "2026-07-01"}, Episodes: []domain.SubjectEpisode{regularEpisode(31, 1, "2026-07-05"), regularEpisode(32, 2, "2026-07-06")}},
			{Season: 2, Subject: domain.Subject{ID: 2, AirDate: "2026-06-01"}, Episodes: []domain.SubjectEpisode{regularEpisode(21, 1, ""), regularEpisode(22, 2, "")}},
			{Season: 3, Subject: domain.Subject{ID: 4}, Episodes: []domain.SubjectEpisode{regularEpisode(41, 1, "")}},
		}}
	eps := []domain.EpisodeView{numbered(1, 0, 1), numbered(2, 2, 6), numbered(3, 2, 6), numbered(4, 1, 1)}
	eps[3].Episode.Kind = domain.EpisodeOpening
	got := a.Seasons(eps, m)
	if len(got) != 3 || got[2].Number != 0 || got[2].Episodes[0].Local != &eps[3] || !got[0].Episodes[1].Aired {
		t.Fatal(got)
	}
	g := got[1]
	if len(g.Subjects) != 2 || g.Subjects[0].ID != 2 || len(g.Episodes) != 5 {
		t.Fatal(g)
	}
	for i, r := range g.Episodes {
		if r.Number != float64(min(i+1, 4)) || r.Aired != (i != 2) || i >= 3 && r.Local == nil {
			t.Fatal(i, r)
		}
	}
	if g.Episodes[3].Online.ID != 32 || g.Episodes[4].Online.ID != 0 {
		t.Fatal(g)
	}
}

func TestDoubtDoesNotReplaceOnlineEpisode(t *testing.T) {
	a := New(Deps{})
	m := domain.Metadata{Season: 1, Subject: domain.Subject{ID: 1, Episodes: 1}, Episodes: []domain.SubjectEpisode{regularEpisode(11, 1, "")},
		More: []domain.SeasonSubject{{Season: 2, Subject: domain.Subject{ID: 2, Episodes: 2},
			Episodes: []domain.SubjectEpisode{regularEpisode(21, 1, ""), regularEpisode(22, 2, "")}}}}
	eps := []domain.EpisodeView{numbered(1, 2, 2)}
	if got := EpisodeTitles(eps, m); len(got) != 0 {
		t.Fatalf("overlaid a doubtful title: %v", got)
	}
	got := a.Seasons(eps, m)
	if len(got) != 1 || len(got[0].Episodes) != 3 {
		t.Fatal(got)
	}
	for _, row := range got[0].Episodes {
		if row.Local != nil && row.Online.ID != 0 {
			t.Fatalf("doubtful match: %+v", row)
		}
	}
}
