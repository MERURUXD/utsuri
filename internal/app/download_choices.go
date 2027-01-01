package app

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/follow"
	"utsuri/internal/numbering"
)

// DownloadChoices keeps the published list for manual inspection. Only a
// subject-scoped Find, never a free-text search, may populate the picker.
type DownloadChoices struct {
	Releases []domain.TorrentRelease
	Episodes []DownloadEpisode

	season    follow.Season
	listing   domain.Follow
	part      domain.SeasonSubject   // immutable fallback before library numbering
	conflicts []domain.FollowEpisode // competing Sort values collapsed by Refresh
	byHash    map[string]episodeMatch
}

type DownloadEpisode struct {
	ID       int // Bangumi episode
	Number   float64
	File     domain.FileState
	Upcoming bool
	Options  []DownloadOption // newest correction first within each version
}

type DownloadOption struct {
	Version domain.DownloadVersion
	Release domain.TorrentRelease
}

type episodeMatch struct {
	release domain.TorrentRelease
	id      int
	number  float64
}

// DownloadGroup supplies a display fallback without changing the provider
// fields used for automatic follows.
func DownloadGroup(r domain.TorrentRelease) string { return follow.ReleaseGroup(r) }

func SameDownloadGroup(a, b string) bool { return follow.SameGroup(a, b) }

func (a *App) FindDownloadChoices(ctx context.Context, part domain.SeasonSubject) (*DownloadChoices, error) {
	sub := part.Subject
	if sub.ID <= 0 {
		return nil, domain.E(domain.CodeInvalidArgument, "download subject", nil)
	}
	rows, err := a.FindReleases(ctx, sub.ID, subjectNames(sub))
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, domain.E(domain.CodeCanceled, "download choices", err)
	}
	p := &DownloadChoices{Releases: slices.Clone(rows), byHash: make(map[string]episodeMatch)}
	if len(rows) == 0 || sub.Kind == domain.SeriesMovie {
		return p, nil
	}
	// A listed subject may finish loading its episode table while Find is
	// in flight. Stay offline here; the page owns that metadata request.
	if len(part.Episodes) == 0 && a.Catalog != nil {
		seen, _, err := a.SeenSubject(ctx, sub.ID)
		if err != nil {
			return nil, err
		}
		if seen.Subject.ID == sub.ID {
			part.Episodes, part.CheckedAt = seen.Episodes, seen.CheckedAt
		}
	}
	if len(part.Episodes) == 0 {
		return p, nil
	}
	local, err := a.loadDownloadEpisodes(ctx, p, part)
	if err != nil {
		return nil, err
	}
	p.part = part
	p.part.Subject = p.listing.Subject
	p.part.Episodes = slices.Clone(part.Episodes)
	now := a.d.Clock()
	positions := make(map[int]int)
	for _, e := range p.listing.Episodes {
		if e.ID <= 0 {
			continue
		}
		file, ok := local[e.Number]
		if !ok {
			file = domain.FileMissing
		}
		_, dateErr := time.Parse(time.DateOnly, e.AirDate)
		positions[e.ID] = len(p.Episodes)
		p.Episodes = append(p.Episodes, DownloadEpisode{ID: e.ID, Number: e.Number, File: file, Upcoming: dateErr == nil && !follow.Aired(e, now)})
	}
	for i, r := range p.Releases {
		p.Releases[i].Group = DownloadGroup(r)
	}
	for _, ed := range p.season.Editions(p.readings(), p.Releases) {
		ep := &p.Episodes[positions[ed.Episode]]
		p.byHash[ed.Release.Hash] = episodeMatch{ed.Release, ep.ID, ep.Number}
		ep.Options = append(ep.Options, DownloadOption{ed.Version, ed.Release})
	}
	return p, nil
}

