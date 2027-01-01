package app

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/follow"
	"utsuri/internal/numbering"
	"utsuri/internal/parser"
)

// FollowStore keeps follows across restarts.
type FollowStore interface {
	LoadFollows(ctx context.Context) ([]domain.Follow, error) // the oldest first
	SaveFollow(ctx context.Context, f domain.Follow) error    // inserts or replaces by Subject.ID
	DeleteFollow(ctx context.Context, subject int) error      // CodeNotFound when absent
}

func offlineFollows() error { return domain.E(domain.CodeUnsupported, "follows", nil) }

func (a *App) FollowsAvailable() bool {
	return a.Catalog != nil && a.DownloadsAvailable() && a.d.Bangumi != nil && a.d.Follows != nil
}

// Follows lists the oldest first.
func (a *App) Follows(ctx context.Context) ([]domain.Follow, error) {
	if !a.FollowsAvailable() {
		return nil, nil
	}
	all, err := a.d.Follows.LoadFollows(ctx)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return all, nil
	}
	me, _, err := a.Account(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		state, err := a.followSyncFor(ctx, me.ID, all[i].Subject.ID)
		if err != nil {
			return nil, err
		}
		state.apply(&all[i])
	}
	return all, nil
}

// FollowComplete says that nothing more is expected.
func (a *App) FollowComplete(f domain.Follow) bool { return follow.Complete(f, a.d.Clock()) }

// FollowWatched reports whether the active strategy skips this episode.
func (a *App) FollowWatched(f domain.Follow, e domain.FollowEpisode) bool {
	return follow.Watched(f, e)
}

// FollowLate says that an episode is overdue.
func (a *App) FollowLate(e domain.FollowEpisode) bool { return follow.Late(e, a.d.Clock()) }

// FollowAired says that an episode has aired.
func (a *App) FollowAired(e domain.FollowEpisode) bool { return follow.Aired(e, a.d.Clock()) }

type followState struct {
	mu       sync.Mutex
	active   map[int]*followWork
	recheck  map[int]bool
	creating map[int]bool
	wake     chan struct{}
	events   []domain.FollowEvent
}

type followWork struct {
	check   bool
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
	deleted bool
}

// Called under mu. Only the runner delivers events, after releasing mu.
func (s *followState) notify(f domain.Follow, kind domain.FollowEventKind, n float64) {
	if s.wake == nil {
		return
	}
	s.events = append(s.events, domain.FollowEvent{Subject: f.Subject.ID, Title: f.Subject.Title, Kind: kind, Episode: n})
	s.signal()
}

// wakeFollows asks the runner to recompute deadlines after a committed
// collection change. It neither starts a check nor cancels an accepted task.
func (a *App) wakeFollows() {
	s := &a.follows
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signal()
}

// Called under mu. Changes coalesce, including while the runner is stopped.
func (s *followState) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (a *App) loadFollow(ctx context.Context, id int) (domain.Follow, error) {
	all, err := a.d.Follows.LoadFollows(ctx)
	if err != nil {
		return domain.Follow{}, err
	}
	for _, f := range all {
		if f.Subject.ID == id {
			return f, nil
		}
	}
	return domain.Follow{}, domain.E(domain.CodeNotFound, "follow", nil)
}

func (a *App) writeFollow(ctx context.Context, f domain.Follow) error {
	if err := a.d.Follows.SaveFollow(ctx, f); err != nil {
		return err
	}
	a.follows.notify(f, domain.FollowChanged, 0)
	return nil
}

func (a *App) editFollow(ctx context.Context, id int, edit func(*domain.Follow) error) error {
	if !a.FollowsAvailable() {
		return offlineFollows()
	}
	s := &a.follows
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := a.loadFollow(ctx, id)
	if err != nil {
		return err
	}
	if err = edit(&f); err != nil {
		return err
	}
	return a.writeFollowEdit(ctx, f)
}

func (a *App) writeFollowEdit(ctx context.Context, f domain.Follow) error {
	if err := a.writeFollow(ctx, f); err != nil {
		return err
	}
	if w := a.follows.active[f.Subject.ID]; w != nil {
		w.cancel()
	}
	return nil
}

func subjectNames(sub domain.Subject) []string {
	return append([]string{sub.Title, sub.Original}, sub.Aliases...)
}

// FollowOptions looks up what the user can choose from.
func (a *App) FollowOptions(ctx context.Context, sub domain.Subject) (domain.FollowOptions, error) {
	if !a.FollowsAvailable() {
		return domain.FollowOptions{}, offlineFollows()
	}
	if sub.ID <= 0 {
		return domain.FollowOptions{}, domain.E(domain.CodeInvalidArgument, "follow subject", nil)
	}
	m, err := a.Subject(ctx, sub.ID)
	if err != nil {
		m.Subject = sub
	}
	items, err := a.FindReleases(ctx, sub.ID, subjectNames(sub))
	if err != nil {
		return domain.FollowOptions{}, err
	}
	now := a.d.Clock()
	var f domain.Follow
	follow.Refresh(&f, m, now)
	var season follow.Season
	if err := a.libraryEpisodes(ctx, &f, false, &season, nil); err != nil {
		return domain.FollowOptions{}, err
	}
	return season.Options(items, f, now), nil
}

