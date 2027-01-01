package app

import (
	"os"
	"path/filepath"
	"testing"

	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/numbering"
	"utsuri/internal/parser"
)

func splitDownload(t *testing.T, title, file string) (*followFixture, domain.Metadata, domain.Download) {
	t.Helper()
	ctx := t.Context()
	x := newFollowFixture(t)
	x.d.Scanner = &library.Scanner{Store: x.db, Parse: parser.ParseFolder}
	x.dl.Downloader = &fakeDownloads{}
	part := func(id, offset int, title, date string) domain.SeasonSubject {
		p := domain.SeasonSubject{Season: 2, Origin: domain.OriginManual, CheckedAt: x.now,
			Subject: domain.Subject{ID: id, Title: title, Episodes: 6, AirDate: date}}
		for i := 1; i <= 6; i++ {
			p.Episodes = append(p.Episodes, domain.SubjectEpisode{ID: id*100 + i, Kind: domain.EpisodeRegular,
				Number: float64(i), Sort: float64(i + offset), AirDate: date})
		}
		return p
	}
	dir := filepath.Join(x.root.Path, "Sky")
	followOK(t, os.MkdirAll(dir, 0700))
	followOK(t, os.WriteFile(filepath.Join(dir, "Sky S02E01.mkv"), []byte("front"), 0600))
	scanImport(t, x)
	cards, err := x.Series(ctx, domain.SeriesQuery{})
	followOK(t, err)
	if len(cards) != 1 {
		t.Fatal(cards)
	}
	m := domain.Metadata{SeriesID: cards[0].Series.ID, Season: 1, Origin: domain.OriginManual, CheckedAt: x.now,
		Subject: domain.Subject{ID: 6, Title: "Sky", Episodes: 12},
		More:    []domain.SeasonSubject{part(5, 12, "Sky 第二季 前半", "1999-07-01"), part(7, 18, title, "1999-09-01")}}
	saved, err := x.SaveMetadata(ctx, m, "", nil)
	followOK(t, err)
	if !saved {
		t.Fatal("season links not saved")
	}
	dl := domain.Download{Hash: "blue", Instance: 1, Subject: 7, EpisodeID: 701, Series: title, State: domain.DownloadDone,
		Folder: SeriesFolder(x.root.Path, title), Files: []string{file, "notes.txt"}}
	x.dl.list = []domain.Download{dl}
	followOK(t, os.MkdirAll(dl.Folder, 0700))
	followOK(t, os.WriteFile(filepath.Join(dl.Folder, file), []byte("back"), 0600))
	scanImport(t, x)
	return x, m, dl
}

func scanImport(t *testing.T, x *followFixture) {
	t.Helper()
	r, err := x.Scan(t.Context(), x.root.ID, nil)
	followOK(t, err)
	if r.Offline || len(r.Problems) > 0 {
		t.Fatal(r)
	}
}

func TestImportSplitDownload(t *testing.T) {
	for _, tc := range []struct{ title, file string }{
		{"Sky 第二季", "[Blue] Sky - 01 [1080p].mkv"},
		{"Sky 第二季 后半", "[Blue] Sky S02E07.mkv"},
		{"Sky 第二季 Part 2", "01.mkv"},
		{"Sky 第二季 后半", "[Blue] Sky - 19 [1080p].mkv"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			ctx := t.Context()
			x, m, dl := splitDownload(t, tc.title, tc.file)
			followOK(t, x.ImportDownload(ctx, dl))
			scanImport(t, x)
			followOK(t, x.ImportDownload(ctx, dl)) // retry after losing the manager's acknowledgement
			x.dl.list = nil                        // remove only the download record
			scanImport(t, x)
			cards, err := x.Series(ctx, domain.SeriesQuery{})
			followOK(t, err)
			eps, err := x.Episodes(ctx, m.SeriesID)
			followOK(t, err)
			if len(cards) != 1 || len(eps) != 2 {
				t.Fatalf("%d series, %d episodes in Sky", len(cards), len(eps))
			}
			places := numbering.New(m, eps)
			for i, id := range []int{501, 701} {
				p, ok := places.FindEpisode(eps[i])
				if !ok || p.Doubt || p.Episode.ID != id || len(eps[i].Assets) != 1 ||
					numbering.SeasonOf(eps[i]) != 2 || *eps[i].Episode.Number != float64(1+6*i) {
					t.Fatalf("episode %d: %+v, %d assets", i, p, len(eps[i].Assets))
				}
			}
			path := filepath.Join(dl.Folder, tc.file)
			if got := eps[1].Assets[0]; got.Path != path || got.Asset.Match != domain.MatchAuto {
				t.Fatalf("back part: %s %s", got.Path, got.Asset.Match)
			}
			x.feed.items = []domain.TorrentRelease{releaseFor(19, 0)}
			back := m.More[1]
			p, err := x.FindDownloadChoices(ctx, back)
			followOK(t, err)
			if p.Episodes[0].File != domain.FileReady {
				t.Errorf("picker after rescan: %+v", p.Episodes[0])
			}
			followPart(t, x, back)
			followOK(t, x.CheckFollow(ctx, 7))
			if len(x.dl.requests) != 0 || x.record(t).Episodes[0].State != domain.FollowOwned {
				t.Fatalf("follow queued the imported episode: %+v", x.dl.requests)
			}
			// Only losing the actual file should reopen the gap.
			followOK(t, os.Remove(path))
			scanImport(t, x)
			followOK(t, x.CheckFollow(ctx, 7))
			if len(x.dl.requests) != 1 || x.dl.requests[0].EpisodeID != 701 {
				t.Fatalf("missing episode not requested: %+v", x.dl.requests)
			}
		})
	}
}

