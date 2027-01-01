package app

import (
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/follow"
)

func followPart(t *testing.T, x *followFixture, part domain.SeasonSubject) {
	t.Helper()
	f := x.f
	f.CreatedAt = x.now
	follow.Refresh(&f, domain.Metadata{Subject: part.Subject, Episodes: part.Episodes}, x.now)
	followOK(t, x.db.SaveFollow(t.Context(), f))
}

func TestFollowSplitSeason(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	sid, err := x.db.CreateSeries(ctx, "Sky", domain.SeriesTV)
	followOK(t, err)
	part := pickerSubject()
	part.Subject.Title, part.Subject.Aliases = "Sky 后半", nil
	part.Subject.AirDate, part.Subject.Episodes = "1999-04-01", len(part.Episodes)
	part.Origin, part.CheckedAt = domain.OriginManual, x.now
	m := domain.Metadata{
		SeriesID: sid, Season: 2, Subject: domain.Subject{ID: 6, Title: "Sky 前半", AirDate: "1999-01-01", Episodes: 2},
		Origin: domain.OriginManual, CheckedAt: x.now, More: []domain.SeasonSubject{part},
		Episodes: []domain.SubjectEpisode{
			{ID: 601, Kind: domain.EpisodeRegular, Number: 1, Sort: 11},
			{ID: 602, Kind: domain.EpisodeRegular, Number: 2, Sort: 12},
		},
	}
	_, err = x.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	first, third := releaseFor(1, 0), releaseFor(3, 0)
	first.Title, third.Title = "Sky S02E01", "Sky S02E03"
	x.feed.items = []domain.TorrentRelease{first, third}
	p, err := x.FindDownloadChoices(ctx, part)
	followOK(t, err)
	if len(p.byHash) != 1 || p.byHash[third.Hash].id != 701 {
		t.Fatal(p.byHash)
	}
	got := p.Queued([]domain.Download{{Subject: 7, Title: first.Title}, {Subject: 7, Files: []string{"Sky S02E04.mkv"}}})
	if len(got) != 1 || got[2] != domain.DownloadQueued {
		t.Fatal(got)
	}
	followPart(t, x, part)
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 || x.dl.requests[0].EpisodeID != 701 || x.dl.requests[0].ExpectedHash != third.Hash {
		t.Fatal(x.dl.requests)
	}
	if got := x.dl.requests[0].Target; got != (domain.DownloadTarget{Season: 2, Episode: 3, Number: 1, Whole: 13}) {
		t.Fatal(got)
	}
	// A later change to the first part moves every SxxExx in the second.
	x.dl.list = nil
	m.Subject.Episodes++
	m.Episodes = append(m.Episodes, domain.SubjectEpisode{ID: 603, Kind: domain.EpisodeRegular, Number: 3})
	m.CheckedAt = x.now.Add(time.Minute)
	_, err = x.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	if _, err = x.DownloadEpisode(ctx, p, third.Hash, x.root.Path); domain.CodeOf(err) != domain.CodeConflict || len(x.dl.requests) != 1 {
		t.Fatal(err, x.dl.requests)
	}
}

func TestFollowWrongSeason(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followPart(t, x, pickerSubject())
	wrong, right := releaseFor(1, 2), releaseFor(1, 0)
	wrong.Title, right.Title = "Sky S01E01v2", "Sky S02E01"
	x.feed.items = []domain.TorrentRelease{wrong}
	followOK(t, x.CheckFollow(ctx, 7))
	f := x.record(t)
	if len(x.dl.requests) != 0 || len(f.Unsure) != 0 || f.Episodes[0].State != domain.FollowWaiting {
		t.Fatal(f, x.dl.requests)
	}
	x.feed.items = append(x.feed.items, right)
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 1 || x.dl.requests[0].ExpectedHash != right.Hash || x.dl.requests[0].EpisodeID != 701 {
		t.Fatal(x.dl.requests)
	}
}

