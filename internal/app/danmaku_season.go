package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"utsuri/internal/danmaku"
	"utsuri/internal/domain"
)

// DanmakuWork describes one dandanplay work, not an individual comment feed.
type DanmakuWork struct {
	ID       int64
	Title    string
	Episodes int
}

// A work can gain another reading of the same number without changing ID.
// Ignore titles, ordering and padding, which do not affect the match.
func danmakuMappingKey(b danmaku.Bangumi) string {
	var rows []string
	for _, e := range b.Episodes {
		if n, ok := regularNumber(e); ok {
			rows = append(rows, fmt.Sprintf("%d %g %q", e.ID, n, strings.TrimSpace(string(e.SeasonID))))
		}
	}
	slices.Sort(rows)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(slices.Compact(rows), "\n"))))
}

func (a *App) lookupDanmakuWork(ctx context.Context, p *danmakuPlan, refresh bool) (danmaku.Bangumi, error) {
	if a.d.Danmaku == nil {
		return danmaku.Bangumi{}, domain.E(domain.CodeUnsupported, "dandanplay not configured", nil)
	}
	choice := p.season
	var b danmaku.Bangumi
	var err error
	if choice.WorkID != 0 {
		b, err = a.d.Danmaku.BangumiByID(ctx, choice.WorkID, refresh)
	} else {
		b, err = a.d.Danmaku.BangumiBySubject(ctx, choice.Subject, refresh)
	}
	// A missing mapping is an answer. An outage or a malformed response
	// must leave the last useful mapping and links alone.
	if a.Catalog == nil || choice.Subject <= 0 || err != nil && domain.CodeOf(err) != domain.CodeNotFound {
		return b, err
	}
	// An HTTP 404, unlike a successful null response, does not overwrite
	// the cached show. Confirm a positive cache hit after a known removal.
	if err == nil && !refresh && a.d.Danmaku.Dir != "" && choice.MappingKey == "" &&
		(choice.MappingRevision > 0 || choice.RefreshRevision > 0) {
		return a.lookupDanmakuWork(ctx, p, true)
	}
	choice.MappedWorkID, choice.MappingKey = b.ID, ""
	if err == nil {
		choice.MappingKey = danmakuMappingKey(b)
	}
	invalidate := choice != p.season
	if !refresh && !invalidate {
		return b, err
	}
	if invalidate {
		choice.MappingRevision++
	}
	if refresh {
		choice.RefreshRevision++
	}
	saved, saveErr := a.RecordDanmakuMapping(ctx, p.season, choice, p.previous)
	if saveErr != nil {
		return danmaku.Bangumi{}, saveErr
	}
	if !saved {
		return danmaku.Bangumi{}, domain.E(domain.CodeCanceled, "danmaku mapping changed", context.Canceled)
	}
	p.season = choice
	if invalidate && p.previous.Subject == choice.Subject && p.previous.Origin == domain.OriginAuto && p.previous.Service == domain.Dandanplay {
		p.previous = domain.DanmakuLink{}
	}
	return b, err
}

// ResolveDanmakuSeason reads only the episode list. Opening the picker never
// sends file details, searches a title or downloads any comments.
func (a *App) ResolveDanmakuSeason(ctx context.Context, choice domain.DanmakuSeason, refresh bool) (DanmakuWork, error) {
	if choice.Subject > 0 && a.Catalog != nil {
		current, err := a.DanmakuSeason(ctx, choice.Subject)
		if err != nil {
			return DanmakuWork{}, err
		}
		if current.Revision != choice.Revision || current.WorkID != choice.WorkID {
			return DanmakuWork{}, domain.E(domain.CodeConflict, "danmaku: season changed", nil)
		}
		choice = current
	}
	b, err := a.lookupDanmakuWork(ctx, &danmakuPlan{season: choice}, refresh)
	if err != nil {
		return DanmakuWork{}, err
	}
	seen := map[int64]bool{}
	for _, e := range b.Episodes {
		if _, ok := regularNumber(e); ok {
			seen[e.ID] = true
		}
	}
	return DanmakuWork{ID: b.ID, Title: b.Title, Episodes: len(seen)}, nil
}

// SearchDanmakuWorks searches dandanplay alone. A pasted work ID also works
// when a title is hard to search for.
func (a *App) SearchDanmakuWorks(ctx context.Context, query string) ([]DanmakuWork, error) {
	if a.d.Danmaku == nil {
		return nil, domain.E(domain.CodeUnsupported, "dandanplay not configured", nil)
	}
	q := strings.TrimSpace(query)
	if n, err := strconv.ParseInt(strings.TrimPrefix(q, "#"), 10, 64); err == nil && n > 0 {
		work, err := a.ResolveDanmakuSeason(ctx, domain.DanmakuSeason{WorkID: n}, false)
		if err != nil {
			return nil, err
		}
		return []DanmakuWork{work}, nil
	}
	eps, err := a.d.Danmaku.Search(ctx, q, "")
	if err != nil {
		return nil, err
	}
	var out []DanmakuWork
	works := map[int64]int{}
	seen := map[int64]bool{}
	for _, ep := range eps {
		if ep.Work <= 0 || seen[ep.ID] {
			continue
		}
		seen[ep.ID] = true
		i, ok := works[ep.Work]
		if !ok {
			i = len(out)
			works[ep.Work] = i
			out = append(out, DanmakuWork{ID: ep.Work, Title: strings.TrimSpace(ep.Anime)})
		}
		out[i].Episodes++
	}
	return out, nil
}

