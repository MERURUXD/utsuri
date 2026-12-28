package domain

import "time"

// ArtworkRecord keeps remote paths so a missing file can be fetched again.
type ArtworkRecord struct {
	CheckedAt time.Time `json:"-"`
	Partial   bool      // something was missing: ask again soon
	Main      int       // the subject of the series when this was learned, 0 for none
	Links     []int     // all its subjects then
	Subject   int       // the one that led to the work
	Type      string    // "tv" or "movie"
	ID        int       // at TMDB
	Backdrop  string
	Logos     []string
	Targets   map[int][]ArtTarget     // by subject
	Seasons   map[string][]ArtEpisode // by "work/season"
}

// ArtTarget is what a subject covers at TMDB: a film, a show, one season of it,
// or the episodes from Episode to EpisodeEnd of that.
type ArtTarget struct {
	Type                string
	ID                  int
	Season              *int
	Episode, EpisodeEnd int
}

type ArtEpisode struct {
	Number         int
	AirDate, Still string
}
