package app

import (
	"context"
	"time"

	"utsuri/internal/domain"
)

// near is how many days an episode may be off the weekday its series airs on:
// late at night the calendar and the episode list often name different days.
const near = 3

// apart is how many days lie between an ISO date and the day of day.
func apart(date string, day time.Time) (int, bool) {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return 0, false
	}
	y, m, d := day.Date()
	n := int(t.Sub(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	return max(n, -n), true
}

// Airing is the episode of a subject that is on around day, with what the
// library has of it. It asks nothing online, and reports false when the dates
// known do not tell.
func (a *App) Airing(ctx context.Context, id domain.SeriesID, subject int, day time.Time) (SeasonEpisode, bool, error) {
	m, err := a.Metadata(ctx, id)
	if err != nil {
		return SeasonEpisode{}, false, err
	}
	listed := map[int]bool{}
	for _, e := range episodesOf(m, subject) {
		if e.Kind == domain.EpisodeRegular {
			listed[e.ID] = true
		}
	}
	if len(listed) == 0 {
		return SeasonEpisode{}, false, nil
	}
	eps, err := a.Episodes(ctx, id)
	if err != nil {
		return SeasonEpisode{}, false, err
	}
	var best SeasonEpisode
	least, found := near+1, false
	seen := func(e SeasonEpisode) bool { return e.Local != nil && e.Local.Watch.Watched }
	for _, season := range a.Seasons(eps, m) {
		for _, e := range season.Episodes {
			if e.Online.ID == 0 || !listed[e.Online.ID] {
				continue
			}
			// Of two on the same day, the one still to be seen counts.
			if n, ok := apart(e.Online.AirDate, day); ok && (n < least || found && n == least && seen(best) && !seen(e)) {
				best, least, found = e, n, true
			}
		}
	}
	return best, found, nil
}

// FollowAiring is the episode of a followed subject that is on around day.
func (a *App) FollowAiring(f domain.Follow, day time.Time) (domain.FollowEpisode, bool) {
	var best domain.FollowEpisode
	least := near + 1
	for _, e := range f.Episodes {
		if n, ok := apart(e.AirDate, day); ok && n < least {
			best, least = e, n
		}
	}
	return best, least <= near
}
