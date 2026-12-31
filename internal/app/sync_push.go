package app

import (
	"slices"

	"utsuri/internal/domain"
)

func (c *collectionSync) edit(id int, fn func(*domain.SyncRecord)) error {
	return c.EditSync(c.ctx, c.owner, []int{id}, 0, fn)
}

// An intent is durable before the network call. Re-read before retrying, since
// a timeout can happen after the server has already emitted a timeline event.
func (c *collectionSync) send(id int, fields []int, value int, write func([]int) error) error {
	var batch []int
	if err := c.edit(id, func(r *domain.SyncRecord) {
		for _, key := range fields {
			v := field(r, key)
			if v == nil || !v.Dirty || v.Conflict != nil || v.Value != value {
				continue
			}
			v.Sent = &value
			batch = append(batch, key)
		}
	}); err != nil || len(batch) == 0 {
		return err
	}
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if err := c.session.Err(); err != nil {
		return err
	}
	if err := write(batch); err != nil {
		return err
	}
	c.changed = true
	return c.edit(id, func(r *domain.SyncRecord) {
		for _, key := range batch {
			v := field(r, key)
			if v == nil || v.Sent == nil || *v.Sent != value {
				continue
			}
			v.Base, v.Known, v.Sent = value, true, nil
			v.Dirty = v.Value != value
		}
		r.Failure = ""
	})
}

const (
	statusField = -1
	scoreField  = -2
)

func field(r *domain.SyncRecord, key int) *domain.SyncValue {
	switch key {
	case statusField:
		return &r.Status
	case scoreField:
		return &r.Score
	}
	if ep := r.Episodes[key]; ep != nil {
		return &ep.SyncValue
	}
	return nil
}

// A GET can span a local correction. Fold newer receipts before deciding
// what to send and before deriving a whole-subject completion.
func (c *collectionSync) latestWatch() error {
	changed, err := c.collectWatch(c.ctx, c.owner, c.options)
	c.changed = c.changed || changed
	return err
}

func (c *collectionSync) pushStatus(r domain.SyncRecord) error {
	id := r.Subject.ID
	if !r.Status.Dirty || r.Status.Value == 0 || r.Status.Conflict != nil {
		return nil
	}
	if r.Status.Auto && len(r.Episodes) > 0 {
		targets, err := c.localTargets(c.ctx, id)
		if err != nil {
			return err
		}
		for key, e := range r.Episodes {
			if e.Local != 0 && (e.Dirty || r.Status.Value == int(domain.Done)) && targets[key] != e.Local {
				return domain.E(domain.CodeConflict, "episode mapping changed", nil)
			}
		}
	}
	var private *bool
	if r.Status.Base == 0 {
		v := !c.options.Public
		private = &v
	}
	return c.send(id, []int{statusField}, r.Status.Value, func([]int) error {
		return c.d.OAuth.SetCollection(c.ctx, c.token, id, domain.CollectionType(r.Status.Value), private)
	})
}

func (c *collectionSync) one(id int, observed *domain.Collection, refresh bool) error {
	r, err := c.SyncRecord(c.ctx, c.owner, id)
	if err != nil {
		return err
	}
	if observed == nil {
		row, e := c.d.OAuth.Collection(c.ctx, c.token, c.username, id)
		if e != nil {
			if domain.CodeOf(e) != domain.CodeNotFound {
				return e
			}
			// Either private, deleted, or temporarily invisible. Only the full
			// inventory can confirm removal of an established association.
			if r.Status.Base != 0 || r.Missing {
				return nil
			}
		}
		observed = &row
	}
	if r.Pending() {
		if err = c.latestWatch(); err != nil {
			return err
		}
	}
	err = c.edit(id, func(r *domain.SyncRecord) {
		c.mergeSubject(r, *observed)
		if r.Status.Conflict != nil || r.Missing {
			return
		}
		if c.options.NoAutoCollect && r.Status.Auto && r.Status.Base == 0 && r.Status.Value == int(domain.Doing) {
			r.Status = domain.SyncValue{Known: true}
		}
		if r.Status.Value == 0 && r.Score.Dirty && r.Score.Value != 0 && r.Score.Conflict == nil {
			setValue(&r.Status, int(domain.Doing), true, c.now)
		}
		if r.Status.Value == int(domain.Wish) && !r.Status.Dirty {
			for _, ep := range r.Episodes {
				if ep.Dirty && ep.Value == 2 {
					setValue(&r.Status, int(domain.Doing), true, c.now)
					break
				}
			}
		}
		if r.Status.Base == 0 {
			r.Private = !c.options.Public
		}
	})
	if err != nil {
		return err
	}
	r, err = c.SyncRecord(c.ctx, c.owner, id)
	if err != nil || r.Status.Conflict != nil || r.Missing || r.Status.Value == 0 {
		return err
	}
	if err = c.pushStatus(r); err != nil {
		return err
	}
	r, err = c.SyncRecord(c.ctx, c.owner, id)
	if err != nil || r.Status.Base == 0 {
		return err
	}
	if r.Score.Dirty && r.Score.Conflict == nil {
		if err = c.send(id, []int{scoreField}, r.Score.Value, func([]int) error {
			return c.d.OAuth.SetRating(c.ctx, c.token, id, r.Score.Value, 0)
		}); err != nil {
			return err
		}
	}
	hasEdits := false
	for _, ep := range r.Episodes {
		if ep.Dirty && ep.Conflict == nil {
			hasEdits = true
			break
		}
	}
	if !hasEdits && (!refresh || observed.Type == 0) {
		return nil
	}
	return c.syncEpisodes(id, false)
}

