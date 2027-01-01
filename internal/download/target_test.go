package download

import (
	"context"
	"testing"
	"time"

	"utsuri/internal/app"
	"utsuri/internal/domain"
)

type episodeFeed struct {
	app.Releases
	row  domain.TorrentRelease
	data []byte
}

func (f episodeFeed) Find(context.Context, int, []string) ([]domain.TorrentRelease, error) {
	return []domain.TorrentRelease{f.row}, nil
}

func (f episodeFeed) Torrent(context.Context, string) ([]byte, error) { return f.data, nil }

// Exercise the picker and the manager together, without opening a peer connection.
func chooseContinuing(t *testing.T, m *Manager, data []byte, magnet bool) error {
	t.Helper()
	spec, err := parse(data, "")
	check(t, err)
	row := domain.TorrentRelease{Title: "[Blue] Sky [19]", Hash: spec.InfoHash.HexString(), Group: "Blue"}
	if magnet {
		row.Magnet = "magnet:?xt=urn:btih:" + row.Hash
	} else {
		row.Torrent = "memory://blue"
	}
	m.publish(false)
	a := app.New(app.Deps{Downloads: m, Releases: episodeFeed{row: row, data: data}})
	part := domain.SeasonSubject{Season: 2, Subject: domain.Subject{ID: 7, Title: "Sky 第二季"}, Episodes: []domain.SubjectEpisode{
		{ID: 707, Kind: domain.EpisodeRegular, Number: 7, Sort: 19},
		{ID: 708, Kind: domain.EpisodeRegular, Number: 8, Sort: 20},
	}}
	p, err := a.FindDownloadChoices(t.Context(), part)
	check(t, err)
	if len(p.Episodes) != 2 || len(p.Episodes[0].Options) != 1 || p.Episodes[0].ID != 707 {
		t.Fatal(p.Episodes)
	}
	_, err = a.DownloadEpisode(t.Context(), p, row.Hash, m.opt.Dir)
	return err
}

func TestEpisodeContinuingTarget(t *testing.T) {
	for _, tc := range []struct {
		file   string
		reject bool
	}{
		{"[Blue] Sky S02E08.mkv", true},
		{"Sky S01E07.mkv", true},
		{"Sky 2x08.mkv", true},
		{"Sky S02E07 S02E08.mkv", true},
		{"Sky S02E07 2x07.mkv", false},
		{"Sky S02E07-SP02.mkv", true},
		{"Sky EP8.mkv", true},
		{"Sky - 20 [1080p].mkv", true},
		{"20.mkv", true},
		{"SP07.mkv", true},
		{"[Blue] Sky S02E07.mkv", false},
		{"Sky - 07 [1080p].mkv", false},
		{"Sky - 19 [1080p].mkv", false},
		{"19.mkv", false},
		{"86 Days [1080p].mkv", false},
	} {
		t.Run(tc.file, func(t *testing.T) {
			m := &Manager{opt: options(t)}
			m.opt.Clock = time.Now
			err := chooseContinuing(t, m, encode(t, info(tc.file, []byte("video"))), false)
			if tc.reject {
				rows, readErr := m.opt.Store.LoadDownloads(t.Context())
				check(t, readErr)
				if domain.CodeOf(err) != domain.CodeInvalidArgument || len(m.List()) != 0 || len(rows) != 0 {
					t.Fatalf("unexpected admission: %v, queue=%+v", err, m.List())
				}
			} else {
				check(t, err)
				if len(m.List()) != 1 || m.List()[0].EpisodeID != 707 {
					t.Fatal(m.List())
				}
			}
		})
	}
}

func TestEpisodeContinuingMagnetRestart(t *testing.T) {
	o := options(t)
	o.Clock = time.Now
	queued := &Manager{opt: o}
	data := encode(t, info("Sky S02E08.mkv", []byte("video")))
	check(t, chooseContinuing(t, queued, data, true))
	d := queued.List()[0]
	m := manager(t, o)
	wait(t, m, d.Hash, domain.DownloadFetching)
	spec, err := parse(data, "")
	check(t, err)
	_, tr := client(m)
	check(t, tr.SetInfoBytes(spec.InfoBytes))
	m.signal()
	got := wait(t, m, d.Hash, domain.DownloadFailed)
	if got.Code != domain.CodeInvalidArgument || !got.FailedTransfer() || len(got.Files) != 0 {
		t.Fatal(got)
	}
	missing(t, d.Folder)
}

func TestEpisodeContinuingCachedMetadata(t *testing.T) {
	m := &Manager{opt: options(t)}
	m.opt.Clock = time.Now
	data := encode(t, info("Sky S02E08.mkv", []byte("video")))
	_, err := m.Add(t.Context(), domain.DownloadRequest{Torrent: data, Folder: app.SeriesFolder(m.opt.Dir, "Sky 第二季")})
	check(t, err)
	m.fail(m.tasks[0], conflict())
	if err := chooseContinuing(t, m, data, true); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("accepted cached video: %v", err)
	}
	if got := m.List()[0]; !got.FailedTransfer() || got.EpisodeID != 0 {
		t.Fatal("replaced raw task", got)
	}
}

func TestEpisodeSplitTargetAliases(t *testing.T) {
	var pinned task
	pinned.Title, pinned.EpisodeID = "[Blue] Sky [01]", 701
	pinned.Target = domain.DownloadTarget{Season: 2, Episode: 7, Number: 1, Whole: 19}
	for file, want := range map[string]bool{
		"Sky - 01 [1080p].mkv": true, "Sky S02E07.mkv": true,
		"Sky - 19.mkv": true, "01.mkv": true, "Sky_s2e7v2.MP4": true,
		"Sky S02E01.mkv": false, "Sky S02E08.mkv": false,
		"Sky S01E07.mkv": false, "Sky [02].mkv": false,
	} {
		if got := pinned.acceptsFiles([]string{"Sky S02E08.ass", file}); got != want {
			t.Errorf("%s: accepted=%t", file, got)
		}
	}
}
