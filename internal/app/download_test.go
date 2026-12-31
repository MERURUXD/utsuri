package app

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
	"utsuri/internal/library"
	"utsuri/internal/numbering"
	"utsuri/internal/parser"
	"utsuri/internal/store/sqlite"
)

type fakeReleases struct{ err error }

func (f fakeReleases) Find(context.Context, int, []string) ([]domain.TorrentRelease, error) {
	return nil, nil
}
func (f fakeReleases) Search(context.Context, string) ([]domain.TorrentRelease, error) {
	return nil, nil
}
func (f fakeReleases) Torrent(context.Context, string) ([]byte, error) { return []byte("d"), f.err }

type fakeDownloads struct {
	Downloader
	added    domain.DownloadRequest
	imported []string
}

func (f *fakeDownloads) Add(_ context.Context, r domain.DownloadRequest) (domain.Download, error) {
	f.added = r
	return domain.Download{}, nil
}

func (f *fakeDownloads) MarkImported(_ context.Context, dl domain.Download) error {
	f.imported = append(f.imported, dl.Hash)
	return nil
}

func TestDownloadRelease(t *testing.T) {
	dl := &fakeDownloads{}
	r := domain.TorrentRelease{Title: "one", Magnet: "magnet:", Torrent: "https://x"}
	if _, err := New(Deps{}).DownloadRelease(t.Context(), r, 1, "山谷", "/r"); domain.CodeOf(err) != domain.CodeUnsupported {
		t.Fatal(err)
	}
	a := New(Deps{Releases: fakeReleases{}, Downloads: dl})
	if _, err := a.DownloadRelease(t.Context(), r, 1, "山谷", "/r"); err != nil || string(dl.added.Torrent) != "d" || dl.added.Folder != filepath.Join("/r", "山谷") {
		t.Fatal(err, dl.added)
	}
	a = New(Deps{Releases: fakeReleases{domain.E(domain.CodeTimeout, "x", nil)}, Downloads: dl})
	if _, err := a.DownloadRelease(t.Context(), r, 1, "山谷", "/r"); err != nil || dl.added.Torrent != nil || dl.added.Magnet == "" {
		t.Fatal("the magnet did not stand in", err)
	}
	r.Magnet = ""
	if _, err := a.DownloadRelease(t.Context(), r, 1, "山谷", "/r"); domain.CodeOf(err) != domain.CodeTimeout {
		t.Fatal(err)
	}
}

func TestSeriesFolder(t *testing.T) {
	for name, want := range map[string]string{
		"Fate/Zero": "Fate Zero", "..": "", "": "", "a: b?": "a b", "x...": "x", "../../etc": "etc", strings.Repeat("山", 90): strings.Repeat("山", 80),
	} {
		if got := SeriesFolder("/r", name); got != filepath.Join("/r", want) {
			t.Errorf("%q: %q", name, got)
		}
	}
}

func TestImportDownload(t *testing.T) {
	root := t.TempDir()
	put := func(path string) string {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(path), 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.Base(path)
	}
	ctx := t.Context()
	db, err := sqlite.Open(ctx, ":memory:", sqlite.Options{Key: parser.MatchKey})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dl := &fakeDownloads{}
	a := New(Deps{Catalog: db, Store: db, Releases: fakeReleases{}, Downloads: dl, Scanner: &library.Scanner{Store: db, Parse: parser.ParseFolder},
		Bangumi: &bangumi.Client{HTTP: &http.Client{Transport: subjectHTTP(func(r *http.Request) (int, string) {
			if r.URL.Path == "/v0/episodes" {
				return 200, `{"data":[]}`
			}
			return 200, `{"id":7,"name":"另一个名字"}`
		})}}})
	valley := domain.Download{Hash: "a", Subject: 7, Series: "山谷", Folder: filepath.Join(root, "山谷"), Files: []string{put("山谷/[Group] Valley - 01 [1080p].mkv")}}
	sea := domain.Download{Hash: "b", Subject: 7, Series: "海边 第二季", Folder: filepath.Join(root, "海边 第二季"), Files: []string{put("海边 第二季/[Group] Sea - 02 [1080p].mkv"), "note.txt"}}
	put("海边/[Group] 海边 - 01 [1080p].mkv")
	put("other/unclear.mkv")
	r, err := a.AddRoot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Scan(ctx, r.ID, nil); err != nil {
		t.Fatal(err)
	}
	for _, d := range []domain.Download{valley, sea} {
		if err := a.ImportDownload(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := a.SeriesOfSubjects(ctx, []int{7})
	if err != nil || ids[7] == 0 || !slices.Equal(dl.imported, []string{"a", "b"}) {
		t.Fatal(ids, err, dl.imported)
	}
	cards, _ := a.Series(ctx, domain.SeriesQuery{})
	for _, c := range cards {
		m, err := a.Metadata(ctx, c.Series.ID)
		eps, _ := a.Episodes(ctx, c.Series.ID)
		inValley := strings.Contains(eps[0].Assets[0].Path, "山谷")
		if err != nil || (m.Subject.ID == 7) != inValley {
			t.Errorf("%s: subject %d, %v", c.Series.Title, m.Subject.ID, err)
		}
	}
	if len(cards) != 2 {
		t.Fatal(len(cards), "series")
	}
	v, err := a.AssetByPath(ctx, filepath.Join(r.Path, "海边 第二季", sea.Files[0]))
	if err != nil || v.Asset.Match != domain.MatchManual {
		t.Fatal(v, err)
	}
	for _, c := range cards {
		eps, _ := a.Episodes(ctx, c.Series.ID)
		if c.Series.Title == "海边" && (len(eps) != 2 || !slices.ContainsFunc(eps, func(v domain.EpisodeView) bool { return numbering.SeasonOf(v) == 2 && *v.Episode.Number == 2 })) {
			t.Error("second season", eps)
		}
	}
	if left, _ := a.Pending(ctx); len(left) != 1 {
		t.Error("pending", left)
	}
}