func (a *App) followRoot(ctx context.Context, path string, reachable bool) error {
	if a.Catalog == nil || !filepath.IsAbs(path) {
		return domain.E(domain.CodeInvalidArgument, "follow root", nil)
	}
	roots, err := a.Roots(ctx)
	if err != nil {
		return err
	}
	for _, r := range roots {
		rel, err := filepath.Rel(r.Path, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		if reachable {
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				return domain.E(domain.CodeUnavailable, "follow root", err)
			}
		}
		if rel != "." {
			// A subfolder may be a symlink out of the library.
			root, err := os.OpenRoot(r.Path)
			if err != nil {
				if !reachable && errors.Is(err, os.ErrNotExist) {
					return nil
				}
				return domain.E(domain.CodeUnavailable, "follow root", err)
			}
			defer root.Close()
			if _, err = root.Stat(rel); err != nil && (reachable || !errors.Is(err, os.ErrNotExist)) {
				return domain.E(domain.CodeInvalidArgument, "follow folder", err)
			}
		}
		return nil
	}
	return domain.E(domain.CodeInvalidArgument, "follow root", nil)
}

// SaveFollow starts to follow f.Subject, or changes Rule, Strategy, Auto and Root of the
// follow there is; the other fields are ignored then. It asks for a check soon.
func (a *App) SaveFollow(ctx context.Context, f domain.Follow) error {
	if !a.FollowsAvailable() {
		return offlineFollows()
	}
	id := f.Subject.ID
	if id <= 0 || strings.TrimSpace(f.Rule.Group) == "" || (f.Rule.From < 0 && f.Rule.From != domain.FollowUpcoming) || math.IsNaN(f.Rule.From) || math.IsInf(f.Rule.From, 0) {
		return domain.E(domain.CodeInvalidArgument, "follow rule", nil)
	}
	switch f.Mode() {
	case domain.FollowNormal, domain.FollowCollect:
		f.Auto = true
	case domain.FollowNotify:
		f.Auto = false
	default:
		return domain.E(domain.CodeInvalidArgument, "follow strategy", nil)
	}
	if err := a.followRoot(ctx, f.Root, false); err != nil {
		return err
	}
	f.Root = filepath.Clean(f.Root)
	s := &a.follows
	s.mu.Lock()
	old, err := a.loadFollow(ctx, id)
	if err == nil {
		defer s.mu.Unlock()
		for i := range old.Episodes {
			e := &old.Episodes[i]
			e.Candidates = nil
			if e.State == domain.FollowOffered {
				e.State = domain.FollowWaiting
			}
		}
		old.Unsure = nil
		old.CheckRequested = true
		old.Rule, old.Auto, old.Strategy, old.Root = f.Rule, f.Auto, f.Strategy, f.Root
		follow.Limit(&old)
		if err = a.writeFollowEdit(ctx, old); err != nil {
			return err
		}
		// Wake a scheduler that may have read the previous record already.
		s.recheck[id] = true
		return nil
	}
	if domain.CodeOf(err) != domain.CodeNotFound {
		s.mu.Unlock()
		return err
	}
	// Two concurrent saves must not re-create a follow deleted after the first finished.
	if s.creating[id] {
		s.mu.Unlock()
		return domain.E(domain.CodeConflict, "follow creation", nil)
	}
	s.creating[id] = true
	s.mu.Unlock()
	f = domain.Follow{Subject: f.Subject, Rule: f.Rule, Auto: f.Auto, Strategy: f.Strategy, Root: f.Root, CreatedAt: a.d.Clock()}
	if m, err := a.Subject(ctx, id); err == nil && !m.CheckedAt.IsZero() {
		follow.Refresh(&f, m, a.d.Clock())
	}
	err = a.markOwned(ctx, &f, a.Downloads())
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.creating, id)
	if err != nil {
		return err
	}
	if _, err := a.loadFollow(ctx, id); domain.CodeOf(err) != domain.CodeNotFound {
		if err != nil {
			return err
		}
		return domain.E(domain.CodeConflict, "follow created concurrently", nil)
	}
	return a.writeFollow(ctx, f)
}

// DeleteFollow leaves downloads and files alone.
func (a *App) DeleteFollow(ctx context.Context, subject int) error {
	if !a.FollowsAvailable() {
		return offlineFollows()
	}
	s := &a.follows
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := a.d.Follows.DeleteFollow(ctx, subject); err != nil {
		return err
	}
	delete(s.recheck, subject)
	if w := s.active[subject]; w != nil {
		w.deleted = true
		w.cancel()
	}
	s.notify(domain.Follow{Subject: domain.Subject{ID: subject}}, domain.FollowChanged, 0)
	return nil
}