// SetDanmakuSeason validates a work before committing it. Resetting with zero
// must also be possible offline, including after a work was removed.
func (a *App) SetDanmakuSeason(ctx context.Context, choice domain.DanmakuSeason, work int64) error {
	if choice.Subject <= 0 || work < 0 {
		return domain.E(domain.CodeInvalidArgument, "danmaku: season", nil)
	}
	choice.WorkID, choice.Title = work, ""
	if work != 0 {
		v, err := a.ResolveDanmakuSeason(ctx, domain.DanmakuSeason{WorkID: work}, false)
		if err != nil {
			return err
		}
		if v.Episodes == 0 {
			return domain.E(domain.CodeNotFound, "danmaku: no regular episodes", nil)
		}
		choice.Title = v.Title
	}
	saved, err := a.SaveDanmakuSeason(ctx, choice)
	if err == nil && !saved {
		return domain.E(domain.CodeConflict, "danmaku: season changed", nil)
	}
	return err
}

// The episode number supplied by the service is authoritative. In particular
// never turn SP1, 1A or 1.5 into episode 1 by parsing the title or a prefix.
func regularNumber(e danmaku.BangumiEpisode) (float64, bool) {
	label := strings.TrimSpace(string(e.Number))
	if e.ID <= 0 {
		return 0, false
	}
	n, err := strconv.ParseUint(label, 10, 32)
	return float64(n), err == nil && n > 0
}

type danmakuPlan struct {
	asset    domain.AssetID
	previous domain.DanmakuLink
	target   danmakuTarget
	season   domain.DanmakuSeason
}

// The numbering package alone decides which subject a file belongs to.
// Multi-episode files, extras and doubtful assignments cannot supply an ID.
func (a *App) planDanmaku(ctx context.Context, id domain.AssetID, previous domain.DanmakuLink) (danmakuPlan, error) {
	p := danmakuPlan{asset: id, previous: previous}
	if id == 0 {
		return p, nil
	}
	t, ok, err := a.danmakuTarget(ctx, id)
	if err != nil || !ok {
		return p, err
	}
	p.target = t
	if t.placed && t.place.Subject > 0 && t.place.Episode.ID > 0 {
		p.season, err = a.DanmakuSeason(ctx, t.place.Subject)
	}
	return p, err
}

func (p danmakuPlan) reusable(link domain.DanmakuLink) bool {
	if link.LocalEpisode != 0 && link.LocalEpisode != p.target.view.Episode.ID {
		return false
	}
	if link.Subject == 0 {
		// An older installation knew only the file. Keep that link unless
		// the user has since edited this season, even if they reset it.
		if link.Service == domain.Bilibili {
			return p.season.Revision == 0
		}
		return p.season.Revision == 0 && p.season.MappingRevision == 0 &&
			p.season.RefreshRevision == 0 && !p.target.claimed[link.EpisodeID]
	}
	if link.Subject != p.season.Subject || link.SubjectEpisode != p.target.place.Episode.ID || link.SeasonRevision != p.season.Revision {
		return false
	}
	if link.Service == domain.Bilibili {
		return true
	}
	if link.MappingRevision != p.season.MappingRevision || p.target.claimed[link.EpisodeID] {
		return false
	}
	t := p.target
	return t.places.ValidDanmakuNumber(t.known, t.eps, t.place, link, t.works)
}

func (p danmakuPlan) automatic(e danmaku.Episode) domain.DanmakuLink {
	return p.scope(linkTo(p.asset, e, domain.OriginAuto))
}

func (p danmakuPlan) scope(l domain.DanmakuLink) domain.DanmakuLink {
	l.LocalEpisode = p.target.view.Episode.ID
	l.Subject, l.SubjectEpisode, l.SeasonRevision = p.season.Subject, 0, p.season.Revision
	l.MappingRevision = p.season.MappingRevision
	if p.season.Subject > 0 {
		l.SubjectEpisode = p.target.place.Episode.ID
	}
	return l
}

