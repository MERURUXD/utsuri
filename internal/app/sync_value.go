package app

import (
	"context"
	"time"

	"utsuri/internal/domain"
)

func setValue(v *domain.SyncValue, value int, auto bool, at time.Time) {
	if !at.After(v.Changed) {
		at = v.Changed.Add(time.Nanosecond)
	}
	v.Value, v.Auto, v.Changed, v.Conflict = value, auto, at, nil
	v.Dirty = v.Sent != nil || value != v.Base || !v.Known && !auto
}

// Observe compares with the common ancestor, not wall clocks. Bangumi's
// subject timestamp need not change on either a rating or an episode edit.
func observe(v *domain.SyncValue, remote int, at time.Time) {
	if v.Sent != nil {
		if *v.Sent == remote {
			v.Base, v.Known = remote, true
		}
		v.Sent = nil
	}
	switch {
	case v.Dirty && remote != v.Value && v.Conflict != nil:
		v.Conflict = &remote
		return
	case v.Dirty && remote != v.Value && remote != v.Base && !v.Auto:
		v.Conflict = &remote
		return
	case v.Dirty && remote == v.Base && remote != v.Value:
		v.Conflict = nil
		return
	}
	if remote != v.Value || v.Changed.IsZero() {
		v.Changed = at
	}
	v.Base, v.Value, v.Known, v.Dirty, v.Conflict = remote, remote, true, false, nil
}

func (a *App) editCollection(ctx context.Context, id int, edit func(*domain.SyncRecord)) error {
	me, _, err := a.Account(ctx)
	if err != nil {
		return err
	}
	err = a.EditSync(ctx, me.ID, []int{id}, 0, func(r *domain.SyncRecord) { r.Failure = ""; edit(r) })
	if err == nil {
		a.wakeFollows()
		a.wakeSync()
	}
	return err
}

// SetCollection also works signed out. A new local entry is never assigned to
// the next person to log in without a separate import decision.
func (a *App) SetCollection(ctx context.Context, subject domain.Subject, kind domain.CollectionType) error {
	if subject.ID <= 0 || kind < domain.Wish || kind > domain.Dropped {
		return domain.E(domain.CodeInvalidArgument, "collection", nil)
	}
	return a.editCollection(ctx, subject.ID, func(r *domain.SyncRecord) {
		if subject.Title != "" || r.Subject.Title == "" {
			r.Subject = subject
		}
		if r.Missing && r.Status.Base == 0 {
			r.Missing = false
		}
		setValue(&r.Status, int(kind), false, a.d.Clock())
	})
}

func (a *App) SyncOptions(ctx context.Context) (domain.SyncOptions, error) {
	me, _, err := a.Account(ctx)
	if err != nil {
		return domain.SyncOptions{}, err
	}
	status, err := a.SyncState(ctx, me.ID)
	return status.Options, err
}

func (a *App) updateStatus(ctx context.Context, owner int, change func(*domain.SyncStatus)) error {
	a.statusMu.Lock()
	defer a.statusMu.Unlock()
	status, err := a.SyncState(ctx, owner)
	if err != nil {
		return err
	}
	change(&status)
	return a.SaveSyncState(ctx, owner, status)
}

func (a *App) SetSyncOptions(ctx context.Context, options domain.SyncOptions) error {
	me, _, err := a.Account(ctx)
	if err != nil {
		return err
	}
	err = a.updateStatus(ctx, me.ID, func(v *domain.SyncStatus) { v.Options = options })
	if err == nil {
		a.account.vault.Lock()
		if me.ID == a.currentOwner() {
			a.account.renew()
		}
		a.account.vault.Unlock()
		a.wakeSync()
	}
	return err
}

type SyncConflict struct {
	Account, Subject, Episode int
	Rating                    bool
	Local, Remote             int
}

func (a *App) SyncConflicts(ctx context.Context) ([]SyncConflict, error) {
	me, _, err := a.Account(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := a.SyncRecords(ctx, me.ID, true)
	var result []SyncConflict
	for _, r := range rows {
		add := func(v domain.SyncValue, ep int, rating bool) {
			if v.Conflict != nil {
				result = append(result, SyncConflict{me.ID, r.Subject.ID, ep, rating, v.Value, *v.Conflict})
			}
		}
		add(r.Status, 0, false)
		add(r.Score, 0, true)
		for id, e := range r.Episodes {
			add(e.SyncValue, id, false)
		}
	}
	return result, err
}

func (a *App) ResolveSyncConflict(ctx context.Context, c SyncConflict, keepLocal bool) error {
	me, _, err := a.Account(ctx)
	if err != nil {
		return err
	}
	if c.Account != me.ID || c.Subject <= 0 {
		return domain.E(domain.CodeConflict, "collection changed", nil)
	}
	resolved := false
	var targets map[int]domain.EpisodeID
	if c.Episode != 0 {
		targets, err = a.localTargets(ctx, c.Subject)
		if err != nil {
			return err
		}
	}
	err = a.EditMappedSync(ctx, me.ID, c.Subject, targets, func(r *domain.SyncRecord) {
		v := &r.Status
		if c.Rating {
			v = &r.Score
		} else if c.Episode != 0 {
			ep := r.Episodes[c.Episode]
			if ep == nil {
				return
			}
			v = &ep.SyncValue
		}
		if v.Conflict == nil || *v.Conflict != c.Remote || v.Value != c.Local {
			return
		}
		if v == &r.Status && c.Remote == 0 {
			r.Missing = false
			if !keepLocal {
				r.Score = domain.SyncValue{}
				r.Episodes = nil
			}
		}
		v.Base, v.Known = c.Remote, true
		value := c.Remote
		if keepLocal {
			value = c.Local
		}
		setValue(v, value, false, a.d.Clock())
		resolved = true
	})
	if err != nil {
		return err
	}
	if !resolved {
		return domain.E(domain.CodeConflict, "collection changed", nil)
	}
	a.wakeFollows()
	a.wakeSync()
	return nil
}