func (a *App) SetFollowPaused(ctx context.Context, subject int, paused bool) error {
	return a.editFollow(ctx, subject, func(f *domain.Follow) error { f.Paused = paused; return nil })
}

func followEpisode(f *domain.Follow, n float64) *domain.FollowEpisode {
	for i := range f.Episodes {
		if f.Episodes[i].Number == n {
			return &f.Episodes[i]
		}
	}
	return nil
}

// SkipFollowEpisode gives up on an episode, or with skip false waits for it again.
func (a *App) SkipFollowEpisode(ctx context.Context, subject int, episode float64, skip bool) error {
	return a.editFollow(ctx, subject, func(f *domain.Follow) error {
		e := followEpisode(f, episode)
		if e == nil {
			return domain.E(domain.CodeNotFound, "follow episode", nil)
		}
		e.State = domain.FollowWaiting
		if skip {
			e.State = domain.FollowSkipped
		}
		e.Hash, e.Version, e.NotifiedVersion, e.Candidates = "", 0, 0, nil
		return nil
	})
}

// followedEpisodes gives numbering what it needs of a follow.
func followedEpisodes(f domain.Follow) []domain.SubjectEpisode {
	out := make([]domain.SubjectEpisode, 0, len(f.Episodes))
	for _, e := range f.Episodes {
		out = append(out, domain.SubjectEpisode{ID: e.ID, Kind: domain.EpisodeRegular, Number: e.Number, Sort: e.Sort, AirDate: e.AirDate})
	}
	return out
}

// withFollowed places the followed subject among those of a series. It is the
// given season of a series that has no link to it, and has no place there when
// that season is another subject's.
func withFollowed(m domain.Metadata, eps []domain.EpisodeView, f domain.Follow, season int) (all domain.Metadata, linked, ok bool) {
	list := followedEpisodes(f)
	if m.Subject.ID == f.Subject.ID {
		m.Subject, m.Episodes = f.Subject, list
		return m, true, true
	}
	taken := m.Subject.ID > 0 && max(1, numbering.Season(m, eps)) == season
	m.More = slices.Clone(m.More)
	for i := range m.More {
		l := &m.More[i]
		if l.Subject.ID == f.Subject.ID {
			l.Subject, l.Episodes = f.Subject, list
			return m, true, true
		}
		taken = taken || l.Subject.ID > 0 && l.Season == season
	}
	if taken {
		return m, false, false
	}
	m.More = append(m.More, domain.SeasonSubject{Season: season, Subject: f.Subject, Episodes: list})
	return m, false, true
}

// markOwned finds the episodes that the library or the downloads have. It also
// learns from the library how the episodes are numbered from the first season
// on, where Bangumi does not tell.
func (a *App) markOwned(ctx context.Context, f *domain.Follow, downloads []domain.Download) error {
	return a.followOwnership(ctx, f, downloads, &follow.Season{})
}

func (a *App) followOwnership(ctx context.Context, f *domain.Follow, downloads []domain.Download, season *follow.Season) error {
	if len(f.Episodes) == 0 {
		season.Number = seasonNamed(f.Subject)
		return nil
	}
	// Ownership is a snapshot, unlike an explicit skip or a download receipt.
	// A removed task or a source confirmed missing by a scan reopens the gap.
	for i := range f.Episodes {
		e := &f.Episodes[i]
		if e.State == domain.FollowOwned || missingReceipt(*f, *e, downloads) {
			e.State, e.Hash, e.Version, e.NotifiedVersion, e.Candidates = domain.FollowWaiting, "", 0, 0, nil
		}
	}
	follow.Limit(f)
	own := func(n float64) {
		if e := followEpisode(f, n); e != nil && (e.State == domain.FollowWaiting || e.State == domain.FollowOffered) {
			e.State, e.Candidates = domain.FollowOwned, nil
		}
	}
	if err := a.libraryEpisodes(ctx, f, f.Rule.Group == "", season, func(n float64, _ domain.FileState) { own(n) }); err != nil {
		return err
	}
	queuedEpisodes(*f, *season, downloads, func(n float64, _ domain.Download) { own(n) })
	return nil
}

func linkedFollowPart(id int, m domain.Metadata, main int) (int, []domain.SubjectEpisode) {
	if m.Subject.ID == id {
		return main, m.Episodes
	}
	for _, part := range m.More {
		if part.Subject.ID == id {
			return part.Season, part.Episodes
		}
	}
	return 0, nil
}

// A subject can belong to several library series. Only use an explicit
// SxxExx when their season and episode placements agree.
func mergeSeason(s *follow.Season, f domain.Follow, m domain.Metadata, eps []domain.EpisodeView, places numbering.Map) {
	n, _ := linkedFollowPart(f.Subject.ID, m, numbering.Season(m, eps))
	if n > 0 {
		if s.Number != 0 && s.Number != n {
			n = -1
		}
		s.Number = n
	}
	if s.Local == nil {
		s.Local = make(map[float64]float64, len(f.Episodes))
	}
	for _, e := range f.Episodes {
		local := places.SeasonNumber(f.Subject.ID, e.ID)
		if e.ID == 0 && len(m.More) == 0 {
			local = e.Number // old follows without remote IDs, one subject
		}
		if prev, ok := s.Local[e.Number]; ok && prev != local {
			local = 0
		}
		s.Local[e.Number] = local
	}
}

