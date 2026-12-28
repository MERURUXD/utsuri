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
	entries []entry
	counts  map[int]float64 // episodes of the subjects of a season
	sure    map[int]bool    // and whether that is all of them
	onward  map[int]bool    // seasons whose files number on from the first
}

type part struct {
	season   int
	subject  domain.Subject
	episodes []domain.SubjectEpisode
}

func (p part) number(e domain.SubjectEpisode) float64 {
	return cmp.Or(e.Number, e.Sort) // some subjects only fill in one
}

// count is sure only when the subject and its list agree.
func (p part) count() (n float64, sure bool) {
	rows := 0
	for _, e := range p.episodes {
		if v := p.number(e); v > 0 && v == math.Trunc(v) {
			rows++
		}
	}
	n = float64(cmp.Or(p.subject.Episodes, rows))
	return n, n > 0 && (rows == 0 || float64(rows) == n)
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

// order is 0 when the parts of one season cannot be told in order.
func order(a, b part) int {
	if d := cmp.Compare(a.subject.AirDate, b.subject.AirDate); d != 0 && a.subject.AirDate != "" && b.subject.AirDate != "" {
		return d
	}
	return cmp.Compare(a.firstSort(), b.firstSort())
}

func parts(m domain.Metadata, eps []domain.EpisodeView) []part {
	var out []part
	add := func(season int, sub domain.Subject, eps []domain.SubjectEpisode) {
		if sub.ID <= 0 && len(eps) == 0 {
			return
		}
		eps = slices.DeleteFunc(slices.Clone(eps), func(e domain.SubjectEpisode) bool { return e.Kind != domain.EpisodeRegular })
		out = append(out, part{max(1, season), sub, eps})
	}
	add(Season(m, eps), m.Subject, m.Episodes)
	for _, l := range m.More {
		add(l.Season, l.Subject, l.Episodes)
	}
	slices.SortStableFunc(out, func(a, b part) int {
		return cmp.Or(cmp.Compare(a.season, b.season), order(a, b))
	})
	return out
}

func New(m domain.Metadata, eps []domain.EpisodeView) Map {
	out := Map{counts: map[int]float64{}, sure: map[int]bool{}, onward: map[int]bool{}}
	list := parts(m, eps)
	unordered := map[int]bool{}
	for i, p := range list {
		n, sure := p.count()
		if i > 0 && list[i-1].season == p.season {
			unordered[p.season] = unordered[p.season] || order(list[i-1], p) == 0
			sure = sure && out.sure[p.season]
		}
		out.counts[p.season] += n
		out.sure[p.season] = sure
	}
	offset, inOrder := 0.0, true // before this part, within its season
	for i, p := range list {
		if i == 0 || list[i-1].season != p.season {
			offset, inOrder = 0, !unordered[p.season]
		}
		out.add(p, offset, inOrder)
		n, sure := p.count()
		offset += n
		inOrder = inOrder && sure
	}
	out.settle(eps)
	return out
}

// add numbers the episodes of p, which follow offset others of the season if
// that is known.
func (m *Map) add(p part, offset float64, known bool) {
	base, complete := m.before(p.season)
	n, sure := p.count()
	first := p.first()
	for _, e := range p.episodes {
		v := p.number(e)
		if v <= 0 {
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
			default:
				season, whole = v, cmp.Or(whole, v)
			}
		}
		// Sort may also start over with each season and only span its parts.
		if whole == 0 || whole == season || season == 0 && complete && whole <= base {
			whole = 0
			if complete && season > 0 {
				whole = base + season
			}
		}
		m.entries = append(m.entries, entry{Place{Season: p.season, Subject: p.subject.ID, Episode: e, Number: v, Whole: whole, count: n}, season})
	}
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
func (m Map) settle(eps []domain.EpisodeView) {
	beyond, against := map[int]bool{}, map[int]bool{}
	for _, v := range regular(eps) {
		n, _ := numbers(v.Episode)
		if n <= 0 {
			continue
		}
		s := SeasonOf(v)
		local, whole := m.local(s, n), m.whole(s, n)
		if len(whole) == 0 && len(local) > 0 {
			against[s] = true
		} else if len(whole) > 0 && len(local) == 0 && n > m.counts[max(1, s)] {
			beyond[s] = true
		}
	}
	for s := range beyond {
		m.onward[s] = !against[s]
	}
}

func (m Map) where(fits func(entry) bool) []int {
	var out []int
	for i, e := range m.entries {
		if fits(e) {
			out = append(out, i)
		}
	}
	return out
}

func (m Map) local(season int, n float64) []int {
	return m.where(func(e entry) bool { return n > 0 && e.place.Season == max(1, season) && e.season == n })
}

// An unknown season may be any.
func (m Map) whole(season int, n float64) []int {
	return m.where(func(e entry) bool {
		return n > 0 && (season <= 0 || e.place.Season == season) && e.place.Whole == n
	})
}

func (m Map) find(season int, number, absolute float64) (index int, continued, doubt, ok bool) {
	local, whole := m.local(season, number), m.whole(season, number)
	hits := local
	switch {
	case m.onward[season], len(local) == 0 && number > m.counts[max(1, season)]:
		hits, continued = whole, !slices.Equal(local, whole)
	case len(whole) > 0 && !slices.Equal(local, whole):
		doubt = true
	}
	if absolute > 0 {
		scope := season
		if _, known := m.counts[season]; !known {
			scope = 0 // one subject may run through several local seasons
		}
		if other := m.whole(scope, absolute); len(hits) == 0 {
			hits, continued = other, true
		} else if len(hits) == 1 && len(other) == 1 {
			if hits[0] != other[0] {
				return 0, false, false, false
			}
			doubt = false
		}
	}
	if len(hits) != 1 {
		return 0, false, false, false
	}
	if w := m.entries[hits[0]].place.Whole; absolute > 0 && w > 0 && w != absolute {
		doubt = true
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
			delete(out, prior)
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
	for _, e := range m.entries {
		if e.place.Subject == subject && e.place.Episode.ID == episode {
			return e.season
		}
	}
	return 0
}
