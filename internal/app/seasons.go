package app

import (
	"cmp"
	"slices"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

// Season is one season of a series, with what the library has of it and what
// Bangumi lists beyond that.
type Season struct {
	Number   int              // from 1; 0 for extras
	Subjects []domain.Subject // in order, several where Bangumi splits a season
	Episodes []SeasonEpisode  // by number
}

// SeasonEpisode has a Local, an Online with a non-zero ID, or both.
type SeasonEpisode struct {
	Number float64 // 0 when unknown
	Local  *domain.EpisodeView
	Online domain.SubjectEpisode
	Aired  bool // also when nobody knows the date
}

// Seasons arranges the episodes of a series, or without eps those Bangumi lists.
func (a *App) Seasons(eps []domain.EpisodeView, m domain.Metadata) []Season {
	today := a.d.Clock().In(time.FixedZone("Asia/Tokyo", 9*3600)).Format(time.DateOnly)
	places := numbering.New(m, eps)
	groups := map[int]*Season{}
	local := numbering.LocalSeason(eps)
	type key struct{ subject, episode int }
	placed := map[key]bool{}
	for i, v := range eps {
		row := SeasonEpisode{Local: &eps[i], Aired: true}
		n := 0
		if v.Episode.Kind == domain.EpisodeRegular {
			n = cmp.Or(numbering.SeasonOf(v), local)
			if v.Episode.Number != nil {
				row.Number = *v.Episode.Number
			} else if v.Episode.Absolute != nil {
				row.Number = *v.Episode.Absolute
			}
			if p, ok := places.FindEpisode(v); ok && !p.Doubt && p.Subject > 0 && p.Episode.ID > 0 {
				n = cmp.Or(numbering.SeasonOf(v), p.Season)
				row.Number = cmp.Or(places.SeasonNumber(p.Subject, p.Episode.ID), row.Number)
				k := key{p.Subject, p.Episode.ID}
				if !placed[k] {
					row.Online = p.Episode
					placed[k] = true
				}
			}
		}
		if groups[n] == nil {
			groups[n] = &Season{Number: n}
		}
		groups[n].Episodes = append(groups[n].Episodes, row)
	}
	for _, part := range numbering.Ordered(m, eps) {
		g := groups[part.Season]
		if g == nil && len(eps) == 0 { // nothing in the library to go by
			g = &Season{Number: part.Season}
			groups[part.Season] = g
		}
		if g == nil || part.Subject.ID <= 0 {
			continue
		}
		g.Subjects = append(g.Subjects, part.Subject)
		for _, e := range part.Episodes {
			if e.ID <= 0 || placed[key{part.Subject.ID, e.ID}] {
				continue
			}
			_, err := time.Parse(time.DateOnly, e.AirDate)
			g.Episodes = append(g.Episodes, SeasonEpisode{Online: e, Number: places.SeasonNumber(part.Subject.ID, e.ID), Aired: err != nil || e.AirDate <= today})
		}
	}
	var out []Season
	for n, g := range groups {
		if n == 0 {
			continue
		}
		slices.SortStableFunc(g.Episodes, func(a, b SeasonEpisode) int { return cmp.Compare(a.Number, b.Number) })
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b Season) int { return cmp.Compare(a.Number, b.Number) })
	if extras := groups[0]; extras != nil {
		out = append(out, *extras)
	}
	return out
}
