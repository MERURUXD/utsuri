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
	season, ignore bool
	within         bool // the season is part of the number, as in S02E05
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
)

func readTitle(s string) title {
	p := parser.Parse(s, nil)
	normalized := norm.NFKC.String(s)
	if p.Kind != domain.EpisodeRegular || len(p.Episodes) > 1 || collection.MatchString(normalized) || span.MatchString(normalized) {
		return title{ignore: true}
	}
	t := title{tags: p.Release, season: p.Season != nil, within: inSeason.MatchString(normalized)}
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
func (t title) index(eps []domain.FollowEpisode, published time.Time) int {
	number := t.find(eps, published, func(e domain.FollowEpisode) float64 { return e.Number })
	if t.within {
		return only(number)
	}
	sort := t.find(eps, published, func(e domain.FollowEpisode) float64 { return e.Sort })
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
