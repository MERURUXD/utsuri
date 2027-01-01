package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/follow"
	"utsuri/internal/library"
	"utsuri/internal/parser"
)

func pickerSubject() domain.SeasonSubject {
	part := domain.SeasonSubject{Subject: domain.Subject{ID: 7, Title: "Sky 第二季", Aliases: []string{"Sky 2"}}, Season: 2}
	for i := 1; i <= 6; i++ {
		part.Episodes = append(part.Episodes, domain.SubjectEpisode{ID: 700 + i, Kind: domain.EpisodeRegular, Number: float64(i), Sort: float64(i + 12), AirDate: "1999-12-30"})
	}
	return part
}

func TestDownloadChoicesSplitTarget(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	sid, err := x.db.CreateSeries(ctx, "Sky", domain.SeriesTV)
	followOK(t, err)
	part := pickerSubject()
	part.Subject.Title, part.Subject.AirDate = "Sky 第二季 后半", "1999-07-01"
	part.CheckedAt, part.Origin = x.now, domain.OriginManual
	for i := range part.Episodes {
		part.Episodes[i].Sort = part.Episodes[i].Number + 18
	}
	r := releaseFor(1, 0)
	r.Title = "[Team] Sky [01]"
	x.feed.items = []domain.TorrentRelease{r}
	m := domain.Metadata{SeriesID: sid, Subject: domain.Subject{ID: 6, Title: "Sky", Episodes: 12},
		Season: 1, Origin: domain.OriginManual, CheckedAt: x.now, More: []domain.SeasonSubject{part}}
	for _, link := range []string{"none", "later only", "both"} {
		if link == "both" {
			m.More = append(m.More, domain.SeasonSubject{Season: 2, Subject: domain.Subject{
				ID: 5, Title: "Sky 第二季 前半", AirDate: "1999-04-01", Episodes: 6,
			}, Origin: domain.OriginManual, CheckedAt: x.now})
		}
		if link != "none" {
			_, err = x.SaveMetadata(ctx, m, "", nil)
			followOK(t, err)
		}
		p, err := x.FindDownloadChoices(ctx, part)
		followOK(t, err)
		x.dl.list = nil
		_, err = x.DownloadEpisode(ctx, p, r.Hash, x.root.Path)
		followOK(t, err)
		req := x.dl.requests[len(x.dl.requests)-1]
		if req.EpisodeID != 701 || link != "both" && req.Target.Episode != 0 ||
			link == "both" && req.Target != (domain.DownloadTarget{Season: 2, Episode: 7, Number: 1, Whole: 19}) {
			t.Errorf("%s: %+v", link, req)
		}
	}
}

