package domain

import "time"

// SeriesFilter narrows a poster-wall query.
type SeriesFilter string

const (
	FilterAll       SeriesFilter = ""
	FilterUnwatched SeriesFilter = "unwatched"
	FilterWatching  SeriesFilter = "watching"
	FilterWatched   SeriesFilter = "watched"
	FilterFavorite  SeriesFilter = "favorite"
)

// SeriesSort orders a poster-wall query.
type SeriesSort string

const (
	SortTitle       SeriesSort = ""
	SortRecentWatch SeriesSort = "recent_watch"
	SortRecentAdded SeriesSort = "recent_added"
	SortYear        SeriesSort = "year"
)

// SeriesQuery selects series. Text matches titles, original titles and aliases.
type SeriesQuery struct {
	Text   string
	Filter SeriesFilter
	Sort   SeriesSort
	Limit  int // <=0 means no limit
	Offset int
}

// SeriesCard is everything a poster needs. Counts exclude extras.
type SeriesCard struct {
	Series        Series
	Episodes      int
	Watched       int
	Playable      int // episodes with an available source
	Next          *Episode
	LastWatchedAt *time.Time
}

// AssetView is an asset with its locations and exact progress.
type AssetView struct {
	Asset    MediaAsset
	Sources  []MediaSource
	Path     string // absolute path of an available source, "" when offline
	Progress *PlaybackProgress
}

// EpisodeView is an episode with its watched state and its versions.
type EpisodeView struct {
	Episode Episode
	Season  *Season
	Watch   EpisodeWatch
	Assets  []AssetView
}

// ContinueItem is a resumable or next-up entry. Series and Episode are nil for
// unidentified videos.
type ContinueItem struct {
	Series   *Series
	Episode  *Episode
	Asset    AssetView
	Resume   time.Duration
	LastSeen time.Time
}

// HistoryItem is a history row with display data.
type HistoryItem struct {
	History WatchHistory
	Series  *Series
	Episode *Episode
	Name    string // original file name
}
