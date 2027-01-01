package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
	"utsuri/internal/parser"
)

// Releases finds torrents of a series.
type Releases interface {
	// Find looks for the subject itself; names, the best first, only help to
	// find it. Releases that merely look alike are left out.
	Find(ctx context.Context, subject int, names []string) ([]domain.TorrentRelease, error)
	// Search returns whatever carries the text, for the user to judge.
	Search(ctx context.Context, text string) ([]domain.TorrentRelease, error)
	Torrent(ctx context.Context, url string) ([]byte, error)
}

// Downloader runs downloads. Those not finished go on after a restart.
type Downloader interface {
	Add(ctx context.Context, r domain.DownloadRequest) (domain.Download, error) // CodeConflict when it is there already
	List() []domain.Download                                                    // the newest first
	Pause(ctx context.Context, hash string) error
	Resume(ctx context.Context, hash string) error // also after a failure
	Remove(ctx context.Context, hash string, files bool) error
	MarkImported(ctx context.Context, dl domain.Download) error
	SetLimits(l domain.DownloadLimits)
	// Subscribe calls fn, on any goroutine, after a download was added, was
	// removed or changed its state. Progress alone does not count.
	Subscribe(fn func()) (cancel func())
}

func offlineDownloads() error { return domain.E(domain.CodeUnsupported, "downloads", nil) }

func (a *App) DownloadsAvailable() bool { return a.d.Releases != nil && a.d.Downloads != nil }

func (a *App) FindReleases(ctx context.Context, subject int, names []string) ([]domain.TorrentRelease, error) {
	if !a.DownloadsAvailable() {
		return nil, offlineDownloads()
	}
	return a.d.Releases.Find(ctx, subject, names)
}

func (a *App) SearchReleases(ctx context.Context, text string) ([]domain.TorrentRelease, error) {
	if !a.DownloadsAvailable() {
		return nil, offlineDownloads()
	}
	return a.d.Releases.Search(ctx, text)
}

// DownloadRelease puts the release into a folder of its series below root.
func (a *App) DownloadRelease(ctx context.Context, r domain.TorrentRelease, subject int, series, root string) (domain.Download, error) {
	if !a.DownloadsAvailable() {
		return domain.Download{}, offlineDownloads()
	}
	return a.downloadRelease(ctx, a.d.Downloads, r, subject, series, root)
}

func (a *App) downloadRelease(ctx context.Context, to Downloader, r domain.TorrentRelease, subject int, series, root string) (domain.Download, error) {
	req := domain.DownloadRequest{Magnet: r.Magnet, Title: r.Title, Subject: subject, Series: series, Folder: SeriesFolder(root, series)}
	if r.Torrent != "" {
		data, err := a.d.Releases.Torrent(ctx, r.Torrent)
		if err != nil && (r.Magnet == "" || ctx.Err() != nil) {
			return domain.Download{}, err
		}
		if err == nil {
			req.Torrent = data
		}
	}
	return to.Add(ctx, req)
}

// DownloadMagnet takes a link the user has from elsewhere.
func (a *App) DownloadMagnet(ctx context.Context, magnet, root string) (domain.Download, error) {
	if !a.DownloadsAvailable() {
		return domain.Download{}, offlineDownloads()
	}
	return a.d.Downloads.Add(ctx, domain.DownloadRequest{Magnet: strings.TrimSpace(magnet), Folder: filepath.Clean(root)})
}

// Downloads lists the newest first.
func (a *App) Downloads() []domain.Download {
	if !a.DownloadsAvailable() {
		return nil
	}
	return a.d.Downloads.List()
}

func (a *App) PauseDownload(ctx context.Context, hash string) error {
	if !a.DownloadsAvailable() {
		return offlineDownloads()
	}
	return a.d.Downloads.Pause(ctx, hash)
}

func (a *App) ResumeDownload(ctx context.Context, hash string) error {
	if !a.DownloadsAvailable() {
		return offlineDownloads()
	}
	return a.d.Downloads.Resume(ctx, hash)
}

// RemoveDownload forgets a download. Unfinished data always goes, finished
// videos only with files.
func (a *App) RemoveDownload(ctx context.Context, hash string, files bool) error {
	if !a.DownloadsAvailable() {
		return offlineDownloads()
	}
	return a.d.Downloads.Remove(ctx, hash, files)
}

func (a *App) SetDownloadLimits(l domain.DownloadLimits) {
	if a.DownloadsAvailable() {
		a.d.Downloads.SetLimits(l)
	}
}

func (a *App) WatchDownloads(fn func()) (cancel func()) {
	if !a.DownloadsAvailable() {
		return func() {}
	}
	return a.d.Downloads.Subscribe(fn)
}

// A linked subject takes precedence over the name of its download folder.
// Only an unlinked subject still needs the title-based import below.
func (a *App) placeDownloadEpisode(ctx context.Context, dl domain.Download) (bool, error) {
	if dl.Subject <= 0 || dl.EpisodeID <= 0 {
		return false, nil
	}
	// Removal and re-adding the same hash can race a long scan. The
	// manager checks the instance again when acknowledging the import.
	if dl.Instance != 0 {
		current := queuedDownload(a.Downloads(), dl.Hash)
		if current == nil || current.Instance != dl.Instance || current.State != domain.DownloadDone {
			return false, domain.E(domain.CodeInvalidState, "import download", nil)
		}
	}
	i := slices.IndexFunc(dl.Files, domain.VideoFile)
	if i < 0 || !filepath.IsLocal(dl.Files[i]) || slices.ContainsFunc(dl.Files[i+1:], domain.VideoFile) {
		return false, domain.E(domain.CodeInvalidArgument, "download video", nil)
	}
	return a.PlaceDownloadEpisode(ctx, filepath.Join(dl.Folder, dl.Files[i]), dl.Subject, dl.EpisodeID)
}

