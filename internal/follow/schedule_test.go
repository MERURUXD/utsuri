package follow

import (
	"fmt"
	"testing"
	"time"

	"utsuri/internal/domain"
)

func TestSchedule(t *testing.T) {
	start := midnight()
	for _, tc := range []struct{ age, delay time.Duration }{
		{-time.Hour, time.Hour}, {0, 30 * time.Minute}, {47 * time.Hour, 30 * time.Minute}, {2 * day, 4 * time.Hour}, {13 * day, 4 * time.Hour}, {14 * day, day},
	} {
		f := followOne()
		f.Episodes[0].AirDate = "2026-04-02"
		f.RefreshedAt = start
		f.CheckedAt = start.Add(tc.age)
		if d := Next(f, f.CheckedAt).Sub(f.CheckedAt); d != tc.delay {
			t.Errorf("age %v delay %v", tc.age, d)
		}
		later := f.CheckedAt.Add(tc.delay + day)
		if Next(f, later).After(later) {
			t.Error("postponed overdue check")
		}
	}
	f := followOne()
	f.RefreshedAt = start
	f.CheckedAt = start
	if d := Next(f, start).Sub(start); d != 4*time.Hour {
		t.Fatal(d)
	}
	f.Episodes[0].AirDate = "2026-04-04"
	f.Episodes = append(f.Episodes, waiting(6))
	if d := Next(f, start).Sub(start); d != 2*day {
		t.Fatal(d)
	}
	f.Episodes = append(f.Episodes, domain.FollowEpisode{Number: 4, State: domain.FollowOffered, AirDate: "2026-04-02"})
	if d := Next(f, start).Sub(start); d != 30*time.Minute {
		t.Fatal(d)
	}
	f.TriedAt = start.Add(2 * time.Hour)
	if d := Next(f, f.TriedAt).Sub(f.TriedAt); d != 30*time.Minute {
		t.Fatal(d)
	}
	f.Subject.ID = 42
	a := Next(f, f.TriedAt)
	if delay := a.Sub(f.TriedAt); delay < 30*time.Minute || delay > 33*time.Minute || !a.Equal(Next(f, f.TriedAt.Add(time.Minute))) {
		t.Fatal(a)
	}
	f.Subject.ID++
	if a.Equal(Next(f, f.TriedAt)) {
		t.Error("subjects have same offset")
	}
	f.Paused = true
	if !Next(f, start).IsZero() {
		t.Error("paused")
	}
	f = domain.Follow{CheckedAt: start, RefreshedAt: start}
	if d := Next(f, start).Sub(start); d != day {
		t.Fatal(d)
	}
}

func TestDatesAndCompletion(t *testing.T) {
	now := midnight()
	e := waiting(1)
	for _, date := range []string{"", "2026-02-29", "not a date"} {
		e.AirDate = date
		if Aired(e, now) || Late(e, now) {
			t.Fatal(date)
		}
	}
	e.AirDate = "2026-04-02"
	if Aired(e, now.Add(-1)) || !Aired(e, now) || Late(e, now.Add(7*day)) || !Late(e, now.Add(7*day+1)) {
		t.Fatal("Japan midnight or late boundary")
	}
	f := domain.Follow{Episodes: []domain.FollowEpisode{e}}
	if !StaleList(f, now) {
		t.Fatal("never read")
	}
	f.RefreshedAt = now
	if StaleList(f, now.Add(day)) || !StaleList(f, now.Add(day+1)) {
		t.Fatal("stale boundary")
	}
	for _, state := range []domain.FollowState{domain.FollowTaken, domain.FollowOwned, domain.FollowSkipped, domain.FollowWaiting, domain.FollowOffered} {
		f.Episodes[0].State = state
		for _, n := range []int{0, 1, 2} {
			f.Subject.Episodes = n
			want := n == 1 && state != domain.FollowWaiting && state != domain.FollowOffered
			if Complete(f, now) != want || Next(f, now).IsZero() != want || Complete(f, now.Add(-1)) {
				t.Errorf("%s, count %d", state, n)
			}
		}
	}
}

