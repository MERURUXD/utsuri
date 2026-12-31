package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"utsuri/internal/bangumi"
	"utsuri/internal/domain"
)

type syncMode int

const (
	syncPending syncMode = iota
	syncDetail
	syncScheduled
	syncFull
)

type collectionSync struct {
	*App
	ctx, session    context.Context
	owner           int
	username, token string
	options         domain.SyncOptions
	now             time.Time
	changed         bool
}

// RunCollectionSync belongs to the desk's job group. Sleep/wake and restarts
// require no persisted timer: the last successful checks live in SQLite.
func (a *App) RunCollectionSync(ctx context.Context, changed func()) {
	if a.Catalog == nil {
		return
	}
	delay := time.Duration(0)
	failures := 0
	generation := a.account.generation.Load()
	for ctx.Err() == nil {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-a.syncWake:
			// Coalesce bursts of marks, e.g. checking several episodes in a row.
			timer.Reset(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		case <-timer.C:
		}
		did, err := a.syncCollections(ctx, syncScheduled, 0)
		if current := a.account.generation.Load(); current != generation {
			generation, did = current, true
			a.wakeFollows()
		}
		if did && ctx.Err() == nil && changed != nil {
			changed()
		}
		delay = 10 * time.Second
		if err == nil {
			failures = 0
			continue
		}
		if ctx.Err() != nil {
			return
		}
		failures = min(6, failures+1)
		delay = min(10*time.Minute, delay<<failures)
		if domain.CodeOf(err) == domain.CodeInvalidState {
			delay = time.Hour
		}
		a.d.Logger.Warn("collection sync", "code", domain.CodeOf(err))
	}
}

func (a *App) SyncCollections(ctx context.Context) error {
	_, err := a.syncCollections(ctx, syncFull, 0)
	return err
}

