// Package numbering tells which episode of which subject a local episode is.
// Files are numbered within their season or on from the first one, and a season
// is a subject of its own on Bangumi. It does no input or output.
package numbering

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
	"utsuri/internal/parser"
)

var seasonSuffix = regexp.MustCompile(`(?i)(?:第\s*([0-9一二三四五六七八九十]+)\s*[季期]|\b([0-9]+)(?:st|nd|rd|th)[ ._-]*season|\b(?:season|s)[ ._-]*([0-9]+)|\b(X|IX|IV|V?I{1,3}|V))\s*$`)

// SplitSeason returns the match key of a name without its season, and that
// season: 0 when it names none, -1 when it cannot be read.
func SplitSeason(name string) (string, int) {
	name = strings.TrimSpace(norm.NFKC.String(name))
	// A first part can name the season. A later part by itself cannot,
	// and its Roman numeral is not a season suffix.
	if base, part := splitPart(name); part == 1 {
		name = base
	} else if part > 1 {
		return parser.MatchKey(name), 0
	}
	m := seasonSuffix.FindStringSubmatch(name)
	if m == nil || m[0] == name {
		return parser.MatchKey(name), 0
	}
	token := strings.ToUpper(cmp.Or(m[1], m[2], m[3], m[4]))
	n := numeral(token)
	if n == 0 {
		return parser.MatchKey(name), -1
	}
	return parser.MatchKey(strings.TrimSpace(strings.TrimSuffix(name, m[0]))), n
}

var partSuffix = regexp.MustCompile(`(?i)(?:第\s*([0-9一二三四五六七八九十]+)\s*(?:部分|クール)|\bpart[ ._-]*([0-9]+|I{1,3}|IV)|([前上后後下]半(?:部分|クール)?))\s*$`)

// SplitPart returns the match key of a name without the part of a season it
// ends in, and that part: 0 when it names none.
func SplitPart(name string) (string, int) {
	base, n := splitPart(strings.TrimSpace(norm.NFKC.String(name)))
	return parser.MatchKey(base), n
}

func splitPart(name string) (string, int) {
	m := partSuffix.FindStringSubmatch(name)
	if m == nil || m[0] == name {
		return name, 0
	}
	n := 2 // the later half
	if token := strings.ToUpper(cmp.Or(m[1], m[2])); token != "" {
		n = numeral(token)
	} else if strings.HasPrefix(m[3], "前") || strings.HasPrefix(m[3], "上") {
		n = 1
	}
	return strings.TrimSpace(strings.TrimSuffix(name, m[0])), n
}

func numeral(token string) int {
	n, err := strconv.Atoi(token)
	if err != nil {
		for i, r := range []string{"I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X"} {
			if token == r || token == string([]rune("一二三四五六七八九十")[i]) {
				return i + 1
			}
		}
	}
	return n
}

// TrimSeason returns a name without the season it ends in, otherwise as written
// where it can.
func TrimSeason(name string) string {
	if _, n := SplitSeason(name); n <= 0 {
		return name
	}
	if base, part := splitPart(strings.TrimSpace(norm.NFKC.String(name))); part == 1 {
		name = base
	}
	m := seasonSuffix.FindString(name)
	if m == "" { // full-width digits, one-letter numerals
		name = strings.TrimSpace(norm.NFKC.String(name))
		m = seasonSuffix.FindString(name)
	}
	return strings.TrimSpace(strings.TrimSuffix(name, m))
}

// SeasonOf returns 0 when the season is unknown.
func SeasonOf(v domain.EpisodeView) int {
	if v.Season != nil && v.Season.Number != nil {
		return *v.Season.Number
	}
	return 0
}

func regular(eps []domain.EpisodeView) []domain.EpisodeView {
	return slices.DeleteFunc(slices.Clone(eps), func(v domain.EpisodeView) bool { return v.Episode.Kind != domain.EpisodeRegular })
}

// LocalSeason is the season of a series known by nothing but its episodes: the
// later one that all of them belong to, else the first.
func LocalSeason(eps []domain.EpisodeView) int {
	eps = regular(eps)
	season := 1
	for i, v := range eps {
		n := SeasonOf(v)
		if n <= 1 || i > 0 && n != season {
			return 1
		}
		season = n
	}
	return season
}

// Season tells which season m.Subject covers. Only automatic links follow
// local episodes when they are moved to another season.
// It is m.Season, possibly 0, when there are no episodes to go by.
func Season(m domain.Metadata, eps []domain.EpisodeView) int {
	local := map[int]bool{}
	for _, v := range regular(eps) {
		local[SeasonOf(v)] = true
	}
	if len(local) == 0 || m.Season > 0 && (m.Origin == domain.OriginManual || local[m.Season] || m.Season == 1 && local[0]) {
		return m.Season
	}
	guess := LocalSeason(eps)
	for _, name := range append([]string{m.Subject.Title, m.Subject.Original}, m.Subject.Aliases...) {
		if _, n := SplitSeason(name); n > 0 {
			if local[n] {
				guess = n
			}
			break
		}
	}
	if m.Season > 0 && slices.ContainsFunc(m.More, func(l domain.SeasonSubject) bool {
		return l.Season == guess && (l.Subject.ID > 0 || l.Origin == domain.OriginManual)
	}) {
		return m.Season
	}
	return guess
}

// Missing returns the first season with local episodes that nothing is known
// about, 0 when there is none. Numbers that run on past the last known season
// belong to the next one.
func Missing(m domain.Metadata, eps []domain.EpisodeView) int {
	known := map[int]bool{max(1, Season(m, eps)): true}
	if m.Subject.ID == 0 && m.Season == 0 {
		known = map[int]bool{LocalSeason(eps): true}
	}
	for _, l := range m.More {
		known[l.Season] = true
	}
	first := 0
	list := regular(eps)
	for _, v := range list {
		if n := SeasonOf(v); n > 0 && !known[n] && (first == 0 || n < first) {
			first = n
		}
	}
	if first > 0 {
		return first
	}
	places := New(m, eps)
	next, total := places.end()
	if next == 1 || known[next] {
		return 0
	}
	for _, v := range list {
		if number, absolute := numbers(v.Episode); SeasonOf(v) == 0 && max(number, absolute) > total {
			if _, ok := places.Find(0, number, absolute); !ok {
				return next
			}
		}
	}
	return 0
}

// MissingParts returns the seasons whose files run on past all that their
// subjects list, where nobody has chosen those subjects or looked in vain for
// another part.
func MissingParts(m domain.Metadata, eps []domain.EpisodeView) []int {
	taken := map[int]bool{} // with a season of its own, or settled
	settled := map[int]bool{}
	if main := max(1, Season(m, eps)); m.Subject.ID > 0 {
		taken[main] = true
		settled[main] = m.Origin == domain.OriginManual
	}
	for _, l := range m.More {
		taken[l.Season] = true
		settled[l.Season] = settled[l.Season] || l.Subject.ID == 0 || l.Origin == domain.OriginManual
	}
	places := New(m, eps)
	next, total := places.end()
	var out []int
	for _, v := range regular(eps) {
		if _, ok := places.FindEpisode(v); ok {
			continue
		}
		number, absolute := numbers(v.Episode)
		season := SeasonOf(v)
		beyond := season > 0 && places.sure[season] && number > places.counts[season]
		if season == 0 && !taken[next] {
			season, beyond = next-1, max(number, absolute) > total
		}
		if beyond && season > 0 && !settled[season] && !slices.Contains(out, season) {
			out = append(out, season)
		}
	}
	slices.Sort(out)
	return out
}
