package app

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
	"utsuri/internal/parser"
)

// Title is one entry of what the user watches: a series of the library with
// the follow that belongs to it, or a followed subject that has no file yet.
type Title struct {
	// Collections keeps each season's status and rating, newest first.
	Collections []domain.Collection
	primary     domain.Subject
	// Card has the Series.ID 0 without a file, and then only what the subject
	// tells.
	Card domain.SeriesCard
	// Follow is the newest one that still expects something, else the newest
	// that has releases to choose from, else nil.
	Follow *domain.Follow
	// Stage is FilterUnwatched, FilterWatching or FilterWatched, one for each.
	Stage domain.SeriesFilter
	// AirDate is when the newest season known of it began, "" when no source
	// told: the year in the name of a folder is not enough.
	AirDate string
	// Missing counts the episodes there are, or will be, beyond Card.Episodes.
	// Where episodes cannot be told apart it is the least there can be.
	Missing int
	// Ready are the episodes that can be watched now and were not, in order.
	Ready []domain.Episode
	// Upcoming is the next episode of a series that is still airing and has no
	// follow, while nothing before it is missing.
	Upcoming *domain.SubjectEpisode
}

// Subject identifies an online title even without a file or download rule.
func (t Title) Subject() domain.Subject {
	if len(t.Collections) > 0 {
		return t.Collections[0].Subject
	}
	if t.Follow != nil {
		return t.Follow.Subject
	}
	return t.primary
}

// In reports whether a filter lets t through.
func (t Title) In(f domain.SeriesFilter) bool {
	switch f {
	case domain.FilterAll:
		return true
	case domain.FilterFavorite:
		return t.Card.Series.Favorite
	}
	return t.Stage == f
}

// Collection lists the titles whose names contain text, the newest season
// first, those without a date last and otherwise in the order of sort.
func (a *App) Collection(ctx context.Context, text string, sort domain.SeriesSort) ([]Title, error) {
	me, _, err := a.Account(ctx)
	if err != nil {
		return nil, err
	}
	out, rest, err := a.titles(ctx, domain.SeriesQuery{Text: text, Sort: sort})
	if err != nil {
		return nil, err
	}
	for _, f := range rest {
		// One that is over and has nothing on its way was deleted, or belongs to
		// a folder that is no longer in the library.
		if a.FollowComplete(f) && !offering(f) && !slices.ContainsFunc(a.Downloads(), func(d domain.Download) bool { return d.Subject == f.Subject.ID }) {
			continue
		}
		if named(f.Subject, text) {
			out = append(out, a.unowned(f))
		}
	}
	out, err = a.collectedTitles(ctx, me.ID, out, text)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b Title) int { return cmp.Compare(b.AirDate, a.AirDate) })
	return out, nil
}

// Series answers as the library does, but tells what is watched to its end
// from what is only caught up with.
func (a *App) Series(ctx context.Context, q domain.SeriesQuery) ([]domain.SeriesCard, error) {
	switch q.Filter {
	case domain.FilterUnwatched, domain.FilterWatching, domain.FilterWatched:
	default:
		return a.Catalog.Series(ctx, q)
	}
	list, _, err := a.titles(ctx, domain.SeriesQuery{Text: q.Text, Sort: q.Sort})
	if err != nil {
		return nil, err
	}
	var out []domain.SeriesCard
	for _, t := range list {
		if t.In(q.Filter) {
			out = append(out, t.Card)
		}
	}
	out = out[min(len(out), max(0, q.Offset)):]
	if q.Limit > 0 && q.Limit < len(out) {
		out = out[:q.Limit]
	}
	return out, nil
}

