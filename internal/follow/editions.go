package follow

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"utsuri/internal/domain"
	"utsuri/internal/parser"
)

var (
	header       = regexp.MustCompile(`^[【「\[]\s*([^】」\]]{1,100})\s*[】」\]]`)
	promotion    = regexp.MustCompile(`(?i)新番|[0-9]+\s*月|招募|季度|年[春夏秋冬]|^\s*(?:TV|动画|動畫|国漫|國漫|日漫|番剧|番劇|动漫|動漫|简|簡|繁|日|中字|字幕|内封|內封|内嵌|內嵌|\d+)\s*$`)
	extraRelease = regexp.MustCompile(`(?i)全[话話集卷]|[全共]\s*\d+|[双雙多两兩]\s*[话話集]|[连連]播|打包|合[本并併]|[总總]集|特[别別][篇編编]|` +
		`\b(?:pack|box[ ._-]*set|specials?|ncop|nced|ova|oad|sp)\d*\b|(?:^|[\[【\s])\d+\s*[话話集]?\s*全`)
	subtitleForms = strings.NewReplacer("內", "内", "掛", "挂", "軟", "软", "體", "体")
	subtitleTags  = []struct {
		tag   *regexp.Regexp
		value string
	}{
		{regexp.MustCompile(`(?i)内封|软字幕|(?:^|[^a-z0-9])soft[ ._-]*subs?(?:[^a-z0-9]|$)`), "soft"},
		{regexp.MustCompile(`(?i)内嵌|硬字幕|(?:^|[^a-z0-9])hard[ ._-]*subs?(?:[^a-z0-9]|$)`), "hard"},
		{regexp.MustCompile(`外挂`), "external"},
	}
)

// ReleaseGroup is for manual choices only. A publisher's credit is
// authoritative, including a joint credit. Never use inferred names to
// widen the rules of a running follow.
func ReleaseGroup(r domain.TorrentRelease) string {
	if group := strings.TrimSpace(r.Group); group != "" {
		return group
	}
	if len(r.Title) > 8192 {
		return ""
	}
	name := strings.TrimSpace(norm.NFKC.String(r.Title))
	for {
		m := header.FindStringSubmatch(name)
		if m == nil {
			return ""
		}
		group := strings.TrimSpace(m[1])
		if promotion.MatchString(group) {
			name = strings.TrimSpace(name[len(m[0]):])
			continue
		}
		parsed := parser.Parse(name, nil)
		if group == "" || parsed.Release.Group != group || parsed.Title == "" ||
			!strings.ContainsFunc(group, unicode.IsLetter) || strings.ContainsFunc(group, unicode.IsControl) ||
			collection.MatchString(group) || extraRelease.MatchString(group) {
			return ""
		}
		return group
	}
}

func SameGroup(a, b string) bool { return groupKey(a) == groupKey(b) }

// Edition ties one single-episode release to the full subject listing. A
// newer revision can supersede its own version, never a different language.
type Edition struct {
	Episode  int
	Version  domain.DownloadVersion
	Release  domain.TorrentRelease
	revision int
}

func (s Season) singleEpisode(t title, eps []domain.FollowEpisode, published time.Time) domain.FollowEpisode {
	if !s.accepts(t) || t.number <= 0 || t.season && s.Number == 0 {
		return domain.FollowEpisode{}
	}
	// Do not break ties with a publication date or by removing episodes
	// already owned. Only SxxExx explicitly names a season-local number.
	t.season = false
	i := t.index(eps, time.Time{}, s)
	if i < 0 || !published.IsZero() && t.index(eps, published, s) != i || t.absolute > 0 && t.absolute != s.Sort(eps[i]) {
		return domain.FollowEpisode{}
	}
	return eps[i]
}

// QueuedNumber resolves a single title or file from a task without a receipt.
func (s Season) QueuedNumber(p parser.Result, eps []domain.FollowEpisode) float64 {
	return s.singleEpisode(parsedTitle(p), eps, time.Time{}).Number
}

func ReleaseEpisode(r domain.TorrentRelease, eps []domain.FollowEpisode, season int) int {
	return Season{Number: season}.ReleaseEpisode(r, eps)
}

func (s Season) ReleaseEpisode(r domain.TorrentRelease, eps []domain.FollowEpisode) int {
	return s.singleEpisode(readPublication(r), eps, r.Published).ID
}

func versionOf(r domain.TorrentRelease, tags domain.Release) (domain.DownloadVersion, bool) {
	name := subtitleForms.Replace(norm.NFKC.String(r.Title))
	if tags.Resolution == "" && pixels.MatchString(name) {
		return domain.DownloadVersion{}, false
	}
	var subtitles string
	for _, form := range subtitleTags {
		if form.tag.MatchString(name) {
			if subtitles != "" && subtitles != form.value {
				return domain.DownloadVersion{}, false
			}
			subtitles = form.value
		}
	}
	slices.Sort(tags.SubtitleLangs)
	return domain.DownloadVersion{
		Group: r.Group, Resolution: tags.Resolution, Languages: strings.Join(tags.SubtitleLangs, ","),
		Subtitles: subtitles, VideoCodec: tags.VideoCodec, Source: tags.Source, BitDepth: tags.BitDepth,
	}, true
}

// Editions accepts the results of a subject lookup only. Anonymous and
// conflicting publications are still available in the raw resource list.
func Editions(eps []domain.FollowEpisode, season int, releases []domain.TorrentRelease) []Edition {
	return Season{Number: season}.Editions(eps, releases)
}

func (s Season) Editions(eps []domain.FollowEpisode, releases []domain.TorrentRelease) []Edition {
	byHash := make(map[string]Edition)
	groups := make(map[string]string)
	for _, r := range releases {
		if r.Hash == "" {
			continue
		}
		t := readPublication(r)
		id := s.singleEpisode(t, eps, r.Published).ID
		group := groupKey(r.Group)
		if group == "" || id <= 0 {
			byHash[r.Hash] = Edition{}
			continue
		}
		if groups[group] == "" {
			groups[group] = r.Group
		}
		r.Group = groups[group]
		version, ok := versionOf(r, t.tags)
		if old, seen := byHash[r.Hash]; !ok || seen && (old.Episode != id || old.Version != version) {
			byHash[r.Hash] = Edition{}
			continue
		}
		byHash[r.Hash] = Edition{Episode: id, Version: version, Release: r, revision: t.tags.Version}
	}
	var out []Edition
	for _, e := range byHash {
		if e.Episode > 0 {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b Edition) int {
		return best(candidate{release: a.Release, version: a.revision}, candidate{release: b.Release, version: b.revision})
	})
	return out
}