// Earlier follows saved inferred numbers in Sort. A change in an earlier
// season can invalidate them even if this subject's own rows did not change.
// Keep a newer remote listing and only restore exact, unambiguous source rows.
func restoreFollowSorts(f *domain.Follow, m domain.Metadata, eps []domain.EpisodeView) {
	if !slices.ContainsFunc(f.Episodes, func(e domain.FollowEpisode) bool {
		return e.ID > 0 && e.Sort > 0 && e.Sort != e.Number
	}) {
		return
	}
	main := numbering.Season(m, eps)
	season, rows := linkedFollowPart(f.Subject.ID, m, main)
	since := f.RefreshedAt.Truncate(time.Millisecond)
	updated := main <= season && !m.CheckedAt.Before(since) || slices.ContainsFunc(m.More, func(part domain.SeasonSubject) bool {
		return part.Season <= season && !part.CheckedAt.Before(since)
	})
	if len(rows) == 0 || !updated {
		return
	}
	byID := make(map[int]*domain.SubjectEpisode, len(rows))
	for i := range rows {
		row := &rows[i]
		if _, seen := byID[row.ID]; seen {
			byID[row.ID] = nil
		} else if row.ID > 0 && row.Kind == domain.EpisodeRegular {
			byID[row.ID] = row
		}
	}
	for i := range f.Episodes {
		e := &f.Episodes[i]
		if e.Sort == 0 || e.Sort == e.Number {
			continue
		}
		if row := byID[e.ID]; row != nil && row.Number == e.Number && (row.Sort == 0 || row.Sort == row.Number) {
			e.Sort = row.Sort
		}
	}
}

// libraryEpisodes also fills continuing numbers for the whole listing.
// The download picker and follows must agree on ownership, including a
// library on a temporarily disconnected disk.
func (a *App) libraryEpisodes(ctx context.Context, f *domain.Follow, preview bool, placement *follow.Season, own func(float64, domain.FileState)) error {
	id := f.Subject.ID
	// RatingSeries enumerates every series linked to this exact subject,
	// including split seasons. A title alone must never suppress a release.
	series, err := a.RatingSeries(ctx, id)
	if err != nil {
		return err
	}
	// Before a rule is chosen the library can still preview continuing
	// numbers for an unlinked season. Configured follows require a real link.
	if preview && len(series) == 0 && seasonNamed(f.Subject) > 1 {
		title := numbering.TrimSeason(f.Subject.Title)
		cards, err := a.Series(ctx, domain.SeriesQuery{Text: title})
		if err != nil {
			return err
		}
		for _, card := range cards {
			if card.Series.Title == title {
				series = append(series, card.Series.ID)
			}
		}
	}
	offline := make(map[domain.RootID]bool)
	if len(series) > 0 && own != nil {
		roots, err := a.Roots(ctx)
		if err != nil {
			return err
		}
		for _, root := range roots {
			offline[root.ID] = !root.Online
		}
	}
	season := seasonNamed(f.Subject)
	whole := map[float64]float64{} // -1 where two series disagree
	for _, sid := range series {
		eps, err := a.Episodes(ctx, sid)
		if err != nil {
			return err
		}
		known, err := a.Metadata(ctx, sid)
		if err != nil {
			return err
		}
		if f.Rule.Group != "" {
			restoreFollowSorts(f, known, eps)
		}
		all, direct, ok := withFollowed(known, eps, *f, season)
		if !ok || !direct && !preview {
			continue
		}
		places := numbering.New(all, eps)
		if direct {
			mergeSeason(placement, *f, all, eps, places)
		}
		for _, e := range f.Episodes {
			if n := places.Whole(id, e.Number); n > 0 {
				if old := whole[e.Number]; old != 0 && old != n {
					n = -1
				}
				whole[e.Number] = n
			}
		}
		if own == nil {
			continue
		}
		for _, v := range eps {
			p, ok := places.FindEpisode(v)
			if !ok || p.Subject != id || p.Doubt {
				continue
			}
			state := domain.FileMissing
			for _, asset := range v.Assets {
				if asset.Path != "" {
					state = domain.FileReady
					break
				}
				if slices.ContainsFunc(asset.Sources, func(src domain.MediaSource) bool { return offline[src.RootID] }) {
					state = domain.FileOffline
				}
			}
			if state != domain.FileMissing {
				own(p.Number, state)
			}
		}
	}
	if placement.Number == 0 {
		placement.Number = season
	}
	placement.Whole = whole
	if preview {
		for i := range f.Episodes {
			e := &f.Episodes[i]
			e.Sort = placement.Sort(*e)
		}
	}
	return nil
}