func TestFollowEpisodeHandoff(t *testing.T) {
	for _, mode := range []string{"manual", "picker", "legacy", "auto"} {
		t.Run(mode, func(t *testing.T) {
			x := newFollowFixture(t)
			ctx := t.Context()
			x.f.Auto = mode == "auto"
			r := releaseFor(1, 0)
			r.Torrent = "memory://test"
			x.feed.items = []domain.TorrentRelease{r}
			x.d.Releases = followTorrent{x.feed, func() {
				if mode == "legacy" || mode == "auto" {
					x.dl.list = []domain.Download{{Subject: 7, Hash: "old", Title: "Sky S01E01 [720p]", State: domain.DownloadRunning}}
				}
			}}
			followOK(t, x.SaveFollow(ctx, x.f))
			followOK(t, x.CheckFollow(ctx, 7))
			if mode == "auto" {
				if len(x.dl.requests) > 0 || x.record(t).Episodes[0].State == domain.FollowTaken {
					t.Fatal("unexpected auto receipt", x.dl.requests)
				}
				return
			}
			if mode == "picker" {
				f := x.record(t)
				pick := releaseFor(1, 2)
				x.feed.items = []domain.TorrentRelease{pick}
				p, err := x.FindDownloadChoices(ctx, domain.SeasonSubject{Subject: f.Subject, Episodes: followedEpisodes(f)})
				followOK(t, err)
				_, err = x.DownloadEpisode(ctx, p, pick.Hash, x.root.Path)
				followOK(t, err)
				x.dl.list[0].Title, x.dl.list[0].EpisodeID = "", x.dl.requests[0].EpisodeID
			}
			before := len(x.dl.requests)
			err := x.TakeRelease(ctx, 7, 1, r.Hash)
			if mode == "manual" {
				followOK(t, err)
				if len(x.dl.requests) != 1 || x.dl.requests[0].EpisodeID != 1 || x.dl.requests[0].ExpectedHash != r.Hash {
					t.Fatal(x.dl.requests)
				}
			} else if domain.CodeOf(err) != domain.CodeConflict || len(x.dl.requests) != before || x.record(t).Episodes[0].State == domain.FollowTaken {
				t.Fatal(err, x.dl.requests)
			}
		})
	}
}

func TestFollowConflictingLinks(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	part := pickerSubject()
	for _, n := range []int{1, 2} {
		sid, err := x.db.CreateSeries(ctx, "Sky", domain.SeriesTV)
		followOK(t, err)
		_, err = x.SaveMetadata(ctx, domain.Metadata{SeriesID: sid, Season: n, Subject: part.Subject,
			Episodes: part.Episodes, Origin: domain.OriginManual, CheckedAt: x.now}, "", nil)
		followOK(t, err)
	}
	r := releaseFor(1, 0)
	r.Title = "Sky S02E01"
	x.feed.items = []domain.TorrentRelease{r}
	p, err := x.FindDownloadChoices(ctx, part)
	followOK(t, err)
	if len(p.byHash) != 0 || len(p.Releases) != 1 {
		t.Fatal(p.byHash, p.Releases)
	}
	followPart(t, x, part)
	followOK(t, x.CheckFollow(ctx, 7))
	if len(x.dl.requests) != 0 {
		t.Fatal(x.dl.requests)
	}
}

func TestFollowOldOfferWrongSeason(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	followPart(t, x, pickerSubject())
	f := x.record(t)
	wrong := releaseFor(1, 0)
	wrong.Title = "Sky S01E01"
	f.Episodes[0].State = domain.FollowOffered
	f.Episodes[0].Candidates = []domain.TorrentRelease{wrong}
	followOK(t, x.db.SaveFollow(ctx, f))
	for _, queued := range [][]domain.Download{nil, {{Subject: 7, Hash: wrong.Hash, Title: wrong.Title}}} {
		x.dl.list = queued
		if err := x.TakeRelease(ctx, 7, 1, wrong.Hash); domain.CodeOf(err) != domain.CodeConflict || len(x.dl.requests) != 0 || x.record(t).Episodes[0].State == domain.FollowTaken {
			t.Fatal(queued, err, x.dl.requests)
		}
	}
}

