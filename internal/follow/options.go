package follow

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"utsuri/internal/domain"
)

// Options describes what a user can choose from.
func Options(releases []domain.TorrentRelease, m domain.Metadata, now time.Time) domain.FollowOptions {
	var f domain.Follow
	Refresh(&f, m, now)
	s := Season{Number: m.Season}
	if s.Number == 0 {
		s = subjectSeason(m.Subject)
	}
	return s.Options(releases, f, now)
}

func (s Season) Options(releases []domain.TorrentRelease, f domain.Follow, now time.Time) domain.FollowOptions {
	var out domain.FollowOptions
	for _, e := range f.Episodes {
		if Aired(e, now) {
			out.Aired = e.Number
		} else if out.Next == 0 && !air(e).IsZero() {
			out.Next = e.Number
		}
	}
	groups := map[string]*domain.FollowGroup{}
	count := map[string]int{}
	seen := map[string]bool{}
	for _, r := range releases {
		key := groupKey(r.Group)
		if key == "" || (r.Hash != "" && seen[r.Hash]) {
			continue
		}
		t := readPublication(r)
		if !s.accepts(t) || t.number <= 0 {
			continue
		}
		seen[r.Hash] = true
		g := groups[key]
		if g == nil {
			g = &domain.FollowGroup{Name: r.Group}
			groups[key] = g
		}
		count[g.Name]++
		if res := t.tags.Resolution; res != "" && !slices.Contains(g.Resolutions, res) {
			g.Resolutions = append(g.Resolutions, res)
		}
		for _, lang := range t.tags.SubtitleLangs {
			if (lang == "zh-Hans" || lang == "zh-Hant") && !slices.Contains(g.Languages, lang) {
				g.Languages = append(g.Languages, lang)
			}
		}
		n := t.number
		if i := t.index(f.Episodes, r.Published, s); i >= 0 {
			n = f.Episodes[i].Number
		} else if len(f.Episodes) > 0 {
			n = 0
		}
		if n > g.Latest || (n == g.Latest && r.Published.After(g.LatestAt)) {
			g.Latest, g.LatestAt = n, r.Published
		}
	}
	for _, g := range groups {
		slices.Sort(g.Languages)
		slices.SortFunc(g.Resolutions, func(a, b string) int {
			x, _ := strconv.Atoi(strings.TrimSuffix(a, "p"))
			y, _ := strconv.Atoi(strings.TrimSuffix(b, "p"))
			return cmp.Compare(y, x)
		})
		out.Groups = append(out.Groups, *g)
	}
	slices.SortFunc(out.Groups, func(a, b domain.FollowGroup) int {
		return cmp.Or(cmp.Compare(count[b.Name], count[a.Name]), b.LatestAt.Compare(a.LatestAt), cmp.Compare(a.Name, b.Name))
	})
	return out
}