func TestRefresh(t *testing.T) {
	f := followOne()
	f.Rule.From = 4
	f.Episodes[0].State = domain.FollowTaken
	f.Episodes[0].Hash = "original"
	f.Episodes[0].Version = 2
	f.Episodes[0].Candidates = []domain.TorrentRelease{torrent("new", "星海 [05v3]")}
	f.Episodes = append(f.Episodes, domain.FollowEpisode{Number: 4, State: domain.FollowSkipped})
	old := f.Episodes
	m := domain.Metadata{Subject: domain.Subject{ID: 42, Title: "星海", Aliases: []string{"Sea"}}, Episodes: []domain.SubjectEpisode{
		{Kind: domain.EpisodeRegular, Number: 5, Sort: 17, Title: "Updated", AirDate: "2026-04-02"},
		{Kind: domain.EpisodeRegular, Number: 1}, {Kind: domain.EpisodeRegular, Number: 4}, {Kind: domain.EpisodeRegular, Number: 6},
		{Kind: domain.EpisodeSpecial, Number: 2}, {Kind: domain.EpisodeOVA, Number: 3},
	}}
	Refresh(&f, m, midnight())
	old[0].Candidates[0].Hash = "changed"
	m.Subject.Aliases[0] = "changed"
	if len(f.Episodes) != 4 || f.Episodes[0].State != domain.FollowEarly || f.Episodes[1].State != domain.FollowSkipped || f.Episodes[3].State != domain.FollowWaiting || f.Subject.Aliases[0] != "Sea" {
		t.Fatal(f)
	}
	e := f.Episodes[2]
	if e.State != domain.FollowTaken || e.Hash != "original" || e.Version != 2 || len(e.Candidates) != 1 || e.Candidates[0].Hash != "new" || e.Title != "Updated" || e.AirDate != "2026-04-02" || e.Sort != 17 {
		t.Fatal(e)
	}
	Refresh(&f, domain.Metadata{}, midnight().Add(day))
	if !f.RefreshedAt.Equal(midnight()) || len(f.Episodes) != 4 {
		t.Fatal(f)
	}
	// Moving the start back wants what was too early, not what the user gave up.
	f.Rule.From = 1
	Limit(&f)
	if f.Episodes[0].State != domain.FollowWaiting || f.Episodes[1].State != domain.FollowSkipped || f.Episodes[2].State != domain.FollowTaken {
		t.Fatal(f)
	}
}

func TestOptions(t *testing.T) {
	m := domain.Metadata{Episodes: []domain.SubjectEpisode{
		{Kind: domain.EpisodeRegular, Number: 1, Sort: 13, AirDate: "2026-04-02"},
		{Kind: domain.EpisodeRegular, Number: 2, Sort: 14, AirDate: "2026-04-09"},
	}}
	rs := []domain.TorrentRelease{torrent("1", "星海 [13][BIG5][720p]"), torrent("2", "星海 [13v2][GB][2160p]"), torrent("3", "星海 [13][GB][1080p]"), torrent("4", "星海 [13]"), torrent("5", "星海 [13]"), torrent("6", "星海")}
	rs[1].Group = "Ａ"
	rs[1].Published = midnight().Add(time.Hour)
	rs[3].Group = ""
	rs[4].Group = "B"
	rs[5].Group = "C"
	o := Options(rs, m, midnight())
	if len(o.Groups) != 2 || o.Aired != 1 || o.Next != 2 {
		t.Fatal(o)
	}
	g := o.Groups[0]
	if g.Name != "A" || g.Latest != 1 || !g.LatestAt.Equal(rs[1].Published) || fmt.Sprint(g.Resolutions) != "[2160p 1080p 720p]" || fmt.Sprint(g.Languages) != "[zh-Hans zh-Hant]" {
		t.Fatal(g)
	}
}