func (c *collectionSync) syncEpisodes(id int, readOnly bool) error {
	list, err := c.d.OAuth.EpisodeStates(c.ctx, c.token, id)
	if err != nil {
		return err
	}
	if err = c.latestWatch(); err != nil {
		return err
	}
	targets, err := c.localTargets(c.ctx, id)
	if err != nil {
		return err
	}
	ready := map[int][]int{}
	seen := map[int]bool{}
	advanced := false
	err = c.EditMappedSync(c.ctx, c.owner, id, targets, func(r *domain.SyncRecord) {
		r.Checked = c.now
		r.Failure = ""
		for _, v := range list {
			key := v.Episode.ID
			seen[key] = true
			local := targets[key]
			e := r.Episodes[key]
			if e == nil {
				e = &domain.SyncedEpisode{}
				r.Episodes[key] = e
			}
			// Never redirect a pending edit after a season correction.
			if e.Dirty && (local == 0 || e.Local != local) {
				r.Failure = domain.CodeConflict
				continue
			}
			oldValue, oldLocal := e.Value, e.Local
			e.Local = local
			e.Project = e.Project || v.Type == 2 || e.Value == 2
			at := v.UpdatedAt
			if at.IsZero() {
				at = c.now
			}
			wasDone := e.Dirty && e.Value == 2
			observe(&e.SyncValue, v.Type, at)
			if oldValue != e.Value || oldLocal != local && e.Project {
				c.changed = true
			}
			if e.Value == 2 && wasDone && e.Conflict == nil {
				advanced = true
			}
			if e.Dirty && e.Conflict == nil {
				ready[e.Value] = append(ready[e.Value], key)
			}
		}
		for key, e := range r.Episodes {
			if !seen[key] {
				if e.Dirty {
					r.Failure = domain.CodeConflict
				} else {
					if e.Project {
						c.changed = true
					}
					delete(r.Episodes, key)
				}
			}
		}
	})
	if err != nil {
		return err
	}
	if readOnly {
		return nil
	}
	for _, value := range []int{0, 2} {
		keys := ready[value]
		slices.Sort(keys)
		for batch := range slices.Chunk(keys, 100) {
			if err = c.latestWatch(); err != nil {
				return err
			}
			current, e := c.localTargets(c.ctx, id)
			if e != nil {
				return e
			}
			for _, key := range batch {
				if current[key] == 0 || current[key] != targets[key] {
					return domain.E(domain.CodeConflict, "episode mapping changed", nil)
				}
			}
			err = c.send(id, batch, value, func(ids []int) error {
				return c.d.OAuth.SetEpisodeStates(c.ctx, c.token, id, ids, value)
			})
			if err != nil {
				return err
			}
		}
	}
	if !advanced {
		return nil
	}
	if err = c.latestWatch(); err != nil {
		return err
	}
	err = c.edit(id, func(r *domain.SyncRecord) {
		if r.Status.Value == int(domain.Doing) && !r.Status.Dirty && finishedSubject(*r, list, c.now) {
			setValue(&r.Status, int(domain.Done), true, c.now)
		}
	})
	if err != nil {
		return err
	}
	r, err := c.SyncRecord(c.ctx, c.owner, id)
	if err != nil {
		return err
	}
	return c.pushStatus(r)
}
