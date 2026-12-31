package app

import (
	"context"

	"utsuri/internal/domain"
)

// followSyncState is a local snapshot for one exact Bangumi subject and the
// currently signed-in account. No titles, episode numbers or progress counts.
type followSyncState struct {
	Paused  bool         // on hold or dropped
	Watched map[int]bool // exact Bangumi episode IDs
}

// Temporary integration stub. Replace the zero result with a local sync-store
// read. Signed out or no record means zero; a read failure must return an error
// so a background check cannot silently proceed. Never start a network sync.
func (a *App) followSync(ctx context.Context, subject int) (followSyncState, error) {
	if read := a.follows.readSync; read != nil {
		return read(ctx, subject)
	}
	return followSyncState{}, nil
}

func (s followSyncState) apply(f *domain.Follow) {
	f.SyncPaused = s.Paused
	count := make(map[int]int)
	if len(s.Watched) != 0 {
		for _, e := range f.Episodes {
			count[e.ID]++
		}
	}
	for i := range f.Episodes {
		e := &f.Episodes[i]
		e.RemoteWatched = e.ID > 0 && count[e.ID] == 1 && s.Watched[e.ID]
	}
}