func TestDownloadChoices(t *testing.T) {
	x := newFollowFixture(t)
	part := pickerSubject()
	ctx := t.Context()
	x.feed.items = nil
	for i := 6; i > 0; i-- {
		r := releaseFor(i+12, 0)
		r.Group = ""
		x.feed.items = append(x.feed.items, r)
	}
	x.feed.items = append(x.feed.items, domain.TorrentRelease{Hash: "pack", Title: "[Team] Sky [01-06][1080p]"}, domain.TorrentRelease{Hash: "wrong", Title: "[Team] Sky S01E04"})
	p, err := x.FindDownloadChoices(ctx, part)
	followOK(t, err)
	if len(p.Releases) != 8 || len(p.Episodes) != 6 || p.Episodes[0].Number != 1 || x.feed.items[0].Group != "" || x.feed.names[0] != "Sky 第二季" {
		t.Fatal(p, x.feed.names)
	}
	for i, e := range p.Episodes {
		if e.ID != 701+i || len(e.Options) != 1 || e.Options[0].Release.Hash != releaseFor(13+i, 0).Hash || e.Options[0].Version.Group != "Team" {
			t.Fatalf("episode %d: %+v", i+1, e)
		}
	}
	tasks := []domain.Download{
		{Subject: 7, EpisodeID: 701, State: domain.DownloadPaused, Title: "Sky S02E03"},
		{Hash: releaseFor(14, 0).Hash, State: domain.DownloadRunning},
		{Subject: 7, Files: []string{"Sky S02E03.mkv", "Sky S02E04.ass"}, State: domain.DownloadDone},
		{Subject: 7, Title: "Sky S02E04", State: domain.DownloadFailed, RetryAt: x.now},
		{Subject: 7, EpisodeID: 705, State: domain.DownloadFailed},
		{Subject: 8, EpisodeID: 705, State: domain.DownloadRunning},
		{Subject: 7, EpisodeID: 706, State: domain.DownloadFailed, DoneAt: x.now},
	}
	got := p.Queued(tasks)
	for i, want := range []domain.DownloadState{domain.DownloadPaused, domain.DownloadRunning, domain.DownloadDone, domain.DownloadQueued, "", domain.DownloadDone} {
		if got[float64(i+1)] != want {
			t.Errorf("episode %d: got %v, want %v", i+1, got, want)
		}
	}
	for _, hash := range []string{"pack", "wrong", "manual", ""} {
		if _, err := x.DownloadEpisode(ctx, p, hash, x.root.Path); domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Error(hash, err)
		}
	}
	if len(x.dl.requests) != 0 {
		t.Fatal("untrusted row queued")
	}
	// Neither a manual search nor mutations to display rows can retarget
	// the opaque choice the user made.
	h := p.Episodes[4].Options[0].Release.Hash
	p.Episodes[4].Options[0].Release.Title = "wrong"
	x.dl.list = tasks
	_, err = x.DownloadEpisode(ctx, p, h, x.root.Path)
	followOK(t, err)
	if len(x.dl.requests) != 1 || x.dl.requests[0].EpisodeID != 705 || x.dl.requests[0].ExpectedHash != h || x.dl.requests[0].Title == "wrong" {
		t.Fatal(x.dl.requests)
	}
	if _, err := x.DownloadEpisode(ctx, p, h, x.root.Path); domain.CodeOf(err) != domain.CodeConflict {
		t.Error("submitted twice", err)
	}
}

func TestDownloadChoicesRecheck(t *testing.T) {
	for _, op := range []string{"follow", "library", "cancel"} {
		t.Run(op, func(t *testing.T) {
			x := newFollowFixture(t)
			part := pickerSubject()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			x.feed.items[0].Torrent = "memory://test"
			x.d.Releases = followTorrent{x.feed, func() {
				switch op {
				case "cancel":
					cancel()
				case "follow":
					x.dl.list = []domain.Download{{Subject: 7, EpisodeID: 701, Hash: "alternative", State: domain.DownloadQueued}}
				case "library":
					n := 2
					file := library.File{Source: domain.MediaSource{RelPath: "01.mkv", Size: 10, ModTime: x.now}, Hash: "file", Parsed: parser.Result{Title: "Sky", Season: &n, Kind: domain.EpisodeRegular, Episodes: []float64{1}, Confidence: 1}}
					followOK(t, x.db.SaveFiles(ctx, x.root.ID, []library.File{file}))
					cards, err := x.Series(ctx, domain.SeriesQuery{})
					followOK(t, err)
					_, err = x.SaveMetadata(ctx, domain.Metadata{SeriesID: cards[0].Series.ID, Subject: part.Subject, Season: 2, Episodes: part.Episodes, Origin: domain.OriginManual, CheckedAt: x.now}, "", nil)
					followOK(t, err)
				}
			}}
			p, err := x.FindDownloadChoices(ctx, part)
			followOK(t, err)
			_, err = x.DownloadEpisode(ctx, p, x.feed.items[0].Hash, x.root.Path)
			want := domain.CodeConflict
			if op == "cancel" {
				want = domain.CodeCanceled
			}
			if domain.CodeOf(err) != want || len(x.dl.requests) != 0 {
				t.Fatal(err, x.dl.requests)
			}
		})
	}
}