// Build both the initial listing and a fresh, private copy at handoff.
func (a *App) loadDownloadEpisodes(ctx context.Context, p *DownloadChoices, part domain.SeasonSubject) (map[float64]domain.FileState, error) {
	sub := part.Subject
	p.season.Number = part.Season
	follow.Refresh(&p.listing, domain.Metadata{Subject: sub, Episodes: part.Episodes}, a.d.Clock())
	// Keep ambiguous rows in the table when testing competing readings.
	// Neither duplicate numbers nor a repeated remote ID can justify a pick.
	ids := make(map[int]int)
	numbers := make(map[float64]int)
	for _, e := range part.Episodes {
		if e.Kind == domain.EpisodeRegular {
			ids[e.ID]++
			numbers[cmp.Or(e.Number, e.Sort)]++
		}
	}
	for i := range p.listing.Episodes {
		e := &p.listing.Episodes[i]
		if ids[e.ID] != 1 || numbers[e.Number] != 1 || e.Number != math.Trunc(e.Number) {
			e.ID = 0
		}
	}
	for _, e := range part.Episodes {
		if e.Kind == domain.EpisodeRegular && e.Sort > 0 && numbers[cmp.Or(e.Number, e.Sort)] > 1 {
			p.conflicts = append(p.conflicts, domain.FollowEpisode{Sort: e.Sort})
		}
	}
	local := make(map[float64]domain.FileState)
	if a.Catalog != nil {
		err := a.libraryEpisodes(ctx, &p.listing, false, &p.season, func(n float64, state domain.FileState) {
			if existing, ok := local[n]; !ok || existing != domain.FileReady {
				local[n] = state
			}
		})
		if err != nil {
			return nil, err
		}
	} else if p.season.Number == 0 {
		p.season.Number = seasonNamed(sub)
	}
	return local, nil
}

func (p *DownloadChoices) readings() []domain.FollowEpisode {
	return append(slices.Clip(p.listing.Episodes), p.conflicts...)
}

// During a torrent fetch the page or a library refresh can publish a newer
// episode table. Consult only local records of this exact subject.
func (a *App) currentDownloadPart(ctx context.Context, part domain.SeasonSubject) (domain.SeasonSubject, error) {
	if a.Catalog == nil {
		return part, nil
	}
	id := part.Subject.ID
	seen, _, err := a.Catalog.SeenSubject(ctx, id)
	if err != nil {
		return part, err
	}
	// Stored timestamps have millisecond precision. Never resolve a tie
	// between conflicting local copies by their database iteration order.
	var loaded, conflict bool
	consider := func(sub domain.Subject, rows []domain.SubjectEpisode, at time.Time) {
		if at.IsZero() && len(rows) == 0 || at.Before(part.CheckedAt.Truncate(time.Millisecond)) {
			return
		}
		if loaded && at.Equal(part.CheckedAt) {
			conflict = conflict || !slices.Equal(rows, part.Episodes)
			return
		}
		loaded, conflict = true, false
		if sub.ID == id {
			part.Subject = sub
		}
		part.Episodes, part.CheckedAt = rows, at
	}
	if seen.Subject.ID == id || seen.Subject.ID == 0 && !seen.CheckedAt.IsZero() {
		consider(seen.Subject, seen.Episodes, seen.CheckedAt)
	}
	series, err := a.RatingSeries(ctx, id)
	if err != nil {
		return part, err
	}
	for _, sid := range series {
		m, err := a.Metadata(ctx, sid)
		if err != nil {
			return part, err
		}
		if m.Subject.ID == id {
			consider(m.Subject, m.Episodes, m.CheckedAt)
		}
		for _, other := range m.More {
			if other.Subject.ID == id {
				consider(other.Subject, other.Episodes, other.CheckedAt)
			}
		}
	}
	if conflict {
		return part, domain.E(domain.CodeConflict, "conflicting episode tables", nil)
	}
	return part, nil
}

// Queued joins the latest manager snapshot by exact hash, episode receipt,
// then older task titles and file names. A retry is still an active task.
func (p *DownloadChoices) Queued(downloads []domain.Download) map[float64]domain.DownloadState {
	out := make(map[float64]domain.DownloadState)
	mark := func(n float64, d domain.Download) {
		state := d.State
		if !d.DoneAt.IsZero() {
			state = domain.DownloadDone
		} else if state == domain.DownloadFailed || state == "" {
			state = domain.DownloadQueued
		}
		out[n] = state
	}
	var other []domain.Download
	for _, d := range downloads {
		if d.FailedTransfer() {
			continue
		}
		if hit, ok := p.byHash[d.Hash]; ok {
			mark(hit.number, d)
		} else if d.Subject == p.listing.Subject.ID {
			other = append(other, d)
		}
	}
	listing := p.listing
	listing.Episodes = p.readings()
	queuedEpisodes(listing, p.season, other, mark)
	return out
}