func TestImportSplitDownloadUncertain(t *testing.T) {
	for _, reason := range []string{"incomplete part", "two series", "conflicting slot", "replaced task"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			x, m, dl := splitDownload(t, "Sky 第二季 后半", "[Blue] Sky S02E07.mkv")
			switch reason {
			case "incomplete part":
				m.More[0].Subject.Episodes++
				_, err := x.SaveMetadata(ctx, m, "", nil)
				followOK(t, err)
			case "two series":
				id, err := x.CreateSeries(ctx, "Other", domain.SeriesTV)
				followOK(t, err)
				m.SeriesID = id
				_, err = x.SaveMetadata(ctx, m, "", nil)
				followOK(t, err)
			case "conflicting slot":
				season, n, abs := 2, 7.0, 20.0
				_, err := x.EnsureEpisode(ctx, domain.Episode{SeriesID: m.SeriesID, Number: &n, Absolute: &abs}, &season)
				followOK(t, err)
			case "replaced task":
				x.dl.list[0].Instance++
			}
			err := x.ImportDownload(ctx, dl)
			if reason == "replaced task" {
				if domain.CodeOf(err) != domain.CodeInvalidState {
					t.Fatal(err)
				}
			} else {
				followOK(t, err)
			}
			scanImport(t, x)
			v, err := x.AssetByPath(ctx, filepath.Join(dl.Folder, dl.Files[0]))
			followOK(t, err)
			if v.Asset.Match != domain.MatchPending {
				t.Fatalf("uncertain download became %s", v.Asset.Match)
			}
		})
	}
}

func TestImportSplitDownloadKeepsCorrection(t *testing.T) {
	ctx := t.Context()
	x, m, dl := splitDownload(t, "Sky 第二季", "[Blue] Sky - 01 [1080p].mkv")
	v, err := x.AssetByPath(ctx, filepath.Join(dl.Folder, dl.Files[0]))
	followOK(t, err)
	season, n := 2, 3.0
	followOK(t, x.Assign(ctx, v.Asset.ID, domain.Episode{SeriesID: m.SeriesID, Number: &n}, &season))
	followOK(t, x.ImportDownload(ctx, dl))
	scanImport(t, x)
	eps, err := x.db.EpisodesOfAsset(ctx, v.Asset.ID)
	followOK(t, err)
	if len(eps) != 1 || eps[0].SeriesID != m.SeriesID || *eps[0].Number != n || eps[0].Origin != domain.OriginManual {
		t.Fatal(eps)
	}
}

func TestImportSplitDownloadReusesContinuingEpisode(t *testing.T) {
	ctx := t.Context()
	x, m, dl := splitDownload(t, "Sky 第二季 后半", "[Blue] Sky S02E07.mkv")
	// The user's existing episode 19 and season two's seventh are one watch.
	id, err := x.EnsureEpisode(ctx, domain.Episode{SeriesID: m.SeriesID, Number: new(19.0)}, new(2))
	followOK(t, err)
	followOK(t, x.db.SetWatched(ctx, id, true, x.now))
	followOK(t, x.ImportDownload(ctx, dl))
	scanImport(t, x)
	v, err := x.EpisodeByID(ctx, id)
	followOK(t, err)
	if !v.Watch.Watched || len(v.Assets) != 1 || v.Assets[0].Path != filepath.Join(dl.Folder, dl.Files[0]) {
		t.Fatalf("watched episode 19 has %d versions", len(v.Assets))
	}
}