func TestDownloadChoicesAmbiguity(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	part := pickerSubject()
	part.Episodes[0].Sort = 2 // absolute 2 and local 2 refer to different episodes
	part.Episodes[2].ID = part.Episodes[3].ID
	part.Episodes[4].AirDate = x.now.AddDate(0, 0, 7).Format(time.DateOnly)
	part.Episodes = append(part.Episodes, domain.SubjectEpisode{ID: 707, Kind: domain.EpisodeRegular, Number: 6, Sort: 19})
	x.feed.items = nil
	// Even when Refresh collapses the two sixth episodes, their old
	// absolute numbers must keep competing with later local numbers.
	part.Episodes = append(part.Episodes, domain.SubjectEpisode{ID: 718, Kind: domain.EpisodeRegular, Number: 18, Sort: 30})
	for _, n := range []int{2, 3, 4, 5, 6, 18, 19} {
		x.feed.items = append(x.feed.items, domain.TorrentRelease{Group: "Team", Hash: fmt.Sprint(n), Title: fmt.Sprintf("[Team] Sky [%02d]", n)})
	}
	p, err := x.FindDownloadChoices(ctx, part)
	followOK(t, err)
	if len(p.byHash) != 1 || p.byHash["5"].id != 705 || !p.Episodes[2].Upcoming {
		t.Fatal(p.byHash, p.Episodes)
	}
	if _, err := x.DownloadEpisode(ctx, p, "5", x.root.Path); domain.CodeOf(err) != domain.CodeUnavailable {
		t.Fatal(err)
	}
	for _, raw := range []domain.SeasonSubject{
		{Subject: domain.Subject{ID: 99}},
		{Subject: domain.Subject{ID: 7, Kind: domain.SeriesMovie}, Episodes: part.Episodes},
	} {
		p, err = x.FindDownloadChoices(ctx, raw)
		if err != nil || len(p.Episodes) != 0 || len(p.Releases) != 7 {
			t.Fatal("lost raw results", p, err)
		}
	}
	if len(x.dl.requests) > 0 {
		t.Fatal(x.dl.requests)
	}
}

func TestDownloadChoicesOffline(t *testing.T) {
	x := newFollowFixture(t)
	ctx := t.Context()
	part := pickerSubject()
	n := 2
	file := library.File{Source: domain.MediaSource{RelPath: "01.mkv", Size: 10, ModTime: x.now}, Hash: "file", Parsed: parser.Result{Title: "Sky", Season: &n, Kind: domain.EpisodeRegular, Episodes: []float64{1}, Confidence: 1}}
	followOK(t, x.db.SaveFiles(ctx, x.root.ID, []library.File{file}))
	cards, err := x.Series(ctx, domain.SeriesQuery{})
	followOK(t, err)
	_, err = x.SaveMetadata(ctx, domain.Metadata{SeriesID: cards[0].Series.ID, Subject: part.Subject, Season: 2, Episodes: part.Episodes, Origin: domain.OriginManual, CheckedAt: x.now}, "", nil)
	followOK(t, err)
	for _, state := range []domain.FileState{domain.FileReady, domain.FileOffline, domain.FileMissing} {
		if state != domain.FileReady {
			followOK(t, x.db.FinishScan(ctx, x.root.ID, state == domain.FileMissing, nil))
		}
		p, err := x.FindDownloadChoices(ctx, part)
		followOK(t, err)
		if got := p.Episodes[0].File; got != state {
			t.Errorf("got %s, want %s", got, state)
		}
		_, err = x.DownloadEpisode(ctx, p, x.feed.items[0].Hash, x.root.Path)
		if state == domain.FileMissing {
			followOK(t, err)
		} else if domain.CodeOf(err) != domain.CodeConflict {
			t.Error("owned episode was enqueued", state, err)
		}
	}
	if len(x.dl.requests) != 1 {
		t.Fatal(x.dl.requests)
	}
}

