package numbering

import (
	"cmp"
	"math"
	"slices"

	"utsuri/internal/domain"
)

// Place is a regular episode of a subject.
type Place struct {
	Season  int // of the series
	Subject int
	Episode domain.SubjectEpisode
	Number  float64 // within the subject
	Whole   float64 // counted from the first season, 0 when unknown
	// Doubt says that the number found also names another episode, so that
	// nothing which cannot be taken back should rest on this place.
	Doubt bool
	count float64
}

// Numbers lists what others may call the episode of a single subject, the
// surest first. A number that could be another episode of it is left out.
func (p Place) Numbers() []float64 {
	out := []float64{p.Number}
	if p.Whole > p.count && p.Whole != p.Number {
		out = append(out, p.Whole)
	}
	return out
}

type entry struct {
	place  Place
	season float64 // the number within the season, 0 when unknown
}

// Map places the episodes of one series among its subjects.
type Map struct {
	targets        map[domain.EpisodeID]syncEntry
	byID           map[target]int // entry index, -1 for a repeated ID
	locals, wholes map[slot][]int
	entries        []entry
	counts         map[int]float64 // episodes of the subjects of a season
	sure           map[int]bool    // and whether that is all of them
	onward         map[int]bool    // seasons whose files number on from the first
}

type part struct {
	season    int
	subject   domain.Subject
	episodes  []domain.SubjectEpisode
	unordered bool
}

func (p part) number(e domain.SubjectEpisode) float64 {
	return cmp.Or(e.Number, e.Sort) // some subjects only fill in one
}

// A contiguous list can order the known parts within a season even when
// the subject has no declared total.
func (p part) count() (n float64, sure bool) {
	seen := map[float64]bool{}
	first, last := math.Inf(1), 0.0
	for _, e := range p.episodes {
		if v := p.number(e); v > 0 && v == math.Trunc(v) {
			if seen[v] {
				return float64(p.subject.Episodes), false
			}
			seen[v] = true
			first, last = min(first, v), max(last, v)
		}
	}
	n = float64(cmp.Or(p.subject.Episodes, len(seen)))
	return n, n > 0 && (len(p.episodes) == 0 || float64(len(seen)) == n && last-first+1 == n)
}

func (p part) first() float64 {
	first := math.Inf(1)
	for _, e := range p.episodes {
		if v := p.number(e); v > 0 {
			first = min(first, v)
		}
	}
	return first
}

func (p part) firstSort() float64 {
	first := math.Inf(1)
	for _, e := range p.episodes {
		if e.Sort > 0 {
			first = min(first, e.Sort)
		}
	}
	return first
}

// Use one ordering for the whole season. Comparing dates for some pairs
// and sort numbers for others can give a cycle.
func orderParts(list []part) {
	if len(list) < 2 {
		return
	}
	dates, sorts := map[string]bool{}, map[float64]bool{}
	for _, p := range list {
		if date := p.subject.AirDate; date != "" {
			dates[date] = true
		}
		if n := p.firstSort(); !math.IsInf(n, 1) {
			sorts[n] = true
		}
	}
	switch len(list) {
	case len(dates):
		slices.SortFunc(list, func(a, b part) int { return cmp.Compare(a.subject.AirDate, b.subject.AirDate) })
	case len(sorts):
		slices.SortFunc(list, func(a, b part) int { return cmp.Compare(a.firstSort(), b.firstSort()) })
	default:
		for i := range list {
			list[i].unordered = true
		}
	}
}

func parts(m domain.Metadata, eps []domain.EpisodeView) []part {
	var out []part
	add := func(season int, sub domain.Subject, eps []domain.SubjectEpisode) {
		if sub.ID <= 0 && len(eps) == 0 {
			return
		}
		eps = slices.DeleteFunc(slices.Clone(eps), func(e domain.SubjectEpisode) bool { return e.Kind != domain.EpisodeRegular })
		out = append(out, part{season: max(1, season), subject: sub, episodes: eps})
	}
	add(Season(m, eps), m.Subject, m.Episodes)
	for _, l := range m.More {
		if l.Season > 0 && l.Subject.ID > 0 {
			add(l.Season, l.Subject, l.Episodes)
		}
	}
	slices.SortStableFunc(out, func(a, b part) int { return cmp.Compare(a.season, b.season) })
	for i := 0; i < len(out); {
		j := i + 1
		for j < len(out) && out[i].season == out[j].season {
			j++
		}
		orderParts(out[i:j])
		i = j
	}
	return out
}