func queuedEpisodes(f domain.Follow, season follow.Season, downloads []domain.Download, own func(float64, domain.Download)) {
	var places *numbering.Map
	for _, dl := range downloads {
		if dl.Subject != f.Subject.ID || dl.FailedTransfer() {
			continue
		}
		if dl.EpisodeID > 0 {
			for _, ep := range f.Episodes {
				if ep.ID == dl.EpisodeID {
					own(ep.Number, dl)
					break
				}
			}
			continue
		}
		read := func(name string, dirs []string) {
			p := parser.Parse(name, dirs)
			if len(p.Episodes) == 1 {
				if n := season.QueuedNumber(p, f.Episodes); n > 0 {
					own(n, dl)
				}
				return
			}
			if len(p.Episodes) < 2 || p.Kind != domain.EpisodeRegular || p.Confidence < parser.MinConfidence || p.Season != nil && *p.Season != season.Number {
				return
			}
			if places == nil {
				rows := followedEpisodes(f)
				for i := range rows {
					rows[i].Sort = season.Sort(f.Episodes[i])
				}
				m := numbering.New(domain.Metadata{Subject: f.Subject, Season: season.Number, Episodes: rows}, nil)
				places = &m
			}
			var abs float64
			if len(p.Absolute) == 1 {
				abs = p.Absolute[0]
			}
			for _, n := range p.Episodes {
				if p, ok := places.Find(season.Number, n, abs); ok && !p.Doubt && p.Subject == f.Subject.ID {
					own(p.Number, dl)
				}
			}
		}
		read(dl.Title, nil)
		for _, path := range dl.Files {
			if domain.VideoFile(path) {
				name := filepath.Base(path)
				dirs := strings.Split(filepath.ToSlash(filepath.Dir(path)), "/")
				if filepath.Dir(path) == "." {
					dirs = nil
				}
				if parser.Parse(name, nil).Title == "" {
					dirs = append([]string{f.Subject.Title}, dirs...)
				}
				read(name, dirs)
			}
		}
	}
}

// Checks share a result. A manual choice must instead wait and validate its
// candidate against the latest record. Edits can interrupt either operation.
func (a *App) withFollow(ctx context.Context, id int, check bool, run func(context.Context, domain.Follow) error) error {
	if !a.FollowsAvailable() {
		return offlineFollows()
	}
	s := &a.follows
	s.mu.Lock()
	for s.active[id] != nil {
		w := s.active[id]
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return domain.E(domain.CodeCanceled, "follow wait", ctx.Err())
		case <-w.done:
			if check && w.check {
				return w.err
			}
		}
		s.mu.Lock()
	}
	f, err := a.loadFollow(ctx, id)
	if err != nil || check && f.Paused {
		s.mu.Unlock()
		return err
	}
	work, cancel := context.WithCancel(ctx)
	w := &followWork{check: check, cancel: cancel, done: make(chan struct{})}
	s.active[id] = w
	s.mu.Unlock()
	err = run(work, f)
	s.mu.Lock()
	if work.Err() != nil && ctx.Err() == nil && (errors.Is(err, context.Canceled) || domain.CodeOf(err) == domain.CodeCanceled) {
		err = nil
	}
	cancel()
	w.err = err
	delete(s.active, id)
	close(w.done)
	s.mu.Unlock()
	return err
}

func missingReceipt(f domain.Follow, e domain.FollowEpisode, downloads []domain.Download) bool {
	if e.State != domain.FollowTaken {
		return false
	}
	for _, d := range downloads {
		if d.Hash == e.Hash {
			return d.FailedTransfer()
		}
	}
	// Normal follows remember deletions. Collect explicitly requests gaps.
	return f.Mode() == domain.FollowCollect
}

func queuedDownload(list []domain.Download, hash string) *domain.Download {
	for i := range list {
		if hash != "" && list[i].Hash == hash {
			return &list[i]
		}
	}
	return nil
}

// TakeRelease downloads one of the Candidates of an episode, or with episode 0
// one of Unsure.
func (a *App) TakeRelease(ctx context.Context, subject int, episode float64, hash string) error {
	return a.withFollow(ctx, subject, false, func(ctx context.Context, f domain.Follow) error {
		items := f.Unsure
		if episode != 0 {
			e := followEpisode(&f, episode)
			if e == nil {
				return domain.E(domain.CodeNotFound, "follow episode", nil)
			}
			items = e.Candidates
		}
		for _, r := range items {
			if hash != "" && r.Hash == hash {
				p := follow.Pick{Episode: episode, Release: r, Version: parser.Parse(r.Title, nil).Release.Version}
				return a.takeFollow(ctx, f, p, false)
			}
		}
		return domain.E(domain.CodeNotFound, "follow release", nil)
	})
}

// downloadRelease may fetch torrent bytes before calling Add. Check again
// at that boundary, even if the transport ignored the edit's cancellation.
type followDownloader struct {
	Downloader
	app        *App
	root       string
	pick       follow.Pick
	automatic  bool
	suppressed bool
}