// DownloadEpisode accepts a release from this exact plan. Recheck local
// ownership and the queue at handoff, after any network wait for metadata.
func (a *App) DownloadEpisode(ctx context.Context, p *DownloadChoices, hash, root string) (domain.Download, error) {
	if err := ctx.Err(); err != nil {
		return domain.Download{}, domain.E(domain.CodeCanceled, "download episode", err)
	}
	if !a.DownloadsAvailable() {
		return domain.Download{}, offlineDownloads()
	}
	if p != nil {
		if hit, ok := p.byHash[hash]; ok && hit.id > 0 && hash != "" {
			sub := p.listing.Subject
			guard := episodeDownloader{Downloader: a.d.Downloads, app: a, plan: p, hit: hit}
			return a.downloadRelease(ctx, &guard, hit.release, sub.ID, sub.Title, root)
		}
	}
	return domain.Download{}, domain.E(domain.CodeInvalidArgument, "download episode", nil)
}

type episodeDownloader struct {
	Downloader
	app  *App
	plan *DownloadChoices
	hit  episodeMatch
}

func (d *episodeDownloader) Add(ctx context.Context, r domain.DownloadRequest) (domain.Download, error) {
	if err := ctx.Err(); err != nil {
		return domain.Download{}, domain.E(domain.CodeCanceled, "download episode", err)
	}
	part, err := d.app.currentDownloadPart(ctx, d.plan.part)
	if err != nil {
		return domain.Download{}, err
	}
	p := &DownloadChoices{byHash: d.plan.byHash}
	local, err := d.app.loadDownloadEpisodes(ctx, p, part)
	if err != nil {
		return domain.Download{}, err
	}
	e := followEpisode(&p.listing, d.hit.number)
	if e == nil || e.ID != d.hit.id || part.Subject.Kind == domain.SeriesMovie {
		return domain.Download{}, domain.E(domain.CodeConflict, "episode changed", nil)
	}
	_, dateErr := time.Parse(time.DateOnly, e.AirDate)
	if dateErr == nil && !follow.Aired(*e, d.app.d.Clock()) {
		return domain.Download{}, domain.E(domain.CodeUnavailable, "episode not aired", nil)
	}
	if p.season.ReleaseEpisode(d.hit.release, p.readings()) != d.hit.id {
		return domain.Download{}, domain.E(domain.CodeConflict, "episode numbering changed", nil)
	}
	if _, owned := local[e.Number]; owned || p.Queued(d.List())[e.Number] != "" {
		return domain.Download{}, domain.E(domain.CodeConflict, "episode already available", nil)
	}
	if err := ctx.Err(); err != nil {
		return domain.Download{}, domain.E(domain.CodeCanceled, "download episode", err)
	}
	r.EpisodeID = d.hit.id
	r.Target = downloadTarget(p.listing, p.season, *e)
	r.ExpectedHash = d.hit.release.Hash
	return d.Downloader.Add(ctx, r)
}

func downloadTarget(f domain.Follow, s follow.Season, e domain.FollowEpisode) domain.DownloadTarget {
	local := s.LocalNumber(e)
	if s.Number <= 0 || local <= 0 || len(f.Episodes) == 0 {
		return domain.DownloadTarget{}
	}
	// Until the earlier part is linked, a second part starting over at
	// one looks just like the start of the season. It cannot rule out E07.
	if local == e.Number && f.Episodes[0].Number == 1 {
		for _, name := range subjectNames(f.Subject) {
			if _, part := numbering.SplitPart(name); part > 1 {
				return domain.DownloadTarget{}
			}
		}
	}
	target := domain.DownloadTarget{Season: s.Number, Episode: local, Number: e.Number}
	if n := s.Whole[e.Number]; n > 0 {
		// In the first season the confirmed numbers normally agree.
		target.Whole = n
	} else if n := s.Sort(e); n != e.Number && n != local {
		target.Whole = n
	}
	return target
}

// MatchesRule is a prefill, not an edit to the user's running follow.
func MatchesRule(v domain.DownloadVersion, rule domain.FollowRule) bool {
	return follow.SameGroup(v.Group, rule.Group) &&
		(rule.Resolution == "" || v.Resolution == rule.Resolution) &&
		(rule.Language == "" || slices.Contains(strings.Split(v.Languages, ","), rule.Language))
}