func TestTwoSeasons(t *testing.T) {
	for season := 1; season <= 2; season++ {
		start := midnight().Add(time.Duration(season-1) * 15 * 7 * day)
		now := start.Add(-day)
		m := domain.Metadata{Subject: domain.Subject{ID: season, Episodes: 12}, CheckedAt: now}
		weeks := []int{0, 1, 2, 3, 5, 6, 6, 7, 8, 9, 10, 11}
		for i, w := range weeks {
			date := start.Add(time.Duration(w)*7*day + 9*time.Hour).Format(time.DateOnly)
			m.Episodes = append(m.Episodes, domain.SubjectEpisode{Number: float64(i + 1), Sort: float64((season-1)*12 + i + 1), AirDate: date, Kind: domain.EpisodeRegular})
		}
		f := domain.Follow{Auto: true, Rule: domain.FollowRule{Group: "A"}, CreatedAt: now}
		Refresh(&f, m, now)
		var feed []domain.TorrentRelease
		taken := 0
		for week := 0; week < 12; week++ {
			now = start.Add(time.Duration(week)*7*day + 12*time.Hour)
			if week != 4 && Next(f, now).After(now) {
				t.Fatalf("season %d week %d not due", season, week)
			}
			Refresh(&f, m, now)
			want := 0
			for i, w := range weeks {
				if w != week {
					continue
				}
				r := torrent(fmt.Sprint(i+1), fmt.Sprintf("[A] 星海 - %02d [1080p]", (season-1)*12+i+1))
				r.Published = now
				feed = append(feed, r)
				want++
			}
			if week == 6 {
				r := torrent("fix", fmt.Sprintf("星海 [%02dv2]", (season-1)*12+2))
				r.Published = now
				feed = append(feed, r)
			}
			picks := Match(&f, feed, now)
			if len(picks) != want || len(f.Unsure) != 0 {
				t.Fatalf("season %d week %d: %v unsure %v", season, week, picks, f.Unsure)
			}
			for _, p := range picks {
				taken++
				e := &f.Episodes[taken-1]
				if p.Episode != float64(taken) || e.State != domain.FollowWaiting || p.Release.Hash != fmt.Sprint(taken) {
					t.Fatal(p, e)
				}
				e.Hash, e.Version, e.State = p.Release.Hash, p.Version, domain.FollowTaken
			}
			f.CheckedAt = now
			if week >= 6 {
				e := f.Episodes[1]
				if len(e.Candidates) != 1 || e.Candidates[0].Hash != "fix" || e.Hash != "2" {
					t.Fatal(e)
				}
			}
			if Complete(f, now) != (week == 11) {
				t.Fatal(week)
			}
		}
		if taken != 12 || !Next(f, now).IsZero() {
			t.Fatal(f)
		}
	}
}

func TestUpcoming(t *testing.T) {
	m := domain.Metadata{Subject: domain.Subject{ID: 1, Episodes: 3}, Episodes: []domain.SubjectEpisode{
		{Kind: domain.EpisodeRegular, Number: 1, AirDate: "2026-04-02"}, {Kind: domain.EpisodeRegular, Number: 2, AirDate: "2026-04-09"}, {Kind: domain.EpisodeRegular, Number: 3},
	}}
	for _, tc := range []struct {
		created time.Time
		want    float64
	}{{midnight().Add(-day), 1}, {midnight(), 2}, {midnight().Add(20 * day), 3}} {
		f := domain.Follow{CreatedAt: tc.created, CheckedAt: tc.created, Rule: domain.FollowRule{Group: "A", From: domain.FollowUpcoming}}
		if d := Next(f, tc.created).Sub(tc.created); d != time.Hour {
			t.Errorf("without a list the next look is after %v", d)
		}
		Refresh(&f, m, tc.created.Add(10*day)) // Bangumi may take days to answer
		if f.Rule.From != tc.want {
			t.Errorf("created %v: from %v, want %v", tc.created, f.Rule.From, tc.want)
		}
	}
}

func TestFollowRefreshAmbiguousID(t *testing.T) {
	f := followOne()
	m := domain.Metadata{Episodes: []domain.SubjectEpisode{
		{ID: 10, Kind: domain.EpisodeRegular, Number: 5},
		{ID: 11, Kind: domain.EpisodeRegular, Number: 5},
		{ID: 12, Kind: domain.EpisodeRegular, Number: 6},
	}}
	Refresh(&f, m, midnight())
	if f.Episodes[0].ID != 0 || f.Episodes[1].ID != 12 {
		t.Fatal(f)
	}
}

func TestFollowHandoffRetry(t *testing.T) {
	f := followOne()
	now := midnight()
	f.Episodes[0].AirDate = "2025-04-01"
	f.CheckedAt, f.TriedAt, f.RefreshedAt = now, now, now
	f.Code = domain.CodeUnavailable
	if d := Next(f, now).Sub(now); d != 30*time.Minute {
		t.Fatal("failed handoff delayed", d)
	}
}