func (d *followDownloader) Add(ctx context.Context, r domain.DownloadRequest) (domain.Download, error) {
	current, err := d.app.loadFollow(ctx, r.Subject)
	if err != nil {
		return domain.Download{}, err
	}
	if current.Root != d.root {
		return domain.Download{}, domain.E(domain.CodeCanceled, "follow folder changed", nil)
	}
	if err := d.app.followRoot(ctx, d.root, true); err != nil {
		return domain.Download{}, err
	}
	if d.automatic {
		state, err := d.app.followSync(ctx, r.Subject)
		if err != nil {
			return domain.Download{}, err
		}
		state.apply(&current)
		e := followEpisode(&current, d.pick.Episode)
		if current.Paused || current.SyncPaused || e == nil || follow.Watched(current, *e) || current.Mode() == domain.FollowNotify {
			d.suppressed = true
			return domain.Download{}, domain.E(domain.CodeCanceled, "follow no longer wanted", nil)
		}
	}
	if d.pick.Episode != 0 {
		var season follow.Season
		if err := d.app.followOwnership(ctx, &current, d.List(), &season); err != nil {
			return domain.Download{}, err
		}
		e := followEpisode(&current, d.pick.Episode)
		if e == nil || !season.Targets(d.pick, current.Episodes) {
			return domain.Download{}, domain.E(domain.CodeConflict, "follow episode changed", nil)
		}
		// Only an explicit correction of an existing receipt may bypass
		// the manager's same-episode check. Unassigned choices stay manual.
		correction := !d.automatic && e.State == domain.FollowTaken && d.pick.Version > e.Version
		if !correction {
			if e.State != domain.FollowWaiting && e.State != domain.FollowOffered {
				d.suppressed = d.automatic
				return domain.Download{}, domain.E(domain.CodeConflict, "follow episode already available", nil)
			}
			r.EpisodeID = e.ID
		}
		r.Target = downloadTarget(current, season, *e)
		r.ExpectedHash = d.pick.Release.Hash
	}
	if ctx.Err() != nil {
		return domain.Download{}, domain.E(domain.CodeCanceled, "follow download", ctx.Err())
	}
	return d.Downloader.Add(ctx, r)
}

func (a *App) takeFollow(ctx context.Context, f domain.Follow, p follow.Pick, automatic bool) error {
	id := f.Subject.ID
	hash := p.Release.Hash
	existing := queuedDownload(a.Downloads(), hash)
	if existing == nil {
		if err := a.followRoot(ctx, f.Root, true); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return domain.E(domain.CodeCanceled, "follow download", ctx.Err())
		}
		to := followDownloader{Downloader: a.d.Downloads, app: a, root: f.Root, pick: p, automatic: automatic}
		dl, err := a.downloadRelease(ctx, &to, p.Release, id, f.Subject.Title, f.Root)
		if to.suppressed {
			return nil
		}
		if err != nil {
			if domain.CodeOf(err) != domain.CodeConflict {
				return err
			}
			existing = queuedDownload(a.Downloads(), hash)
			if existing == nil {
				if dl.Hash != hash || hash == "" {
					return err
				}
				existing = &dl
			}
		}
		if dl.Hash != "" {
			hash = dl.Hash
		}
	}
	// Receipt recovery may bypass Add entirely. An old offer must still
	// name this episode, even when the hash is already in the queue.
	if existing != nil && p.Episode != 0 {
		var season follow.Season
		if err := a.libraryEpisodes(ctx, &f, false, &season, nil); err != nil {
			return err
		}
		e := followEpisode(&f, p.Episode)
		if e == nil || existing.Subject > 0 && existing.Subject != id ||
			existing.EpisodeID > 0 && existing.EpisodeID != e.ID || !season.Targets(p, f.Episodes) {
			return domain.E(domain.CodeConflict, "follow receipt changed", nil)
		}
	}
	// Once accepted the receipt must outlive cancellation. Preserve edits
	// made during Add and never apply the receipt to a re-created follow.
	ctx = context.WithoutCancel(ctx)
	s := &a.follows
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[id].deleted {
		return nil
	}
	current, err := a.loadFollow(ctx, id)
	if err != nil {
		return err
	}
	remove := func(r domain.TorrentRelease) bool { return r.Hash == p.Release.Hash }
	current.Unsure = slices.DeleteFunc(current.Unsure, remove)
	for i := range current.Episodes {
		e := &current.Episodes[i]
		if e.Number == p.Episode && p.Episode != 0 && e.State != domain.FollowSkipped {
			e.State, e.Hash, e.Version, e.Candidates = domain.FollowTaken, hash, p.Version, nil
		} else {
			e.Candidates = slices.DeleteFunc(e.Candidates, remove)
			if e.State == domain.FollowOffered && len(e.Candidates) == 0 {
				e.State = domain.FollowWaiting
			}
		}
	}
	if err = a.writeFollow(ctx, current); err != nil {
		return err
	}
	s.notify(current, domain.FollowDownloaded, p.Episode)
	return nil
}

