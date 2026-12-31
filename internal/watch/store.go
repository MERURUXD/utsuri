// Package watch turns playback updates into durable progress, history and
// watched state.
package watch

import (
	"context"
	"time"

	"utsuri/internal/domain"
)

// Checkpoint is persisted atomically, so progress and history never disagree
// after a crash.
type Checkpoint struct {
	Progress domain.PlaybackProgress
	History  domain.WatchHistory // ID must be set
	// Completed marks the episodes the asset belongs to at commit time, since it
	// may have been reassigned while playing. Each viewing count increments.
	Owner     *int // account at playback start, even if it changed before the checkpoint
	Completed bool
	At        time.Time
}

// Store is what tracking needs from persistence. Lookups of absent rows return
// (nil, nil).
type Store interface {
	EpisodesOfAsset(ctx context.Context, id domain.AssetID) ([]domain.Episode, error)
	Progress(ctx context.Context, id domain.AssetID) (*domain.PlaybackProgress, error)
	StartHistory(ctx context.Context, h domain.WatchHistory) (domain.HistoryID, error)
	// SaveCheckpoint keeps progress even when the history row has been deleted.
	SaveCheckpoint(ctx context.Context, c Checkpoint) error
	// RecoverHistory closes rows left open by a crash as EndInterrupted, using
	// their last checkpoint, and returns how many there were.
	RecoverHistory(ctx context.Context) (int, error)
	// SetWatched is the manual switch. Marking unwatched also clears the
	// resume progress of the episode's assets, unless an asset is shared with
	// other episodes.
	SetWatched(ctx context.Context, id domain.EpisodeID, watched bool, at time.Time) error
}