// ImportDownload is called once a scan has seen a finished download. It tells
// the library which subject the files belong to, as the user chose it, but only
// where nothing else in the library could be meant.
func (a *App) ImportDownload(ctx context.Context, dl domain.Download) error {
	if !a.DownloadsAvailable() {
		return offlineDownloads()
	}
	handled, err := a.placeDownloadEpisode(ctx, dl)
	if err != nil {
		return err
	}
	if handled {
		return a.d.Downloads.MarkImported(ctx, dl)
	}
	if dl.Series != "" {
		for _, f := range dl.Files {
			if err := a.placeDownload(ctx, filepath.Join(dl.Folder, f), dl.Series); err != nil {
				return err
			}
		}
	}
	if dl.Subject > 0 && a.d.Bangumi != nil {
		cards, err := a.Series(ctx, domain.SeriesQuery{})
		if err != nil {
			return err
		}
		for _, card := range cards {
			if err := a.linkDownload(ctx, card.Series.ID, dl); err != nil {
				return err
			}
		}
	}
	return a.d.Downloads.MarkImported(ctx, dl)
}

// placeDownload puts a file the scan was unsure about where the user wanted it.
// Releases often carry the English name while the folder has the Chinese one,
// which a scan rightly takes for a contradiction.
func (a *App) placeDownload(ctx context.Context, path, series string) error {
	v, err := a.AssetByPath(ctx, path)
	if domain.CodeOf(err) == domain.CodeNotFound {
		return nil // a subtitle, a font
	}
	if err != nil || v.Asset.Match != domain.MatchPending {
		return err
	}
	r := parser.Parse(filepath.Base(path), nil)
	if r.Confidence < parser.MinConfidence || len(r.Episodes) != 1 {
		return nil // it is still not clear which episode this is
	}
	title, season := series, r.Season
	if _, n := numbering.SplitSeason(series); n > 0 {
		title, season = numbering.TrimSeason(series), &n
	}
	e := domain.Episode{Kind: r.Kind, Number: &r.Episodes[0], Origin: domain.OriginManual}
	if len(r.Absolute) == 1 {
		e.Absolute = &r.Absolute[0]
	}
	err = a.AssignByTitle(ctx, v.Asset.ID, title, e, season)
	if domain.CodeOf(err) == domain.CodeConflict {
		return nil // two series have this name: the user decides
	}
	return err
}

func (a *App) linkDownload(ctx context.Context, id domain.SeriesID, dl domain.Download) error {
	eps, err := a.Episodes(ctx, id)
	if err != nil {
		return err
	}
	// Seasons of the series that the download has files of, and that others have.
	mine, others := map[int]bool{}, map[int]bool{}
	for _, ep := range eps {
		for _, v := range ep.Assets {
			rel, err := filepath.Rel(dl.Folder, v.Path)
			if v.Path == "" || err != nil || !filepath.IsLocal(rel) {
				others[numbering.SeasonOf(ep)] = true
			} else if slices.Contains(dl.Files, rel) {
				mine[numbering.SeasonOf(ep)] = true
			}
		}
	}
	if len(mine) == 0 {
		return nil
	}
	old, err := a.Metadata(ctx, id)
	if err != nil || refused(old) {
		return err
	}
	if len(others) == 0 && old.Subject.ID == 0 {
		if old.Origin == domain.OriginManual {
			return nil
		}
		_, err = a.linkSubject(ctx, id, dl.Subject, domain.OriginManual, old, eps)
		return err
	}
	return a.linkDownloadSeason(ctx, id, dl, old, eps, mine, others)
}

// linkDownloadSeason leaves the other seasons of the series alone, and does
// nothing unless the whole season came with the download.
func (a *App) linkDownloadSeason(ctx context.Context, id domain.SeriesID, dl domain.Download, old domain.Metadata, eps []domain.EpisodeView, mine, others map[int]bool) error {
	season := 0
	for n := range mine {
		season = n
	}
	if len(mine) != 1 || season < 1 || others[season] {
		return nil
	}
	if _, n := numbering.SplitSeason(dl.Series); n != 0 && n != season {
		return nil
	}
	free := func(m domain.Metadata) bool {
		if refused(m) || m.Subject.ID == dl.Subject || (m.Subject.ID != 0 || m.Season != 0) && numbering.Season(m, eps) == season {
			return false
		}
		return !slices.ContainsFunc(m.More, func(l domain.SeasonSubject) bool {
			return l.Subject.ID == dl.Subject || l.Season == season && (l.Subject.ID != 0 || l.Origin == domain.OriginManual)
		})
	}
	if !free(old) {
		return nil
	}
	l, err := a.seasonSubject(ctx, old, dl.Subject, season, domain.OriginManual)
	if err != nil {
		return err
	}
	return a.editSeasons(ctx, id, func(m *domain.Metadata) bool {
		if !free(*m) {
			return false
		}
		m.More = append(slices.DeleteFunc(m.More, func(k domain.SeasonSubject) bool { return k.Season == season }), l)
		return true
	})
}

// SeriesFolder names the folder of a series below root so that every system
// takes it.
func SeriesFolder(root, series string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return ' '
		}
		return r
	}, series)
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	name = strings.Trim(name, " .")
	if name == "" {
		return filepath.Clean(root)
	}
	return filepath.Join(root, name)
}