// CheckFollow looks for new episodes now, whatever is due.
func (a *App) CheckFollow(ctx context.Context, subject int) error {
	return a.withFollow(ctx, subject, true, a.checkFollow)
}

func (a *App) checkFollow(ctx context.Context, f domain.Follow) error {
	id := f.Subject.ID
	state, err := a.followSync(ctx, id)
	if err != nil || state.Paused {
		return err
	}
	var m domain.Metadata
	// Older restart records have no episode IDs. Refresh before applying a
	// watched set, never treating season-local numbers as remote IDs.
	needIDs := len(state.Watched) > 0 && f.Mode() == domain.FollowNormal && slices.ContainsFunc(f.Episodes, func(e domain.FollowEpisode) bool { return e.ID == 0 })
	if follow.StaleList(f, a.d.Clock()) || needIDs {
		var err error
		m, err = a.subject(ctx, id, patient) // nobody watches this wait
		if ctx.Err() != nil {
			return domain.E(domain.CodeCanceled, "follow refresh", ctx.Err())
		}
		if err != nil {
			a.d.Logger.Warn("follow refresh", "subject", id, "code", domain.CodeOf(err))
		}
	}
	sub := f.Subject
	if !m.CheckedAt.IsZero() {
		sub = m.Subject
	}
	items, lookupErr := a.FindReleases(ctx, id, subjectNames(sub))
	if ctx.Err() != nil {
		return domain.E(domain.CodeCanceled, "follow lookup", ctx.Err())
	}
	if domain.CodeOf(lookupErr) == domain.CodeCanceled || errors.Is(lookupErr, context.Canceled) {
		return lookupErr
	}
	state, err = a.followSync(ctx, id)
	if err != nil || state.Paused {
		return err
	}
	downloads := a.Downloads()
	picks, err := a.matchFollow(ctx, id, m, items, lookupErr, downloads, state)
	if err != nil {
		return err
	}
	if lookupErr != nil {
		return lookupErr
	}
	var first error
	for _, p := range picks {
		if ctx.Err() != nil {
			return domain.E(domain.CodeCanceled, "follow check", ctx.Err())
		}
		current, err := a.loadFollow(ctx, id)
		if err != nil {
			return err
		}
		state, err = a.followSync(ctx, id)
		if err != nil {
			return err
		}
		state.apply(&current)
		e := followEpisode(&current, p.Episode)
		if current.SyncPaused || current.Paused || current.Mode() != f.Mode() || current.Rule != f.Rule || current.Root != f.Root {
			break
		}
		if e == nil || follow.Watched(current, *e) || e.State != domain.FollowWaiting && e.State != domain.FollowOffered {
			continue
		}
		if err = a.takeFollow(ctx, current, p, true); err == nil {
			continue
		}
		if ctx.Err() != nil || domain.CodeOf(err) == domain.CodeCanceled || errors.Is(err, context.Canceled) {
			return err
		}
		if first == nil {
			first = err
		}
		a.d.Logger.Warn("follow download", "subject", id, "code", domain.CodeOf(err))
		if err = a.followFailed(ctx, id, p.Episode, first); err != nil {
			return err
		}
	}
	return first
}

func (a *App) followFailed(ctx context.Context, id int, n float64, cause error) error {
	a.follows.mu.Lock()
	defer a.follows.mu.Unlock()
	f, err := a.loadFollow(ctx, id)
	if err != nil {
		return err
	}
	if e := followEpisode(&f, n); e != nil && e.State == domain.FollowOffered {
		e.State, e.Candidates = domain.FollowWaiting, nil
	}
	f.Code = domain.CodeOf(cause)
	return a.writeFollow(ctx, f)
}

