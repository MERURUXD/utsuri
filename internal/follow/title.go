package follow

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
	"utsuri/internal/parser"
)

func groupKey(s string) string {
	// Keep punctuation, especially the separator in a joint credit.
	return strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(s))), "")
}

type title struct {
	tags           domain.Release
	number         float64
	absolute       float64
	seasonNumber   int
	season, ignore bool
	within         bool // the season is part of the number, as in S02E05
}

// Season supplies the series numbering for one subject. When linked, Local
// maps subject numbers to season numbers. Zero means the order is unknown.
type Season struct {
	Number int // zero for an unscoped listing, negative for conflicting links
	Local  map[float64]float64
	Whole  map[float64]float64 // continuing numbers from this library snapshot only
}

// LocalNumber is the season-local reading used by SxxExx releases.
func (s Season) LocalNumber(e domain.FollowEpisode) float64 {
	if s.Local != nil {
		return s.Local[e.Number]
	}
	return e.Number
}

// Sort keeps inferred numbers out of saved follows. A correction to a
// different season can change them without refreshing this subject.
func (s Season) Sort(e domain.FollowEpisode) float64 {
	if n := s.Whole[e.Number]; n > 0 && (e.Sort == 0 || e.Sort == e.Number) {
		return n
	}
	return e.Sort
}

// Without library placement, honor explicit season markers on the subject.
func subjectSeason(sub domain.Subject) Season {
	for _, name := range append([]string{sub.Title, sub.Original}, sub.Aliases...) {
		if p := parser.Parse(name, nil); p.Season != nil {
			return Season{Number: *p.Season}
		}
	}
	return Season{}
}

func (s Season) accepts(t title) bool {
	return !t.ignore && (!t.season || s.Number == 0 || t.seasonNumber == s.Number)
}

// Published ranges may have separate brackets or markers around each
// endpoint, e.g. [05] + [06] or 第01话至第12话. Exclude these even when
// the filename grammar recognizes just one endpoint.
const (
	endpoint  = `\d{1,4}(?:v\d+)?`
	first     = `(?:^|[^a-z0-9]|\bep?|s\d+e)` + endpoint + `\s*[集话話]?\s*[]】)]?`
	separator = `\s*(?:[-–—~〜至到+&,、/]|\]\s*\[)\s*`
	last      = `[【[(]?\s*(?:第|s\d+e|ep?)?\s*` + endpoint + `(?:[^a-z0-9]|$)`
)

