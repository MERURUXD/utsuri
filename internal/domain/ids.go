// Package domain holds Utsuri's entities and rules. It depends only on the
// standard library and knows nothing about storage, playback engines or UI.
package domain

// Internal identifiers. External service identifiers are never used as keys;
// they are mapped through ExternalID.
type (
	SeriesID  int64
	SeasonID  int64
	EpisodeID int64
	AssetID   int64
	SourceID  int64
	RootID    int64
	HistoryID int64
)