func (a *App) syncCollections(ctx context.Context, mode syncMode, id int) (bool, error) {
	select {
	case a.syncGate <- struct{}{}:
		defer func() { <-a.syncGate }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	me, _, err := a.Account(ctx)
	if err != nil {
		return false, err
	}
	a.account.vault.Lock()
	life, owner := a.account.session, a.currentOwner()
	a.account.vault.Unlock()
	if me.ID != owner {
		return false, context.Canceled
	}
	status, err := a.SyncState(ctx, me.ID)
	if err != nil {
		return false, err
	}
	c := collectionSync{App: a, ctx: ctx, session: life, owner: me.ID, options: status.Options, now: a.d.Clock(), username: cmp.Or(me.Name, strconv.Itoa(me.ID))}
	defer func() {
		if c.changed {
			a.wakeFollows()
		}
	}()
	c.changed, err = a.collectWatch(ctx, c.owner, c.options)
	if err != nil || me.ID == 0 || !a.AccountAvailable() || c.options.Disabled {
		return c.changed, err
	}
	var cancel context.CancelFunc
	c.ctx, cancel = context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(life, cancel)
	defer stop()
	full := mode == syncFull || mode == syncScheduled && c.now.Sub(status.Full) >= day
	active := mode == syncScheduled && c.now.Sub(status.Active) >= 15*time.Minute
	var rows []domain.SyncRecord
	if full {
		rows, err = a.SyncRecords(c.ctx, c.owner, false)
	} else if mode != syncDetail && !active {
		rows, err = c.work(mode)
	}
	if err != nil || len(rows) == 0 && !full && !active && mode != syncDetail {
		return c.changed, err
	}
	c.token, err = a.Token(c.ctx)
	if err != nil {
		return c.changed, err
	}
	a.account.vault.Lock()
	same := life == a.account.session
	a.account.vault.Unlock()
	if !same || life.Err() != nil {
		return c.changed, context.Canceled
	}
	if mode == syncDetail {
		// A detail refresh is read-only, even if the user edits a score
		// while the response is on its way.
		row, e := a.d.OAuth.Collection(c.ctx, c.token, c.username, id)
		if domain.CodeOf(e) == domain.CodeNotFound {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		var refresh bool
		e = c.edit(id, func(r *domain.SyncRecord) {
			if !r.Score.Dirty && !r.Status.Dirty {
				c.mergeSubject(r, row)
				refresh = !r.Pending() && c.now.Sub(r.Checked) >= 15*time.Minute
			}
		})
		if e == nil && refresh {
			e = c.syncEpisodes(id, true)
		}
		return c.changed, e
	}
	var remote map[int]domain.Collection
	if full || active {
		remote, err = c.pullList(rows, full)
		if err != nil {
			return c.changed, err
		}
		rows, err = c.work(mode)
		if err != nil {
			return c.changed, err
		}
		err = a.updateStatus(c.ctx, c.owner, func(s *domain.SyncStatus) {
			if s.Full.IsZero() {
				c.changed = true
			}
			s.Active = c.now
			if full {
				s.Full = c.now
			}
		})
		if err != nil {
			return c.changed, err
		}
	}
	var first error
	for _, r := range rows {
		if r.Missing || r.Status.Value == 0 && !r.Pending() {
			continue
		}
		if mode == syncScheduled && r.Pending() && !retryable(r, c.now) {
			continue
		}
		id := r.Subject.ID
		var observed *domain.Collection
		if row, ok := remote[id]; ok {
			observed = &row
		}
		err = c.one(id, observed, mode != syncPending)
		if err == nil {
			continue
		}
		if c.ctx.Err() != nil {
			return c.changed, c.ctx.Err()
		}
		first = cmp.Or(first, err)
		code := domain.CodeOf(err)
		if e := a.EditSync(c.ctx, c.owner, []int{id}, 0, func(r *domain.SyncRecord) { r.Failure = code; r.Checked = c.now }); e != nil {
			return c.changed, e
		}
		var httpErr *bangumi.HTTPError
		if code == domain.CodeInvalidState || errors.As(err, &httpErr) && httpErr.StatusCode == 429 {
			break
		}
	}
	return c.changed, first
}

func (c *collectionSync) work(mode syncMode) ([]domain.SyncRecord, error) {
	rows, err := c.SyncRecords(c.ctx, c.owner, mode != syncFull)
	if err != nil || mode != syncScheduled {
		return rows, err
	}
	rows = slices.DeleteFunc(rows, func(r domain.SyncRecord) bool {
		return r.Missing || !retryable(r, c.now)
	})
	due, err := c.DueSync(c.ctx, c.owner, c.now.Add(-15*time.Minute), c.now.Add(-day), 4)
	return append(rows, due...), err
}

func retryable(r domain.SyncRecord, now time.Time) bool {
	if r.Failure == domain.CodeInvalidArgument || r.Failure != "" && now.Sub(r.Checked) < 15*time.Minute {
		return false
	}
	if r.Status.Conflict != nil {
		return false
	}
	if r.Status.Dirty || r.Score.Dirty && r.Score.Conflict == nil {
		return true
	}
	if r.Status.Value == 0 {
		return false
	}
	for _, e := range r.Episodes {
		if e.Dirty && e.Conflict == nil {
			return true
		}
	}
	return false
}

func (c *collectionSync) pullList(old []domain.SyncRecord, full bool) (map[int]domain.Collection, error) {
	list, err := c.d.OAuth.Collections(c.ctx, c.token, c.username)
	if err != nil {
		return nil, err
	}
	incoming := make(map[int]domain.Collection, len(list))
	var ids []int
	for _, r := range list {
		incoming[r.Subject.ID] = r
		ids = append(ids, r.Subject.ID)
	}
	// A missing page or an inaccessible private entry must not erase anything.
	// Require two full absences and a separate authenticated lookup.
	var missing = map[int]bool{}
	if full {
		for _, r := range old {
			id := r.Subject.ID
			if _, ok := incoming[id]; ok || !r.Status.Known || r.Status.Base == 0 {
				continue
			}
			if !r.Missing {
				missing[id] = true
			} else {
				one, e := c.d.OAuth.Collection(c.ctx, c.token, c.username, id)
				if e != nil && domain.CodeOf(e) != domain.CodeNotFound {
					return nil, e
				}
				if e != nil {
					one.Subject = r.Subject
				}
				incoming[id] = one
			}
			ids = append(ids, id)
		}
	}
	for batch := range slices.Chunk(ids, 100) {
		err = c.EditSync(c.ctx, c.owner, batch, 0, func(r *domain.SyncRecord) {
			if missing[r.Subject.ID] {
				r.Missing = true
				c.changed = true
				return
			}
			c.mergeSubject(r, incoming[r.Subject.ID])
		})
		if err != nil {
			return nil, err
		}
	}
	return incoming, nil
}

type collectionView struct {
	title, date, cover string
	status, score      int
	missing, pending   bool
}

func visible(r *domain.SyncRecord) collectionView {
	return collectionView{r.Subject.Title, r.Subject.AirDate, r.Subject.CoverURL, r.Status.Value, r.Score.Value, r.Missing, r.Pending()}
}

func (c *collectionSync) mergeSubject(r *domain.SyncRecord, remote domain.Collection) {
	before := visible(r)
	if remote.Subject.Title != "" {
		remote.Subject.Episodes = cmp.Or(remote.Subject.Episodes, r.Subject.Episodes)
		r.Subject = remote.Subject
	}
	r.Private = remote.Private
	r.Missing = remote.Type == 0 && (r.Missing || r.Status.Base != 0)
	if r.Missing && r.Pending() {
		absent := 0
		r.Status.Conflict = &absent
		r.Status.Dirty = true
		c.changed = c.changed || before != visible(r)
		return
	}
	observe(&r.Status, int(remote.Type), c.now)
	observe(&r.Score, remote.Rate, c.now)
	if remote.Type == 0 && r.Missing {
		r.Episodes = nil
	}
	c.changed = c.changed || before != visible(r)
}
