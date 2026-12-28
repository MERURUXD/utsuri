package domain

import "time"

// SeriesFilter narrows a poster-wall query. The catalog compares only what the
// library has; app.App also knows of episodes still to come.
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
	Playable      int  // episodes with an available source
	Started       bool // an episode was left in the middle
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
	Arrived  time.Time // when the library got the episode
}

// New reports whether an episode came in after its series was last watched.
func (c ContinueItem) New() bool { return c.Resume == 0 && c.Arrived.After(c.LastSeen) }

// Away reports whether the file cannot be reached.
func (c ContinueItem) Away() bool { return c.Asset.Path == "" }

// HistoryItem is a history row with display data.
type HistoryItem struct {
	History WatchHistory
	Series  *Series
	Episode *Episode
	Name    string // original file name
}

// FileState says whether what was played can be played again.
type FileState string

const (
	FileReady   FileState = ""
	FileMissing FileState = "missing"
	FileOffline FileState = "offline" // on a disk that is not connected
)

// Play is a history row with what follows from the rows before it and from the
// library as it is now.
type Play struct {
	HistoryItem
	Length   time.Duration // of the file, 0 when unknown
	Finished bool          // it stopped at the end
	Again    bool          // an earlier play still in the history had finished
	Seen     bool          // the episode is watched or begun, so its still tells nothing new
	File     FileState     // of any version of the episode
}