// Re-read the asset's ownership as well as the subject. A local correction
// can move the file to another episode without changing any metadata.
func (a *App) checkDanmakuPlan(ctx context.Context, p danmakuPlan) error {
	if p.asset == 0 {
		return nil
	}
	if err := a.checkDanmakuLink(ctx, p.asset, p.previous); err != nil {
		return err
	}
	next, err := a.planDanmaku(ctx, p.asset, p.previous)
	if err != nil {
		return err
	}
	t, u := p.target, next.target
	work := cmp.Or(p.season.WorkID, p.season.MappedWorkID)
	if p.season != next.season || t.span(work) != u.span(work) ||
		p.previous.Service == domain.Dandanplay && t.claimed[p.previous.EpisodeID] != u.claimed[p.previous.EpisodeID] ||
		t.view.Episode.ID != u.view.Episode.ID || t.view.Episode.SeriesID != u.view.Episode.SeriesID ||
		t.placed != u.placed || t.place != u.place ||
		t.places.SeasonNumber(t.place.Subject, t.place.Episode.ID) != u.places.SeasonNumber(u.place.Subject, u.place.Episode.ID) {
		return domain.E(domain.CodeCanceled, "danmaku assignment changed", context.Canceled)
	}
	return nil
}

// A show can be numbered locally or continuously. Collect every allowed
// reading before choosing; a matching number in two seasons is ambiguous.
func (p danmakuPlan) among(b danmaku.Bangumi) danmakuMatch {
	wanted := p.target.numbers()
	// A split cour can count from one in each subject. Other subjects fill
	// both fields with the continuing number. Use the season number only
	// when numbering can establish the order of the parts.
	place := p.target.place
	if local := p.target.places.SeasonNumber(place.Subject, place.Episode.ID); local > 0 && !slices.Contains(wanted, local) {
		wanted = append(wanted, local)
	}
	// Season IDs are opaque. A missing episode in one season doesn't
	// make the same number in a different season a safe match.
	seasons := map[string]bool{}
	numbers := map[int64]float64{}
	var found []danmaku.Episode
	for _, e := range b.Episodes {
		n, ok := regularNumber(e)
		if !ok {
			continue
		}
		seasons[strings.TrimSpace(string(e.SeasonID))] = true
		if prev, seen := numbers[e.ID]; seen && prev != n {
			numbers[e.ID] = 0 // contradictory labels for one feed
		} else {
			numbers[e.ID] = n
		}
		if !slices.Contains(wanted, n) {
			continue
		}
		title := strings.TrimSpace(e.Title)
		if title == "" {
			title = fmt.Sprintf("第 %s 集", formatEpisodeNumber(n))
		}
		found = append(found, danmaku.Episode{Service: domain.Dandanplay, ID: e.ID, Work: b.ID, Anime: b.Title, Title: title})
	}
	found = uniqueDanmakuEpisodes(found)
	span := p.target.span(b.ID)
	var possible []danmaku.Episode
	for _, e := range found {
		if span.Possible(numbers[e.ID]) {
			possible = append(possible, e)
		}
	}
	if len(possible) == 1 && len(seasons) == 1 {
		n := numbers[possible[0].ID]
		if n > 0 && span.Safe(n) && p.target.uniqueNumber(n) && !p.target.claimed[possible[0].ID] {
			return danmakuMatch{chosen: possible[0], number: int64(n), sure: true}
		}
	}
	return danmakuMatch{guesses: found}
}

// A miss permits a file lookup. An outage, an empty feed or an expired
// mapping does not. Recheck a disappeared feed once, even on first play
// when the only cached data was the work's episode list.
func (a *App) dandanplayByID(ctx context.Context, p *danmakuPlan, saved domain.DanmakuLink, refresh bool) (Danmaku, error) {
	if a.d.Danmaku == nil {
		return Danmaku{}, nil
	}
	var expired int64
	if saved.EpisodeID > 0 && cmp.Or(saved.Service, domain.Dandanplay) == domain.Dandanplay && (!refresh || p.season.Subject == 0) {
		result, err := a.downloadDanmaku(ctx, saved, refresh)
		if p.season.Subject == 0 || domain.CodeOf(err) != domain.CodeNotFound {
			return result, err
		}
		expired = saved.EpisodeID
	}
	if p.season.Subject == 0 {
		return Danmaku{}, nil
	}
	for {
		force := refresh || expired != 0
		show, err := a.lookupDanmakuWork(ctx, p, force)
		if err != nil {
			if expired == 0 && p.season.WorkID == 0 && domain.CodeOf(err) == domain.CodeNotFound {
				return Danmaku{}, nil
			}
			return Danmaku{}, err
		}
		m := p.among(show)
		if expired != 0 && (!m.sure || m.chosen.ID == expired) {
			return Danmaku{}, domain.E(domain.CodeNotFound, "danmaku: expired feed", nil)
		}
		if !m.sure {
			return Danmaku{Candidates: m.guesses}, nil
		}
		link := p.automatic(m.chosen)
		link.MatchNumber = m.number
		link.SharedWork = p.target.span(link.WorkID).Shared
		// An ID-only response knows nothing about this particular cut.
		if cmp.Or(saved.Service, domain.Dandanplay) == link.Service && saved.EpisodeID == link.EpisodeID {
			link.Shift = saved.Shift
		}
		result, err := a.downloadDanmaku(ctx, link, refresh)
		if force || domain.CodeOf(err) != domain.CodeNotFound {
			return result, err
		}
		expired = link.EpisodeID
	}
}
