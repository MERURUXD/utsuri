package app

import (
	"context"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/numbering"
)

// The local id is always retained with an outgoing edit. Recompute the pair
// after metadata changes and again before sending, never infer it from a name.
type syncTarget struct {
	sub domain.Subject
	id  int
}

func (a *App) seriesTargets(ctx context.Context, series domain.SeriesID) (map[domain.EpisodeID]syncTarget, error) {
	m, err := a.Metadata(ctx, series)
	if err != nil {
		return nil, err
	}
	eps, err := a.Episodes(ctx, series)
	if err != nil {
		return nil, err
	}
	subjects := map[int]domain.Subject{m.Subject.ID: m.Subject}
	for _, part := range m.More {
		subjects[part.Subject.ID] = part.Subject
	}
	places := numbering.New(m, eps)
	out := make(map[domain.EpisodeID]syncTarget)
	for _, ep := range eps {
		s, id, ok := places.SyncTarget(ep)
		if ok {
			out[ep.Episode.ID] = syncTarget{subjects[s], id}
		}
	}
	return out, nil
}

func (a *App) localTargets(ctx context.Context, subject int) (map[int]domain.EpisodeID, error) {
	ids, err := a.RatingSeries(ctx, subject)
	if err != nil {
		return nil, err
	}
	out := make(map[int]domain.EpisodeID)
	for _, id := range ids {
		rows, err := a.seriesTargets(ctx, id)
		if err != nil {
			return nil, err
		}
		for local, t := range rows {
			if t.sub.ID == subject {
				if _, found := out[t.id]; found {
					out[t.id] = 0
				} else {
					out[t.id] = local
				}
			}
		}
	}
	return out, nil
}

func (a *App) collectWatch(ctx context.Context, owner int, options domain.SyncOptions) (bool, error) {
	changes, err := a.WatchChanges(ctx, owner)
	if err != nil {
		return false, err
	}
	changed := false
	cache := map[domain.SeriesID]map[domain.EpisodeID]syncTarget{}
	for _, c := range changes {
		v, err := a.EpisodeByID(ctx, c.Episode)
		if domain.CodeOf(err) == domain.CodeNotFound {
			continue
		}
		if err != nil {
			return changed, err
		}
		id := v.Episode.SeriesID
		if cache[id] == nil {
			cache[id], err = a.seriesTargets(ctx, id)
			if err != nil {
				return changed, err
			}
		}
		t, ok := cache[id][c.Episode]
		if !ok {
			continue
		}
		err = a.EditSync(ctx, owner, []int{t.sub.ID}, c.ID, func(r *domain.SyncRecord) {
			r.Subject = t.sub
			r.Failure = ""
			ep := r.Episodes[t.id]
			if ep == nil {
				ep = &domain.SyncedEpisode{}
				r.Episodes[t.id] = ep
			}
			ep.Local, ep.Project = c.Episode, true
			want := 0
			if c.Watched {
				want = 2
			}
			setValue(&ep.SyncValue, want, !c.Manual, c.At)
			if c.Watched && (r.Status.Value == int(domain.Wish) || r.Status.Value == 0 && !options.NoAutoCollect && !r.Missing) {
				setValue(&r.Status, int(domain.Doing), true, c.At)
			}
			if !c.Watched && r.Status.Auto && r.Status.Dirty && r.Status.Sent == nil {
				watching := false
				for _, e := range r.Episodes {
					if e.Value == 2 && e.Dirty {
						watching = true
					}
				}
				if !watching || r.Status.Value == int(domain.Done) {
					r.Status.Value, r.Status.Dirty = r.Status.Base, false
				}
			}
			changed = true
		})
		if err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// Finished requires an independent advertised total and every normal episode,
// including those not on disk. A series caught up with its release is not done.
func finishedSubject(r domain.SyncRecord, list []domain.EpisodeState, now time.Time) bool {
	if r.Subject.Episodes <= 0 {
		return false
	}
	today := now.In(time.FixedZone("JST", 9*3600)).Format(time.DateOnly)
	n := 0
	for _, v := range list {
		e := v.Episode
		if e.Kind != domain.EpisodeRegular {
			continue
		}
		if _, err := time.Parse(time.DateOnly, e.AirDate); err != nil || e.AirDate > today {
			return false
		}
		ep := r.Episodes[e.ID]
		if ep == nil || ep.Value != 2 || ep.Conflict != nil || ep.Dirty {
			return false
		}
		n++
	}
	return n == r.Subject.Episodes
}