// titles joins the series that q finds with the follows that belong to them,
// and returns the follows that belong to none in the whole library.
func (a *App) titles(ctx context.Context, q domain.SeriesQuery) ([]Title, []domain.Follow, error) {
	cards, err := a.Catalog.Series(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	follows, err := a.Follows(ctx)
	if err != nil {
		return nil, nil, err
	}
	owned, rest, err := a.followsBySeries(ctx, follows)
	if err != nil {
		return nil, nil, err
	}
	out := make([]Title, 0, len(cards))
	for _, c := range cards {
		m, err := a.Metadata(ctx, c.Series.ID)
		if err != nil {
			return nil, nil, err
		}
		eps, err := a.Episodes(ctx, c.Series.ID)
		if err != nil {
			return nil, nil, err
		}
		mine := owned[c.Series.ID]
		for _, f := range mine {
			if with, _, ok := withFollowed(m, eps, f, seasonNamed(f.Subject)); ok && len(f.Episodes) >= len(episodesOf(m, f.Subject.ID)) {
				m = with // else it has read no list yet
			}
		}
		out = append(out, a.titleOf(c, m, eps, mine))
	}
	return out, rest, nil
}

// followsBySeries finds the series of each follow: the one linked to its
// subject, else the first of its name whose season is not another subject's.
func (a *App) followsBySeries(ctx context.Context, follows []domain.Follow) (map[domain.SeriesID][]domain.Follow, []domain.Follow, error) {
	if len(follows) == 0 {
		return nil, nil, nil
	}
	ids := make([]int, len(follows))
	for i, f := range follows {
		ids[i] = f.Subject.ID
	}
	linked, err := a.SeriesOfSubjects(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	cards, err := a.Catalog.Series(ctx, domain.SeriesQuery{})
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(cards, func(a, b domain.SeriesCard) int { return cmp.Compare(a.Series.ID, b.Series.ID) })
	out := map[domain.SeriesID][]domain.Follow{}
	var rest []domain.Follow
	for _, f := range follows {
		id := linked[f.Subject.ID]
		for _, c := range cards {
			if id != 0 {
				break
			}
			if !sameSeries(c.Series, f.Subject) {
				continue
			}
			m, err := a.Metadata(ctx, c.Series.ID)
			if err != nil {
				return nil, nil, err
			}
			eps, err := a.Episodes(ctx, c.Series.ID)
			if err != nil {
				return nil, nil, err
			}
			if _, _, ok := withFollowed(m, eps, f, seasonNamed(f.Subject)); ok {
				id = c.Series.ID
			}
		}
		if id == 0 {
			rest = append(rest, f)
		} else {
			out[id] = append(out[id], f)
		}
	}
	return out, rest, nil
}

func (a *App) titleOf(c domain.SeriesCard, m domain.Metadata, eps []domain.EpisodeView, follows []domain.Follow) Title {
	t := Title{primary: m.Subject, Card: c, AirDate: newestSeason(c.Series, m, follows), Follow: a.expecting(follows)}
	for _, v := range eps {
		if !v.Episode.Kind.Extra() && !v.Watch.Watched && slices.ContainsFunc(v.Assets, func(a domain.AssetView) bool { return a.Path != "" }) {
			t.Ready = append(t.Ready, v.Episode)
		}
	}
	var next *domain.SubjectEpisode
	t.Missing, next = a.missing(m, eps, follows)
	started := c.Watched > 0 || c.Started
	awaited := t.Follow != nil && !a.FollowComplete(*t.Follow)
	switch {
	case awaited:
		t.Stage = domain.FilterWatching
	case c.Watched > 0 && c.Watched == c.Episodes && t.Missing == 0:
		t.Stage = domain.FilterWatched
	case started:
		t.Stage, t.Upcoming = domain.FilterWatching, next
	default:
		t.Stage = domain.FilterUnwatched
	}
	if t.Follow != nil && !awaited && !offering(*t.Follow) {
		t.Follow = nil
	}
	return t
}

// unowned stands for a follow without a file.
func (a *App) unowned(f domain.Follow) Title {
	sub := f.Subject
	return Title{
		Card: domain.SeriesCard{Series: domain.Series{
			Title: sub.Title, OriginalTitle: sub.Original, Aliases: sub.Aliases, Kind: sub.Kind, AirDate: isoDay(sub.AirDate), CreatedAt: f.CreatedAt,
		}},
		Follow: &f, Stage: domain.FilterWatching, AirDate: isoDay(sub.AirDate), Missing: wholeEpisodes(sub, followedEpisodes(f)),
	}
}

// expecting picks the follow that speaks for a series.
func (a *App) expecting(follows []domain.Follow) *domain.Follow {
	if len(follows) == 0 {
		return nil
	}
	need := func(f domain.Follow) int {
		switch {
		case !a.FollowComplete(f):
			return 2
		case offering(f):
			return 1
		}
		return 0
	}
	best := slices.MinFunc(follows, func(x, y domain.Follow) int {
		if by := cmp.Compare(need(y), need(x)); by != 0 {
			return by
		}
		return cmp.Compare(isoDay(y.Subject.AirDate), isoDay(x.Subject.AirDate))
	})
	return &best
}

// offering reports whether releases wait for a choice, as a corrected version
// of the last episode does after the end.
func offering(f domain.Follow) bool {
	return len(f.Unsure) > 0 || slices.ContainsFunc(f.Episodes, func(e domain.FollowEpisode) bool { return len(e.Candidates) > 0 })
}

// isoDay is an ISO date, or "" for anything less.
func isoDay(date string) string {
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return ""
	}
	return date
}

func newestSeason(v domain.Series, m domain.Metadata, follows []domain.Follow) string {
	newest := isoDay(m.Subject.AirDate)
	for _, l := range m.More {
		newest = max(newest, isoDay(l.Subject.AirDate))
	}
	for _, f := range follows {
		newest = max(newest, isoDay(f.Subject.AirDate))
	}
	return cmp.Or(newest, isoDay(v.AirDate))
}

func wholeNumber(e domain.SubjectEpisode) float64 {
	if n := cmp.Or(e.Number, e.Sort); e.Kind == domain.EpisodeRegular && n > 0 && n == math.Trunc(n) {
		return n
	}
	return 0
}

// wholeEpisodes counts the regular episodes a subject will have. Recaps with a
// number in between are not worth waiting for.
func wholeEpisodes(sub domain.Subject, list []domain.SubjectEpisode) int {
	n := 0
	for _, e := range list {
		if wholeNumber(e) > 0 {
			n++
		}
	}
	return max(n, sub.Episodes)
}

// missing counts the regular episodes that the subjects list, or announce, and
// the library lacks. It looks only at subjects that the library has a part of,
// and leaves out what the user chose not to follow. next is the first of them,
// if it is still to air.
func (a *App) missing(m domain.Metadata, eps []domain.EpisodeView, follows []domain.Follow) (n int, next *domain.SubjectEpisode) {
	places := numbering.New(m, eps)
	type key struct {
		subject int
		number  float64
	}
	present, placed := map[int]bool{}, map[key]bool{}
	loose := 0 // each may be any of the episodes that seem to be missing
	for _, v := range eps {
		if v.Episode.Kind != domain.EpisodeRegular {
			continue
		}
		p, ok := places.FindEpisode(v)
		if ok {
			present[p.Subject] = true
		}
		if !ok || p.Doubt {
			loose++
			continue
		}
		placed[key{p.Subject, p.Number}] = true
	}
	unwanted := map[key]bool{}
	for _, f := range follows {
		present[f.Subject.ID] = true
		for _, e := range f.Episodes {
			if e.State == domain.FollowEarly || e.State == domain.FollowSkipped {
				unwanted[key{f.Subject.ID, e.Number}] = true
			}
		}
	}
	today := a.d.Clock().In(time.FixedZone("Asia/Tokyo", 9*3600)).Format(time.DateOnly)
	gap := false
	for _, part := range numbering.Ordered(m, eps) {
		id := part.Subject.ID
		if !present[id] {
			continue
		}
		all := wholeEpisodes(part.Subject, part.Episodes)
		for _, e := range part.Episodes {
			v := wholeNumber(e)
			if v == 0 {
				continue
			}
			if k := (key{id, v}); placed[k] || unwanted[k] {
				all--
				continue
			}
			if !gap && next == nil && isoDay(e.AirDate) > today {
				next = &e
			}
			gap = gap || next == nil
		}
		n += max(0, all)
	}
	if loose > 0 {
		next = nil
	}
	return max(0, n-loose), next
}

// seasonNamed is the season that the names of a subject tell, else the first.
func seasonNamed(sub domain.Subject) int {
	for _, name := range subjectNames(sub) {
		if _, n := numbering.SplitSeason(name); n > 0 {
			return n
		}
	}
	return 1
}

// sameSeries compares names without their season.
func sameSeries(s domain.Series, sub domain.Subject) bool {
	season := seasonNamed(sub)
	names := map[string]bool{}
	for _, name := range subjectNames(sub) {
		if key, _ := numbering.SplitSeason(name); key != "" {
			names[key] = true
		}
	}
	return slices.ContainsFunc(append([]string{s.Title, s.OriginalTitle}, s.Aliases...), func(name string) bool {
		key, n := numbering.SplitSeason(name)
		return names[key] && (n == 0 || n == season)
	})
}

func named(sub domain.Subject, text string) bool {
	low, key := strings.ToLower(text), parser.MatchKey(text)
	return slices.ContainsFunc(subjectNames(sub), func(name string) bool {
		return strings.Contains(strings.ToLower(name), low) || key != "" && strings.Contains(parser.MatchKey(name), key)
	})
}

// A subject id is evidence of identity. A similar title alone is not enough
// to combine a sequel, remake or film with a library series.
func (a *App) collectedTitles(ctx context.Context, owner int, titles []Title, text string) ([]Title, error) {
	rows, err := a.SyncRecords(ctx, owner, false)
	if err != nil || len(rows) == 0 {
		return titles, err
	}
	var ids []int
	for _, r := range rows {
		if r.Status.Value != 0 {
			ids = append(ids, r.Subject.ID)
		}
	}
	linked, err := a.SeriesOfSubjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	local := map[domain.SeriesID]int{}
	bySubject := map[int]int{}
	for i, t := range titles {
		if t.Card.Series.ID != 0 {
			local[t.Card.Series.ID] = i
		}
		if t.Follow != nil {
			bySubject[t.Follow.Subject.ID] = i
		}
	}
	for _, r := range rows {
		sub := r.Subject
		if r.Status.Value == 0 {
			continue
		}
		i, found := local[linked[sub.ID]]
		if !found {
			i, found = bySubject[sub.ID]
		}
		if !found {
			if !named(sub, text) {
				continue
			}
			if sid := linked[sub.ID]; sid != 0 {
				card, e := a.SeriesByID(ctx, sid)
				if e != nil {
					return nil, e
				}
				i = len(titles)
				local[sid] = i
				titles = append(titles, Title{Card: card, AirDate: sub.AirDate, primary: sub})
			} else {
				i = len(titles)
				s := domain.Series{Title: sub.Title, OriginalTitle: sub.Original, Aliases: sub.Aliases, AirDate: sub.AirDate, Kind: sub.Kind}
				card := domain.SeriesCard{Series: s}
				for _, ep := range r.Episodes {
					if ep.Value == 2 {
						card.Watched++
					}
				}
				titles = append(titles, Title{Card: card, Missing: sub.Episodes, AirDate: sub.AirDate})
			}
		}
		t := &titles[i]
		t.Collections = append(t.Collections, r.Collection())
		t.AirDate = max(t.AirDate, sub.AirDate)
	}
	for i := range titles {
		t := &titles[i]
		if len(t.Collections) == 0 {
			continue
		}
		slices.SortStableFunc(t.Collections, func(x, y domain.Collection) int {
			return cmp.Or(cmp.Compare(y.Subject.AirDate, x.Subject.AirDate), cmp.Compare(y.Subject.ID, x.Subject.ID))
		})
		switch t.Collections[0].Type {
		case domain.Wish:
			t.Stage = domain.FilterUnwatched
		case domain.Done:
			t.Stage = domain.FilterWatched
		case domain.Doing:
			t.Stage = domain.FilterWatching
		}
	}
	return titles, nil
}