// A change to another season need not refresh the followed subject. The
// saved follow, the picker and an in-flight automatic pick must still agree.
func TestFollowRebasesContinuingNumbers(t *testing.T) {
	for _, when := range []string{"before check", "during fetch", "legacy record"} {
		t.Run(when, func(t *testing.T) {
			x := newFollowFixture(t)
			ctx := t.Context()
			part := pickerSubject()
			part.Origin, part.CheckedAt = domain.OriginManual, x.now
			for n := 7; n <= 8; n++ {
				part.Episodes = append(part.Episodes, domain.SubjectEpisode{ID: 700 + n, Kind: domain.EpisodeRegular, Number: float64(n)})
			}
			for i := range part.Episodes {
				part.Episodes[i].Sort = part.Episodes[i].Number
			}
			sid, err := x.db.CreateSeries(ctx, "Sky", domain.SeriesTV)
			followOK(t, err)
			save := func(count int) {
				ok, err := x.SaveMetadata(ctx, domain.Metadata{
					SeriesID: sid, Season: 1, Origin: domain.OriginManual, CheckedAt: x.now,
					Subject: domain.Subject{ID: 6, Title: "Sky", Episodes: count}, More: []domain.SeasonSubject{part},
				}, "", nil)
				followOK(t, err)
				if !ok {
					t.Fatal("season change was not saved")
				}
			}
			save(11)
			x.now = x.now.Add(time.Minute)
			x.feed.items = nil
			followPart(t, x, part)
			followOK(t, x.CheckFollow(ctx, 7))
			manual, auto := releaseFor(19, 2), releaseFor(19, 0)
			manual.Group, manual.Title = "Blue", "[Blue] Sky [19]"
			auto.Title, auto.Torrent = "[Team] Sky [19]", "memory://automatic"
			if when == "legacy record" {
				f := x.record(t)
				for i := range f.Episodes {
					f.Episodes[i].Sort = 11 + f.Episodes[i].Number
				}
				f.Episodes[7].State = domain.FollowOffered
				f.Episodes[7].Candidates = []domain.TorrentRelease{auto}
				followOK(t, x.db.SaveFollow(ctx, f))
			}
			x.App = New(x.d)
			x.now = x.now.Add(time.Minute)
			x.feed.items = []domain.TorrentRelease{manual, auto}
			target := domain.DownloadTarget{Season: 2, Episode: 7, Number: 7, Whole: 19}
			correctAndPick := func() {
				save(12)
				p, err := x.FindDownloadChoices(ctx, part)
				followOK(t, err)
				_, err = x.DownloadEpisode(ctx, p, manual.Hash, x.root.Path)
				followOK(t, err)
				if len(x.dl.requests) != 1 || x.dl.requests[0].EpisodeID != 707 || x.dl.requests[0].Target != target {
					t.Fatal(x.dl.requests)
				}
				x.dl.list[0].EpisodeID = x.dl.requests[0].EpisodeID
			}
			if when == "during fetch" {
				started, resume := make(chan struct{}), make(chan struct{})
				x.d.Releases = followTorrent{x.feed, func() { close(started); <-resume }}
				done := make(chan error, 1)
				go func() { done <- x.CheckFollow(ctx, 7) }()
				select {
				case <-started:
					func() {
						defer func() { close(resume); err = <-done }()
						correctAndPick()
					}()
				case err = <-done:
					t.Fatalf("automatic release never fetched: %v", err)
				}
				if domain.CodeOf(err) != domain.CodeConflict {
					t.Fatalf("stale handoff: %v, requests: %+v", err, x.dl.requests)
				}
			} else {
				correctAndPick()
			}
			if when == "legacy record" {
				// A matching hash can recover a receipt without going through Add.
				x.dl.list = append(x.dl.list, domain.Download{Subject: 7, Hash: auto.Hash})
				if err := x.TakeRelease(ctx, 7, 8, auto.Hash); domain.CodeOf(err) != domain.CodeConflict {
					t.Fatalf("recovered stale offer: %v", err)
				}
				x.dl.list = x.dl.list[:1]
			}
			followOK(t, x.SaveFollow(ctx, x.f))
			followOK(t, x.CheckFollow(ctx, 7))
			f := x.record(t)
			if len(x.dl.requests) != 1 || f.Episodes[6].State != domain.FollowOwned || f.Episodes[7].State != domain.FollowWaiting {
				t.Fatalf("one release occupied two episodes: requests=%+v #7=%+v #8=%+v", x.dl.requests, f.Episodes[6], f.Episodes[7])
			}
			if f.Episodes[6].Sort != 7 || f.Episodes[7].Sort != 8 {
				t.Fatalf("persisted inferred sorts: %g, %g", f.Episodes[6].Sort, f.Episodes[7].Sort)
			}
			x.dl.list = nil
			x.d.Releases = x.feed
			followOK(t, x.CheckFollow(ctx, 7))
			if len(x.dl.requests) != 2 || x.dl.requests[1].EpisodeID != 707 || x.dl.requests[1].Target != target {
				t.Fatalf("picker and follow disagree: %+v", x.dl.requests)
			}
		})
	}
}
