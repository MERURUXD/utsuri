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

// Called outside follows.mu. Account may wait on the vault. Never hold the
// vault across SQLite reads, and reject an owner switch during a read.
func (a *App) followSync(ctx context.Context, subject int) (followSyncState, error) {
	me, _, err := a.Account(ctx)
	if err != nil {
		return followSyncState{}, err
	}
	return a.followSyncFor(ctx, me.ID, subject)
}

// List and scheduler passes share one account lookup across all subjects.
// Owner zero has its own offline collection, including holds and drops.
func (a *App) followSyncFor(ctx context.Context, owner, subject int) (followSyncState, error) {
	r, err := a.SyncRecord(ctx, owner, subject)
	if err != nil {
		return followSyncState{}, err
	}
	a.account.vault.Lock()
	current := a.account.owner
	a.account.vault.Unlock()
	if current != owner || ctx.Err() != nil {
		return followSyncState{}, domain.E(domain.CodeCanceled, "follow account", ctx.Err())
	}
	var state followSyncState
	switch domain.CollectionType(r.Status.Value) {
	case domain.OnHold, domain.Dropped:
		state.Paused = true
	}
	if !r.Missing && len(r.Episodes) != 0 {
		state.Watched = make(map[int]bool)
		for id, e := range r.Episodes {
			if id > 0 && e != nil && e.Value == 2 && e.Conflict == nil {
				state.Watched[id] = true
			}
		}
	}
	return state, nil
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
