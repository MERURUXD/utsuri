package download

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/metainfo"

	"utsuri/internal/domain"
)

// No engine, tracker, file transfer or sockets. Add only persists the
// queued records and publishes an in-memory snapshot.
func TestEpisodeQueueReceipt(t *testing.T) {
	opts := options(t)
	opts.Clock = time.Now
	m := &Manager{opt: opts}
	ctx := t.Context()
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	req := domain.DownloadRequest{Folder: t.TempDir(), Subject: 42, EpisodeID: 4207, Magnet: "magnet:?xt=urn:btih:" + a, ExpectedHash: b}
	if _, err := m.Add(ctx, req); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatal("hash mismatch accepted", err)
	}
	req.ExpectedHash = a
	dl, err := m.Add(ctx, req)
	check(t, err)
	if dl.EpisodeID != 4207 || dl.Subject != 42 {
		t.Fatal(dl)
	}
	rows, err := opts.Store.LoadDownloads(ctx)
	check(t, err)
	var stored record
	if len(rows) != 1 || json.Unmarshal(rows[0], &stored) != nil || stored.EpisodeID != 4207 {
		t.Fatal("lost receipt on restart")
	}
	m.tasks = []*task{{record: stored}}
	req.Magnet, req.ExpectedHash = "magnet:?xt=urn:btih:"+b, b
	if _, err := m.Add(ctx, req); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatal("second version added", err)
	}
	m.tasks[0].State = domain.DownloadFailed
	m.tasks[0].RetryAt = time.Now()
	if _, err := m.Add(ctx, req); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatal("retry ignored", err)
	}
	m.tasks[0].RetryAt = time.Time{}
	_, err = m.Add(ctx, req)
	check(t, err)
	if err := m.Resume(ctx, a); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatal("failed version resumed over its replacement", err)
	}
}

func TestEpisodeRejectBatchMetadata(t *testing.T) {
	series := info("星海", []byte("ab"))
	series.Length = 0
	series.Files = []metainfo.FileInfo{{Length: 1, Path: []string{"01.mkv"}}, {Length: 1, Path: []string{"02.MP4"}}}
	var pinned, raw task
	pinned.EpisodeID = 4201
	if err := pinned.metadata(&series); err == nil || len(pinned.Files) != 0 {
		t.Fatal("accepted multiple videos", err)
	}
	check(t, raw.metadata(&series))
	series.Files[1].Path[0] = "01.ass"
	check(t, pinned.metadata(&series))
	series.Files[0].Path[0] = "readme.txt"
	if err := pinned.metadata(&series); err == nil {
		t.Fatal("accepted metadata without a video")
	}
}

func TestEpisodeVideoIdentity(t *testing.T) {
	o := options(t)
	o.Clock = time.Now
	for _, tc := range []struct {
		title, video string
		reject       bool
	}{
		{"Sky S02E01", "S01E02.mkv", true},
		{"Sky S02E01", "S02E03.mkv", true},
		{"Sky S02E01", "SP01.mkv", true},
		{"Sky S02E01", "Sky_s01e01v2.MP4", true},
		{"Sky S02E01", "Sky_s2e1v2.MKV", false},
		{"Sky S02E01", "13.mkv", false},
		{"Sky [13]", "Sky S02E01.mkv", false},
		{"Sky S02E01 (13)", "Sky - 13.mkv", false},
		{"Sky S02E01", "Sky [S02E01] [S02E03].mkv", false},
		{"Sky S02E01", "episode.mkv", false},
	} {
		m := &Manager{opt: o}
		data := encode(t, info(tc.video, []byte("video")))
		spec, err := parse(data, "")
		check(t, err)
		req := domain.DownloadRequest{
			Title: tc.title, Folder: o.Dir, EpisodeID: 701, Subject: 7, Torrent: data, ExpectedHash: spec.InfoHash.HexString(),
		}
		_, err = m.Add(t.Context(), req)
		if !tc.reject {
			check(t, err)
			continue
		}
		if domain.CodeOf(err) != domain.CodeInvalidArgument || len(m.tasks) != 0 {
			t.Errorf("%q accepted %q: %v", tc.title, tc.video, err)
			continue
		}
		// A raw download is allowed, but a later episode choice must
		// recheck its cached metadata even when given only a magnet.
		req.EpisodeID = 0
		_, err = m.Add(t.Context(), req)
		check(t, err)
		m.fail(m.tasks[0], conflict())
		req.EpisodeID, req.Torrent, req.Magnet = 701, nil, "magnet:?xt=urn:btih:"+req.ExpectedHash
		if _, err = m.Add(t.Context(), req); domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Errorf("accepted cached %q: %v", tc.video, err)
		}
	}
}

func TestEpisodeMagnetChecksVideoBeforeStorage(t *testing.T) {
	i := info("Sky S02E01", []byte("ab"))
	i.Length = 0
	i.Files = []metainfo.FileInfo{{Length: 1, Path: []string{"S02E01.ass"}}, {Length: 1, Path: []string{"S02E03.mkv"}}}
	spec, err := parse(encode(t, i), "")
	check(t, err)
	h := spec.InfoHash.HexString()
	folder := filepath.Join(t.TempDir(), "target")
	m := manager(t, options(t))
	_, err = m.Add(t.Context(), domain.DownloadRequest{
		Title: i.Name, Subject: 7, EpisodeID: 701, Folder: folder, ExpectedHash: h, Magnet: "magnet:?xt=urn:btih:" + h,
	})
	check(t, err)
	wait(t, m, h, domain.DownloadFetching)
	_, tr := client(m)
	check(t, tr.SetInfoBytes(spec.InfoBytes))
	m.signal()
	if got := wait(t, m, h, domain.DownloadFailed); got.Code != domain.CodeInvalidArgument || !got.FailedTransfer() {
		t.Fatal(got)
	}
	missing(t, folder)
}