func New(m domain.Metadata, eps []domain.EpisodeView) Map {
	out := Map{counts: map[int]float64{}, sure: map[int]bool{}, onward: map[int]bool{}}
	list := parts(m, eps)
	listed := map[int]bool{}
	offset, inOrder := 0.0, true
	for i, p := range list {
		if i == 0 || list[i-1].season != p.season {
			offset, inOrder = 0, !p.unordered
			listed[p.season], out.sure[p.season] = true, true
		}
		n, sure, consistent := out.add(p, offset, inOrder)
		offset += n
		inOrder = inOrder && sure
		out.counts[p.season] = offset
		listed[p.season] = listed[p.season] && sure && consistent
		// A list can still grow. Never carry its length into a later season
		// unless every part declares a matching total.
		out.sure[p.season] = out.sure[p.season] && listed[p.season] && p.subject.Episodes > 0
	}
	out.index()
	out.settle(eps, listed)
	out.targets = out.syncTargets(m, eps)
	return out
}

// add numbers the episodes of p, which follow offset others of the season if
// that is known. A reliable part count need not give a reliable whole
// series count when the subject's own numbering reveals a gap.
func (m *Map) add(p part, offset float64, known bool) (n float64, sure, consistent bool) {
	n, sure = p.count()
	base, complete := m.before(p.season)
	consistent = true
	first := p.first()
	for _, e := range p.episodes {
		v := p.number(e)
		if v <= 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			continue
		}
		var season, whole float64
		if known {
			season = offset + v
		}
		if e.Sort > 0 && e.Sort != v {
			whole = e.Sort
		}
		if first > 1 { // the subject does not count from one
			switch {
			case known && first == offset+1:
				season = v
			case known && sure && p.subject.Episodes > 0:
				season, whole = offset+v-first+1, cmp.Or(whole, v)
			case known && offset == 0 && e.Number > 0 && v <= n:
				season = v // a partial list can start inside this season
			default:
				season, whole = 0, cmp.Or(whole, v)
			}
		}
		// Sort may also start over with each season and only span its parts.
		if whole == 0 || whole == season || season == 0 && complete && whole <= base {
			whole = 0
			if complete && season > 0 {
				whole = base + season
			}
		}
		// An explicit gap may stand for an unlinked part. Do not count
		// past it to guess the start of a later season.
		if season == 0 || complete && whole > 0 && whole != base+season {
			consistent = false
		}
		m.entries = append(m.entries, entry{Place{Season: p.season, Subject: p.subject.ID, Episode: e, Number: v, Whole: whole, count: n}, season})
	}
	return n, sure, consistent
}

// before counts the episodes of all seasons before n.
func (m Map) before(n int) (float64, bool) {
	total := 0.0
	for i := 1; i < n; i++ {
		if !m.sure[i] {
			return 0, false
		}
		total += m.counts[i]
	}
	return total, true
}

// end returns the first season that is not fully known and the episodes before it.
func (m Map) end() (int, float64) {
	n, total := 1, 0.0
	for m.sure[n] {
		total += m.counts[n]
		n++
	}
	return n, total
}

// settle looks at a season as a whole. "13" may be the thirteenth of a season
// or its first, but not the former beside numbers beyond the season's end.
func (m Map) settle(eps []domain.EpisodeView, listed map[int]bool) {
	beyond, against := map[int]bool{}, map[int]bool{}
	for _, v := range regular(eps) {
		n, absolute := numbers(v.Episode)
		if n <= 0 {
			continue
		}
		s := SeasonOf(v)
		local, whole := m.local(s, n), m.whole(s, n)
		if absolute > 0 && absolute != n || len(whole) == 0 && len(local) > 0 {
			against[s] = true
		} else if len(whole) == 1 && len(local) == 0 && listed[max(1, s)] && n > m.counts[max(1, s)] {
			beyond[s] = true
		}
	}
	for s := range beyond {
		m.onward[s] = !against[s]
	}
}

type slot struct {
	season int
	number float64
}

// All local episodes are checked against both readings, including when
// collecting competing claims. Index the lists once per snapshot.
func (m *Map) index() {
	m.locals, m.wholes = map[slot][]int{}, map[slot][]int{}
	m.byID = make(map[target]int, len(m.entries))
	for i, e := range m.entries {
		k := target{e.place.Subject, e.place.Episode.ID}
		if _, seen := m.byID[k]; seen {
			m.byID[k] = -1
		} else {
			m.byID[k] = i
		}
		if e.season > 0 {
			k := slot{e.place.Season, e.season}
			m.locals[k] = append(m.locals[k], i)
		}
		if e.place.Whole > 0 {
			for _, season := range []int{0, e.place.Season} {
				k := slot{season, e.place.Whole}
				m.wholes[k] = append(m.wholes[k], i)
			}
		}
	}
}

func (m Map) local(season int, n float64) []int {
	return m.locals[slot{max(1, season), n}]
}

// An unknown season may be any.
func (m Map) whole(season int, n float64) []int {
	return m.wholes[slot{max(0, season), n}]
}

