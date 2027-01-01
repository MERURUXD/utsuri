// Package follow decides which releases of a followed subject are wanted and
// when to look for them again. It does no input or output.
package follow

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"utsuri/internal/domain"
)

// Refresh merges a new reading of the subject and its episodes into f. What was
// decided about an episode is kept, and Rule.From is applied again.
func Refresh(f *domain.Follow, m domain.Metadata, now time.Time) {
	if m.Subject.ID != 0 || f.Subject.ID == 0 {
		f.Subject = m.Subject
		f.Subject.Aliases = slices.Clone(m.Subject.Aliases)
		f.Subject.Tags = slices.Clone(m.Subject.Tags)
	}
	if len(m.Episodes) == 0 && m.CheckedAt.IsZero() {
		return
	}
	// A temporarily missing row must not erase a prior download decision.
	byNumber := make(map[float64]domain.FollowEpisode, len(f.Episodes))
	for _, e := range f.Episodes {
		e.Candidates = slices.Clone(e.Candidates)
		byNumber[e.Number] = e
	}
	ids := make(map[float64]int)
	for _, v := range m.Episodes {
		number := cmp.Or(v.Number, v.Sort) // some subjects only fill in one
		if v.Kind != domain.EpisodeRegular || number <= 0 {
			continue
		}
		e, ok := byNumber[number]
		if !ok {
			e.Number = number
			e.State = domain.FollowWaiting
		}
		e.ID = v.ID
		if prior, seen := ids[number]; seen && prior != v.ID {
			e.ID = 0 // conflicting rows cannot justify a remote skip
		}
		ids[number] = e.ID
		e.Title, e.Sort, e.AirDate = cmp.Or(v.Title, v.Original), v.Sort, v.AirDate
		byNumber[e.Number] = e
	}
	f.Episodes = slices.SortedFunc(maps.Values(byNumber), func(a, b domain.FollowEpisode) int { return cmp.Compare(a.Number, b.Number) })
	Limit(f)
	f.RefreshedAt = now
}

// Limit applies Rule.From to the episodes nothing was decided about.
func Limit(f *domain.Follow) {
	if f.Rule.From == domain.FollowUpcoming && len(f.Episodes) > 0 {
		f.Rule.From = f.Episodes[len(f.Episodes)-1].Number + 1
		for _, e := range f.Episodes {
			if !Aired(e, f.CreatedAt) {
				f.Rule.From = e.Number
				break
			}
		}
	}
	f.Episodes = slices.Clone(f.Episodes)
	for i := range f.Episodes {
		e := &f.Episodes[i]
		switch {
		case e.Number < f.Rule.From && pending(*e):
			e.State, e.Candidates = domain.FollowEarly, nil
		case e.Number >= f.Rule.From && e.State == domain.FollowEarly:
			e.State = domain.FollowWaiting
		}
	}
}

func pending(e domain.FollowEpisode) bool {
	return e.State == domain.FollowWaiting || e.State == domain.FollowOffered
}

// Pick is a release that fits an episode beyond doubt.
type Pick struct {
	Episode float64
	Release domain.TorrentRelease
	Version int
}

// Targets checks an old offer using the same publication window as Match.
func (s Season) Targets(p Pick, eps []domain.FollowEpisode) bool {
	t := readPublication(p.Release)
	if !s.accepts(t) {
		return false
	}
	i := t.index(eps, p.Release.Published, s)
	return i >= 0 && eps[i].Number == p.Episode
}

type candidate struct {
	release                   domain.TorrentRelease
	version                   int
	explicitLanguage, certain bool
}

func newest(a, b domain.TorrentRelease) int {
	return cmp.Or(b.Published.Compare(a.Published), cmp.Compare(a.Hash, b.Hash))
}

func best(a, b candidate) int {
	if a.certain != b.certain {
		if a.certain {
			return -1
		}
		return 1
	}
	if a.explicitLanguage != b.explicitLanguage {
		if a.explicitLanguage {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(b.version, a.version), newest(a.release, b.release))
}

// Watched only suppresses automatic normal follows. Neither a manual skip
// nor a permanent ownership decision can be inferred from account data.
func Watched(f domain.Follow, e domain.FollowEpisode) bool {
	return f.Mode() == domain.FollowNormal && e.ID > 0 && e.RemoteWatched
}

// Match reads releases against f. It updates Candidates, Unsure and the states
// FollowWaiting and FollowOffered, and returns what may be downloaded without
// asking, at most one for each episode in automatic modes. The caller sets
// FollowTaken once the download has been accepted.
func Match(f *domain.Follow, releases []domain.TorrentRelease, now time.Time) []Pick {
	return subjectSeason(f.Subject).Match(f, releases, now)
}

func (s Season) Match(f *domain.Follow, releases []domain.TorrentRelease, now time.Time) []Pick {
	if f.Paused || f.SyncPaused {
		return nil
	}
	f.Episodes = slices.Clone(f.Episodes)
	f.Unsure = nil
	seen := map[string]bool{"": true}
	for _, e := range f.Episodes {
		seen[e.Hash] = true
	}
	group := groupKey(f.Rule.Group)
	choices := make([][]candidate, len(f.Episodes))
	for _, r := range releases {
		if seen[r.Hash] || group == "" || groupKey(r.Group) != group {
			continue
		}
		t := readPublication(r)
		if !s.accepts(t) {
			continue
		}
		seen[r.Hash] = true
		c, ok := t.fit(r, f.Rule)
		if !ok {
			continue
		}
		i := t.index(f.Episodes, r.Published, s)
		if i < 0 {
			if r.Published.After(f.CreatedAt.Add(-7 * day)) {
				f.Unsure = append(f.Unsure, r)
			}
			continue
		}
		e := f.Episodes[i]
		if Watched(*f, e) {
			continue
		}
		if (pending(e) && e.Number >= f.Rule.From) || (e.State == domain.FollowTaken && c.version > e.Version && c.certain) {
			choices[i] = append(choices[i], c)
		}
	}
	slices.SortFunc(f.Unsure, newest)
	f.Unsure = f.Unsure[:min(10, len(f.Unsure))]
	automatic := f.Mode() == domain.FollowNormal || f.Mode() == domain.FollowCollect
	var picks []Pick
	for i, cs := range choices {
		e := &f.Episodes[i]
		e.Candidates = nil
		if len(cs) == 0 {
			if e.State == domain.FollowOffered {
				e.State = domain.FollowWaiting
			}
			continue
		}
		slices.SortFunc(cs, best)
		if automatic && pending(*e) && cs[0].certain {
			picks = append(picks, Pick{e.Number, cs[0].release, cs[0].version})
			// A failed handoff must leave an existing offer actionable.
			if e.State == domain.FollowWaiting {
				continue
			}
		} else if pending(*e) {
			e.State = domain.FollowOffered
		}
		for _, c := range cs {
			e.Candidates = append(e.Candidates, c.release)
		}
	}
	return picks
}