func TestDownloadChoicesLatestListing(t *testing.T) {
	for _, change := range []string{"ambiguous", "supplied", "linked", "tied", "delayed", "unrelated"} {
		t.Run(change, func(t *testing.T) {
			x := newFollowFixture(t)
			ctx := t.Context()
			part := pickerSubject()
			part.CheckedAt = x.now
			save := func(rows []domain.SubjectEpisode, at time.Time) {
				followOK(t, x.db.SaveSeenEpisodes(ctx, 7, rows, at))
			}
			if change == "linked" || change == "tied" {
				sid, err := x.db.CreateSeries(ctx, "Sky", domain.SeriesTV)
				followOK(t, err)
				save = func(rows []domain.SubjectEpisode, at time.Time) {
					ok, err := x.SaveMetadata(ctx, domain.Metadata{SeriesID: sid, Season: 2, Subject: part.Subject,
						Origin: domain.OriginManual, Episodes: rows, CheckedAt: at}, "", nil)
					followOK(t, err)
					if !ok {
						t.Fatal("library listing was not saved")
					}
				}
			} else {
				followOK(t, x.db.SaveSeenSubject(ctx, part.Subject, x.now))
			}
			save(part.Episodes, x.now)
			r := releaseFor(13, 0)
			r.Torrent = "memory://test"
			x.feed.items = []domain.TorrentRelease{r}
			x.d.Releases = followTorrent{x.feed, func() {
				rows := pickerSubject().Episodes
				switch change {
				case "tied":
					rows[0].ID = 999
					followOK(t, x.db.SaveSeenSubject(ctx, part.Subject, x.now))
					followOK(t, x.db.SaveSeenEpisodes(ctx, 7, rows, x.now))
					return
				case "delayed":
					rows[0].AirDate = "2000-01-10"
				case "linked":
					rows[0].ID = 999
				case "unrelated":
					rows = append(rows, domain.SubjectEpisode{ID: 707, Kind: domain.EpisodeRegular, Number: 7, Sort: 19})
				default:
					rows = append(rows, domain.SubjectEpisode{ID: 713, Kind: domain.EpisodeRegular, Number: 13, Sort: 25})
				}
				save(rows, x.now.Add(time.Minute))
			}}
			if change == "ambiguous" {
				part.Episodes = nil // page filled the table before Find returned
			}
			p, err := x.FindDownloadChoices(ctx, part)
			followOK(t, err)
			if p.byHash[r.Hash].id != 701 {
				t.Fatal(p.byHash)
			}
			_, err = x.DownloadEpisode(ctx, p, r.Hash, x.root.Path)
			if change == "unrelated" {
				followOK(t, err)
				if len(x.dl.requests) != 1 || x.dl.requests[0].EpisodeID != 701 {
					t.Fatal(x.dl.requests)
				}
				return
			}
			want := domain.CodeConflict
			if change == "delayed" {
				want = domain.CodeUnavailable
			}
			if domain.CodeOf(err) != want || len(x.dl.requests) != 0 || x.feed.calls != 1 {
				t.Fatal(err, x.dl.requests, x.feed.calls)
			}
		})
	}
}

func TestDownloadChoicesLegacyEpisodeNumbers(t *testing.T) {
	x := newFollowFixture(t)
	part := pickerSubject()
	for i := 7; i <= 27; i++ {
		part.Episodes = append(part.Episodes, domain.SubjectEpisode{ID: 700 + i, Kind: domain.EpisodeRegular, Number: float64(i), Sort: float64(i + 12)})
	}
	r := releaseFor(13, 0)
	r.Title = "Sky S02E13 [1080p]"
	x.feed.items = []domain.TorrentRelease{r}
	p, err := x.FindDownloadChoices(t.Context(), part)
	followOK(t, err)
	x.dl.list = []domain.Download{
		{Subject: 7, Title: "Sky S02E13 [720p]", State: domain.DownloadPaused},
		{Subject: 7, Files: []string{"Sky S02E27.mkv", "Sky S01E02.mkv"}, State: domain.DownloadRunning},
		{Subject: 7, Title: "Sky [13]"}, {Subject: 7, Title: "Sky [03] [预告]"},
		{Subject: 8, Title: "Sky S02E04"},
	}
	got := p.Queued(x.dl.List())
	if len(got) != 2 || got[13] != domain.DownloadPaused || got[27] != domain.DownloadRunning {
		t.Fatal(got)
	}
	if _, err = x.DownloadEpisode(t.Context(), p, r.Hash, x.root.Path); domain.CodeOf(err) != domain.CodeConflict || len(x.dl.requests) != 0 {
		t.Fatal(err, x.dl.requests)
	}
}

func TestDownloadTargetRetainsKnownFirstSeasonNumber(t *testing.T) {
	e := domain.FollowEpisode{ID: 101, Number: 1, Sort: 1}
	f := domain.Follow{Subject: domain.Subject{ID: 1, Title: "Sky"}, Episodes: []domain.FollowEpisode{e}}
	s := follow.Season{Number: 1, Whole: map[float64]float64{1: 1}}
	if got := downloadTarget(f, s, e); got.Whole != 1 {
		t.Errorf("lost known series number: %+v", got)
	}
	s.Number, s.Whole = 2, nil
	if got := downloadTarget(f, s, e); got.Whole != 0 {
		t.Error("invented a continuing number without a library link")
	}
}