func (m Map) find(season int, number, absolute float64) (index int, continued, doubt, ok bool) {
	local, whole := m.local(season, number), m.whole(season, number)
	hits := local
	switch {
	case m.onward[season] && absolute == 0, len(local) == 0 && number > m.counts[max(1, season)]:
		hits, continued = whole, !slices.Equal(local, whole)
	case len(whole) > 0 && !slices.Equal(local, whole):
		doubt = true
	}
	if absolute > 0 {
		scope := season
		if _, known := m.counts[season]; !known {
			scope = 0 // one subject may run through several local seasons
		}
		other := m.whole(scope, absolute)
		switch {
		case number == 0 || season > 0 && scope == 0:
			hits, continued = other, true
		case len(other) == 1 && slices.Contains(local, other[0]):
			hits, continued, doubt = other, false, false
		case len(other) == 1 && slices.Contains(whole, other[0]):
			hits, continued, doubt = other, true, false
		case len(other) > 0:
			return 0, false, false, false
		default:
			doubt = true
		}
	}
	if len(hits) != 1 {
		return 0, false, false, false
	}
	return hits[0], continued, doubt, true
}

// Find places the regular episode with these numbers. season is 0 when
// unknown; number and absolute, which counts from the first season, also.
func (m Map) Find(season int, number, absolute float64) (Place, bool) {
	i, _, doubt, ok := m.find(season, number, absolute)
	if !ok {
		return Place{}, false
	}
	p := m.entries[i].place
	p.Doubt = doubt
	return p, true
}

func numbers(e domain.Episode) (number, absolute float64) {
	if e.Number != nil {
		number = *e.Number
	}
	if e.Absolute != nil {
		absolute = *e.Absolute
	}
	return number, absolute
}

// FindEpisode is Find for an episode of the library.
func (m Map) FindEpisode(v domain.EpisodeView) (Place, bool) {
	if v.Episode.Kind != domain.EpisodeRegular {
		return Place{}, false
	}
	n, abs := numbers(v.Episode)
	return m.Find(SeasonOf(v), n, abs)
}

// Episodes places all it can. An episode may be there twice, once by each way
// of numbering, but two that claim one place in the same way get none.
func (m Map) Episodes(eps []domain.EpisodeView) map[domain.EpisodeID]Place {
	type claim struct {
		index     int
		continued bool
	}
	out := map[domain.EpisodeID]Place{}
	used := map[claim]domain.EpisodeID{}
	for _, v := range regular(eps) {
		n, abs := numbers(v.Episode)
		i, continued, doubt, ok := m.find(SeasonOf(v), n, abs)
		if !ok {
			continue
		}
		if prior, taken := used[claim{i, continued}]; taken {
			if prior != v.Episode.ID {
				delete(out, prior)
			}
			continue
		}
		used[claim{i, continued}] = v.Episode.ID
		p := m.entries[i].place
		p.Doubt = doubt
		out[v.Episode.ID] = p
	}
	return out
}

// Whole counts an episode of a subject from the first season, 0 when unknown.
func (m Map) Whole(subject int, number float64) float64 {
	for _, e := range m.entries {
		if e.place.Subject == subject && e.place.Number == number {
			return e.place.Whole
		}
	}
	return 0
}

// Ordered returns regular episodes in the same part order that New uses.
func Ordered(m domain.Metadata, eps []domain.EpisodeView) []domain.SeasonSubject {
	var out []domain.SeasonSubject
	for _, p := range parts(m, eps) {
		slices.SortStableFunc(p.episodes, func(a, b domain.SubjectEpisode) int { return cmp.Compare(p.number(a), p.number(b)) })
		out = append(out, domain.SeasonSubject{Season: p.season, Subject: p.subject, Episodes: p.episodes})
	}
	return out
}

// SeasonNumber is zero if the order of the parts is unknown.
func (m Map) SeasonNumber(subject, episode int) float64 {
	if i, ok := m.byID[target{subject, episode}]; ok && i >= 0 {
		return m.entries[i].season
	}
	return 0
}

// UniqueNumber checks an outside list whose numbering convention is unknown.
// A season number can also be the local number of another episode in a part.
func (m Map) UniqueNumber(p Place, n float64) bool {
	i, ok := m.byID[target{p.Subject, p.Episode.ID}]
	if !ok || i < 0 || p.Doubt || n <= 0 {
		return false
	}
	e := m.entries[i]
	if e.place.Number != n && e.season != n && e.place.Whole != n {
		return false
	}
	// A later episode may be in the declared total before it is listed.
	if e.place.Number < n && n <= e.place.count {
		return false
	}
	for j, e := range m.entries {
		if e.place.Subject == p.Subject && j != i && (e.place.Number == n || e.season == n || e.place.Whole == n) {
			return false
		}
	}
	return true
}
