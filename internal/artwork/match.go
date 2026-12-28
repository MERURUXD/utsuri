package artwork

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"utsuri/internal/domain"
)

// Work refuses a subject that spans several shows.
func Work(targets []domain.ArtTarget) (string, int) {
	var tv, movie int
	for _, t := range targets {
		if t.Type == "tv" {
			if tv != 0 && tv != t.ID {
				return "", 0
			}
			tv = t.ID
		} else if movie == 0 {
			movie = t.ID
		} else if movie != t.ID {
			movie = -1
		}
	}
	if tv > 0 {
		return "tv", tv
	}
	if movie > 0 {
		return "movie", movie
	}
	return "", 0
}

func SeasonKey(t domain.ArtTarget) string { return fmt.Sprintf("%d/%d", t.ID, *t.Season) }

func dates(raw string) []string {
	t, err := time.Parse(time.DateOnly, raw)
	if err != nil {
		return nil
	}
	return []string{raw, t.Add(-24 * time.Hour).Format(time.DateOnly), t.Add(24 * time.Hour).Format(time.DateOnly)}
}

// inStep says that two lists of one length agree on every date. Then their
// order holds, also where a whole season came out on one day.
func inStep(regular []domain.SubjectEpisode, rows []domain.ArtEpisode) bool {
	for i, e := range regular {
		if rows[i].AirDate == "" || !slices.Contains(dates(e.AirDate), rows[i].AirDate) {
			return false
		}
	}
	return true
}

// Match restricts both date and order comparisons to this subject's targets.
func Match(r domain.ArtworkRecord, sub domain.Subject, regular []domain.SubjectEpisode) map[int]string {
	targets := r.Targets[sub.ID]
	if kind, _ := Work(targets); kind != "tv" {
		return nil
	}
	type slot struct{ season, number int }
	seen := map[slot]bool{}
	var candidates []domain.ArtEpisode
	for _, t := range targets {
		if t.Type != "tv" || t.Season == nil {
			continue
		}
		rows, ok := r.Seasons[SeasonKey(t)]
		if !ok {
			return nil
		}
		for _, e := range rows {
			if t.Episode > 0 && (e.Number < t.Episode || e.Number > cmp.Or(t.EpisodeEnd, t.Episode)) {
				continue
			}
			k := slot{*t.Season, e.Number}
			if !seen[k] {
				candidates = append(candidates, e)
				seen[k] = true
			}
		}
	}
	// Index a whole subject once, including episodes absent from the library.
	byDate := map[string][]int{}
	for i, c := range candidates {
		if c.AirDate != "" {
			byDate[c.AirDate] = append(byDate[c.AirDate], i)
		}
	}
	claims := map[string]int{}
	for _, e := range regular {
		claims[e.AirDate]++
	}
	out := map[int]string{}
	order := len(targets) == 1 && len(candidates) == len(regular) && (sub.Episodes == 0 || sub.Episodes == len(regular))
	if order {
		t := targets[0]
		order = t.Episode == 0 || cmp.Or(t.EpisodeEnd, t.Episode)-t.Episode+1 == len(regular)
	}
	ordered := slices.Clone(candidates)
	if order {
		slices.SortFunc(ordered, func(a, b domain.ArtEpisode) int { return cmp.Compare(a.Number, b.Number) })
	}
	if order && inStep(regular, ordered) {
		for i, e := range regular {
			out[e.ID] = ordered[i].Still
		}
		return out
	}
	for i, e := range regular {
		var near []int
		for _, date := range dates(e.AirDate) {
			near = append(near, byDate[date]...)
		}
		switch {
		case len(near) == 1:
			c := candidates[near[0]]
			// Ties cannot safely be broken by the ordering of the rows.
			count := claims[c.AirDate]
			if c.AirDate != e.AirDate {
				count = 0
				for _, date := range dates(c.AirDate) {
					count += claims[date]
				}
			}
			if count == 1 {
				out[e.ID] = c.Still
			}
		case len(near) == 0 && order:
			c := ordered[i]
			if e.AirDate != "" && c.AirDate != "" {
				continue
			}
			claimed := false
			for _, date := range dates(c.AirDate) {
				claimed = claimed || claims[date] > 0
			}
			if !claimed {
				out[e.ID] = c.Still
			}
		}
	}
	return out
}