var (
	explicit   = regexp.MustCompile(`(?i)(?:[【\[]\s*\d+(?:\.\d+)?(?:v\d+)?\s*[]】]|第\s*\d+\s*[话話集回]|\b(?:s\d+)?ep?\d+| - \d+)`)
	shortLang  = regexp.MustCompile(`[【\[]\s*([简簡繁])\s*[]】]`)
	pixels     = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(360|480|540|576|720|900|1080|1440|2160|4320)p\b`)
	collection = regexp.MustCompile(`(?i)合[集輯辑]|全集|全\s*\d+\s*[集话話]|总集篇|總集篇|一[举舉]放送|\b(?:batch|complete|collection|extras?|recap|op|ed|ova|oad|sp)\d*\b`)
	inSeason   = regexp.MustCompile(`(?i)\bs\d+e\d`)
	span       = regexp.MustCompile(`(?i)` + first + separator + last)
	preview    = regexp.MustCompile(`(?i)[预預予]告|\bpreview\b`)
	// A part in the subject name (e.g. "Sky Part 2 [01]") is legitimate.
	segment = regexp.MustCompile(`(?i)` + first + `(?:\s*[【\[][^】\]]*[]】])*[ ._\-【\[(]*` +
		`(?:[上中下前后後](?:[篇編编半集]|[]】)])|(?:part|pt)\.?\s*\d+\b)`)
)

// One hash can have contradictory labels across publication feeds.
// Keep it visible in manual search, but never infer an episode from it.
func readPublication(r domain.TorrentRelease) title {
	if r.Ambiguous || len(r.Title) > 8192 {
		return title{ignore: true}
	}
	return readTitle(r.Title)
}

func readTitle(s string) title {
	return parsedTitle(parser.Parse(s, nil))
}

func parsedTitle(p parser.Result) title {
	if len(p.Raw) > 8192 {
		return title{ignore: true}
	}
	normalized := norm.NFKC.String(p.Raw)
	if p.Kind != domain.EpisodeRegular || len(p.Episodes) > 1 || collection.MatchString(normalized) || extraRelease.MatchString(normalized) ||
		span.MatchString(normalized) || preview.MatchString(normalized) || segment.MatchString(normalized) {
		return title{ignore: true}
	}
	t := title{tags: p.Release, season: p.Season != nil, within: inSeason.MatchString(normalized)}
	if p.Season != nil {
		t.seasonNumber = *p.Season
	}
	if len(p.Absolute) == 1 {
		t.absolute = p.Absolute[0]
	}
	// Find already scoped the releases to one subject. A missing series
	// name is harmless with an explicit marker. A season marker also
	// settles the parser's doubt about local numbers above 26.
	certain := p.Confidence >= parser.MinConfidence
	if !certain && (t.season || explicit.MatchString(normalized)) {
		certain = true
		for _, reason := range p.Reasons {
			if reason != parser.AmbiguousNoTitle && reason != parser.AmbiguousAbsoluteNumber {
				certain = false
			}
		}
	}
	if len(p.Episodes) == 1 && certain {
		t.number = p.Episodes[0]
	}
	// The parser requires a longer Chinese tag and keeps only the last
	// resolution. A conflicting pair cannot satisfy a resolution rule.
	for _, m := range shortLang.FindAllStringSubmatch(normalized, -1) {
		lang := "zh-Hans"
		if m[1] == "繁" {
			lang = "zh-Hant"
		}
		if !slices.Contains(t.tags.SubtitleLangs, lang) {
			t.tags.SubtitleLangs = append(t.tags.SubtitleLangs, lang)
		}
	}
	for _, m := range pixels.FindAllStringSubmatch(normalized, -1) {
		if m[1]+"p" != t.tags.Resolution {
			t.tags.Resolution = ""
			break
		}
	}
	return t
}

// Resolve before looking at ownership. Even an episode already taken can
// explain a continuing number that also names a later, wanted episode.
func (t title) index(eps []domain.FollowEpisode, published time.Time, season Season) int {
	if t.within {
		i := only(t.find(eps, published, season.LocalNumber))
		if i >= 0 && t.absolute > 0 && t.absolute != season.Sort(eps[i]) {
			return -1
		}
		return i
	}
	number := t.find(eps, published, func(e domain.FollowEpisode) float64 { return e.Number })
	sort := t.find(eps, published, season.Sort)
	if t.season && len(number) > 0 {
		// Groups name the season and still number on from the last one, so
		// Sort counts too, but only where the other reading is impossible.
		return only(number)
	}
	for _, i := range sort {
		if !slices.Contains(number, i) {
			number = append(number, i)
		}
	}
	return only(number)
}

func only(found []int) int {
	if len(found) != 1 {
		return -1
	}
	return found[0]
}

func (t title) find(eps []domain.FollowEpisode, published time.Time, by func(domain.FollowEpisode) float64) (found []int) {
	for i, e := range eps {
		if t.number <= 0 || by(e) != t.number {
			continue
		}
		if start := air(e); !published.IsZero() && !start.IsZero() && published.Before(start.Add(-36*time.Hour)) {
			continue
		}
		found = append(found, i)
	}
	return found
}

func (t title) fit(r domain.TorrentRelease, rule domain.FollowRule) (candidate, bool) {
	c := candidate{release: r, version: t.tags.Version, certain: true}
	if rule.Resolution != "" && rule.Resolution != t.tags.Resolution {
		if t.tags.Resolution != "" {
			return candidate{}, false
		}
		c.certain = false
	}
	langs := t.tags.SubtitleLangs
	if rule.Language != "" {
		c.explicitLanguage = slices.Contains(langs, rule.Language)
		if !c.explicitLanguage {
			if slices.Contains(langs, "zh-Hans") || slices.Contains(langs, "zh-Hant") || (len(langs) > 0 && !slices.Contains(langs, "zh")) {
				return candidate{}, false
			}
			c.certain = false
		}
	}
	return c, true
}