func (a *App) matchFollow(ctx context.Context, id int, m domain.Metadata, items []domain.TorrentRelease, lookupErr error, downloads []domain.Download, state followSyncState) ([]follow.Pick, error) {
	s := &a.follows
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := a.loadFollow(ctx, id)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || f.Paused {
		return nil, nil
	}
	now := a.d.Clock()
	if !m.CheckedAt.IsZero() {
		follow.Refresh(&f, m, m.CheckedAt)
	}
	delete(s.recheck, id)
	f.CheckRequested = false
	f.TriedAt, f.Code = now, domain.CodeOf(lookupErr)
	if lookupErr != nil {
		a.d.Logger.Warn("follow lookup", "subject", id, "code", f.Code)
		return nil, a.writeFollow(ctx, f)
	}
	f.CheckedAt = now
	var season follow.Season
	if err = a.followOwnership(ctx, &f, downloads, &season); err != nil {
		return nil, err
	}
	offered := map[float64]string{}
	for _, e := range f.Episodes {
		if len(e.Candidates) > 0 {
			offered[e.Number] = e.Candidates[0].Hash
		}
	}
	state.apply(&f)
	// The manager owns retries. Do not re-add a failed hash on every poll,
	// but let a healthy alternative cover the missing episode.
	failed := make(map[string]bool)
	for _, d := range downloads {
		if d.FailedTransfer() {
			failed[d.Hash] = true
		}
	}
	if len(failed) > 0 {
		items = slices.DeleteFunc(slices.Clone(items), func(r domain.TorrentRelease) bool { return failed[r.Hash] })
	}
	picks := season.Match(&f, items, now)
	f.Unsure = slices.DeleteFunc(f.Unsure, func(r domain.TorrentRelease) bool { return queuedDownload(downloads, r.Hash) != nil })
	var notices []float64
	for i := range f.Episodes {
		e := &f.Episodes[i]
		if len(e.Candidates) == 0 || slices.ContainsFunc(picks, func(p follow.Pick) bool { return p.Episode == e.Number }) {
			continue
		}
		best := e.Candidates[0]
		if e.State == domain.FollowTaken {
			version := parser.Parse(best.Title, nil).Release.Version
			if version <= e.NotifiedVersion {
				continue
			}
			e.NotifiedVersion = version
		}
		if offered[e.Number] != best.Hash {
			notices = append(notices, e.Number)
		}
	}
	if err = a.writeFollow(ctx, f); err != nil {
		return nil, err
	}
	for _, n := range notices {
		s.notify(f, domain.FollowOffers, n)
	}
	return picks, nil
}

// RunFollows checks what is due until ctx ends. It tells each, on its own
// goroutine, what happened, also through CheckFollow and TakeRelease. Call it once.
func (a *App) RunFollows(ctx context.Context, each func(domain.FollowEvent)) {
	s := &a.follows
	wake := make(chan struct{}, 1)
	s.mu.Lock()
	s.wake = wake
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.wake = nil; s.events = nil; s.mu.Unlock() }()
	var resume time.Time
	for ctx.Err() == nil {
		s.mu.Lock()
		events := s.events
		s.events = nil
		s.mu.Unlock()
		for _, event := range events {
			if each != nil && ctx.Err() == nil {
				each(event)
			}
		}
		now := a.d.Clock()
		wait := resume.Sub(now)
		if wait <= 0 {
			var id int
			id, wait = a.nextFollow(ctx, now)
			if id != 0 && wait <= 0 {
				err := a.CheckFollow(ctx, id)
				pause := time.Second
				if domain.CodeOf(err) == domain.CodeInternal {
					pause = time.Minute
				}
				resume = a.d.Clock().Add(pause)
				continue
			}
		}
		timer := time.NewTimer(min(wait, 10*time.Minute))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
		case <-timer.C:
			resume = time.Time{}
		}
	}
}

// Recompute deadlines regularly because a monotonic timer may stop while
// the machine sleeps, even though new releases keep arriving.
func (a *App) nextFollow(ctx context.Context, now time.Time) (int, time.Duration) {
	if !a.FollowsAvailable() {
		return 0, 10 * time.Minute
	}
	all, err := a.d.Follows.LoadFollows(ctx)
	if err != nil {
		if ctx.Err() == nil {
			a.d.Logger.Warn("load follows", "code", domain.CodeOf(err))
		}
		return 0, time.Minute
	}
	if len(all) == 0 {
		return 0, 10 * time.Minute
	}
	me, _, err := a.Account(ctx)
	if err != nil {
		if ctx.Err() == nil {
			a.d.Logger.Warn("follow account", "code", domain.CodeOf(err))
		}
		return 0, time.Minute
	}
	s := &a.follows
	downloads := a.Downloads()
	wait := 10 * time.Minute
	var id int
	for _, f := range all {
		if f.Paused {
			continue
		}
		state, err := a.followSyncFor(ctx, me.ID, f.Subject.ID)
		if err != nil {
			a.d.Logger.Warn("follow sync", "subject", f.Subject.ID, "code", domain.CodeOf(err))
			wait = min(wait, time.Minute)
			continue
		}
		if state.Paused {
			continue
		}
		state.apply(&f)
		s.mu.Lock()
		recheck := s.recheck[f.Subject.ID]
		s.mu.Unlock()
		if f.CheckRequested || recheck {
			return f.Subject.ID, 0
		}
		// Completed follows need no network traffic, but their local sources
		// and queued tasks can disappear while the app is closed.
		if follow.Complete(f, now) && slices.ContainsFunc(f.Episodes, func(e domain.FollowEpisode) bool {
			return e.State == domain.FollowOwned || missingReceipt(f, e, downloads)
		}) {
			if err := a.markOwned(ctx, &f, downloads); err != nil {
				a.d.Logger.Warn("follow ownership", "subject", f.Subject.ID, "code", domain.CodeOf(err))
				continue
			}
		}
		next := follow.Next(f, now)
		if !next.IsZero() && next.Sub(now) < wait {
			id, wait = f.Subject.ID, next.Sub(now)
		}
	}
	return id, wait
}
