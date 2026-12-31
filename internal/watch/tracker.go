package watch

import (
	"context"
	"time"

	"utsuri/internal/domain"
	"utsuri/internal/playback"
)

type Tracker struct {
	store   Store
	policy  Policy
	clock   func() time.Time
	resolve func(playback.Item) (domain.AssetID, bool)
	// OnError runs synchronously on the Run goroutine. Set it before Run.
	OnError func(error)
}

func New(store Store, policy Policy, clock func() time.Time, resolve func(playback.Item) (domain.AssetID, bool)) *Tracker {
	if clock == nil {
		clock = time.Now
	}
	return &Tracker{store: store, policy: policy, clock: clock, resolve: resolve}
}

type viewing struct {
	owner                   *int
	history                 domain.WatchHistory
	linked, started, loaded bool
	saved                   bool // our progress is in the store
	prior                   *domain.PlaybackProgress
	coverage                Coverage
	// Retain the evidence at the qualifying position even if reading prior
	// progress fails and playback moves away before the retry.
	candidate                   Coverage
	duration, peak              time.Duration
	completed, counted          bool
	lastSave, sampleAt          time.Time
	sample                      time.Duration
	sampling, seeking, advanced bool
}

func (v *viewing) observe(u playback.Update, now, at time.Time, p Policy) bool {
	s := u.Snapshot
	if s.Duration > 0 {
		v.duration = s.Duration
	}
	pos := max(0, s.Position)
	if v.duration > 0 {
		pos = min(pos, v.duration)
	}
	if u.Kind == playback.UpdateSeekStarted || s.Seeking {
		v.seeking = true
		v.advanced = false
	}
	if u.Kind == playback.UpdateSeeked {
		v.seeking = false
		v.advanced = false
		v.sampling = false
	}
	if s.State != playback.StatePlaying || s.Buffering || v.seeking {
		v.sampling = false
	}
	switch u.Kind {
	case playback.UpdateItemEnded:
		reason := domain.EndStopped
		switch u.Outcome {
		case playback.OutcomeEOF:
			reason = domain.EndEOF
			if v.advanced && !v.seeking {
				v.candidate = v.coverage
			}
		case playback.OutcomeError:
			reason = domain.EndError
		}
		v.finish(reason, now)
		return true
	case playback.UpdateSeeked:
		v.history.EndPos = pos
		v.peak = max(v.peak, pos)
		return true
	case playback.UpdateState:
		if s.State == playback.StatePaused {
			return true
		}
	case playback.UpdatePosition:
		if v.seeking {
			return false
		}
		v.history.EndPos = pos
		v.peak = max(v.peak, pos)
		if s.State == playback.StatePlaying && !s.Buffering {
			if v.sampling {
				delta, elapsed := pos-v.sample, at.Sub(v.sampleAt)
				speed := s.Speed
				if speed == 0 {
					speed = 1
				}
				// Use the entire interval, including coalesced samples. Allow modest
				// dispatch jitter, but never infer a jump from the nominal poll rate.
				if delta > 0 && elapsed > 0 && float64(delta) <= float64(elapsed)*speed*(1+p.DeltaTolerance) {
					v.coverage = v.coverage.Add(v.sample, pos)
					v.history.Played += delta
					v.advanced = true

					if p.inEnd(pos, v.duration) {
						v.candidate = v.coverage
					}
				} else if delta != 0 {
					v.advanced = false
				}
			}
			v.sample, v.sampleAt, v.sampling = pos, at, true
		}
	}
	return now.Sub(v.lastSave) >= p.CheckpointEvery || (!v.completed && v.loaded && v.qualifies(p))
}

func (v *viewing) finish(reason domain.EndReason, now time.Time) {
	v.history.Reason = reason
	v.history.EndedAt = &now
}

func (v *viewing) qualifies(p Policy) bool {
	if v.duration <= 0 || v.candidate == nil {
		return false
	}
	var total time.Duration
	for _, s := range v.candidate {
		total += max(0, min(s.End, v.duration)-s.Start)
	}
	return float64(total)/float64(v.duration) >= p.MinCoverage
}

func (t *Tracker) persist(ctx context.Context, v *viewing, now time.Time, startOnly bool) error {
	id := v.history.AssetID
	if !v.linked {
		episodes, err := t.store.EpisodesOfAsset(ctx, id)
		if err != nil {
			return err
		}
		if len(episodes) > 0 {
			v.history.EpisodeID = &episodes[0].ID
		}
		v.linked = true
	}
	if !v.started {
		h := v.history
		h.EndedAt, h.Reason, h.EndPos, h.Played = nil, domain.EndNone, h.StartPos, 0
		hid, err := t.store.StartHistory(ctx, h)
		if err != nil {
			return err
		}
		v.history.ID = hid
		v.started = true
	}
	if !v.loaded {
		old, err := t.store.Progress(ctx, id)
		if err != nil {
			return err
		}
		v.prior, v.loaded = old, true
		if old != nil && !old.Completed {
			v.coverage = v.coverage.Merge(old.Coverage)
			if v.candidate != nil {
				v.candidate = v.candidate.Merge(old.Coverage)
			}
		}
	}
	if startOnly {
		return nil
	}
	if v.saved || v.prior != nil {
		current, err := t.store.Progress(ctx, id)
		if err != nil {
			return err
		}
		if current == nil {
			// The episode was reset by hand: earlier evidence no longer counts.
			v.prior, v.coverage, v.candidate = nil, nil, nil
			v.completed, v.counted, v.saved = false, false, false
		}
	}
	v.completed = v.completed || v.qualifies(t.policy)
	progress := domain.PlaybackProgress{
		AssetID: id, Position: v.history.EndPos, Duration: v.duration,
		Coverage: v.coverage, UpdatedAt: now, Completed: v.completed,
	}
	if old := v.prior; old != nil && !v.completed && (old.Completed || old.Position >= t.policy.ResumeMin) && v.peak <= t.policy.ResumeMin && v.history.Played <= t.policy.ResumeMin {
		progress = *old
		if !old.Completed {
			progress.Coverage = v.coverage
		}
	}
	c := Checkpoint{Owner: v.owner, History: v.history, Progress: progress, At: now, Completed: v.completed && !v.counted}
	if err := t.store.SaveCheckpoint(ctx, c); err != nil {
		return err
	}
	v.counted, v.saved = v.completed, true
	return nil
}

// Run owns all tracking state. Cancellation is a normal shutdown.
func (t *Tracker) Run(ctx context.Context, updates <-chan playback.Update) error {
	if err := t.policy.Validate(); err != nil {
		return err
	}
	if t.store == nil || t.resolve == nil {
		return domain.E(domain.CodeInvalidArgument, "watch: missing store or resolver", nil)
	}
	var generation playback.Generation
	var ended bool
	var active *viewing
	var pending []*viewing
	// Serialize retries per asset so an older checkpoint cannot overwrite a
	// later viewing. An unavailable asset must not block unrelated histories.
	flush := func(ctx context.Context, now time.Time, startOnly bool) {
		blocked := make(map[domain.AssetID]bool)
		save := func(v *viewing, start bool) bool {
			id := v.history.AssetID
			if blocked[id] {
				return false
			}
			if err := t.persist(ctx, v, now, start); err != nil {
				blocked[id] = true
				if t.OnError != nil {
					t.OnError(err)
				}
				return false
			}
			return true
		}
		remaining := pending[:0]
		for _, v := range pending {
			if !save(v, false) {
				remaining = append(remaining, v)
			}
		}
		clear(pending[len(remaining):])
		pending = remaining
		if active != nil {
			active.lastSave = now
			if !save(active, startOnly) && active.history.EndedAt != nil {
				pending = append(pending, active)
			}
			if active.history.EndedAt != nil {
				active = nil
			}
		}
	}
	defer func() {
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		now := t.clock()
		if active != nil {
			active.finish(domain.EndStopped, now)
		}
		flush(final, now, false)
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case u, ok := <-updates:
			if !ok || u.Kind == playback.UpdateClosed {
				return nil
			}
			s := u.Snapshot
			if s.Generation < generation {
				continue
			}
			now := t.clock()
			// Saving can block while updates queue up. Judge progress by when it
			// happened, not by when this loop got to it.
			at := u.At
			if at.IsZero() {
				at = now
			}
			if s.Generation > generation {
				if active != nil {
					active.finish(domain.EndStopped, now)
					flush(ctx, now, false)
				}
				generation, ended = s.Generation, false
			}
			if ended {
				continue
			}
			ended = u.Kind == playback.UpdateItemEnded
			if active == nil {
				if ended || s.State != playback.StatePlaying {
					continue
				}
				id, ok := t.resolve(s.Item)
				if !ok {
					continue
				}
				// Checkpoints may have delayed delivery past an account switch.
				active = &viewing{owner: new(s.Owner), history: domain.WatchHistory{
					AssetID: id, StartedAt: now, StartPos: s.Position, EndPos: s.Position,
				}}
				flush(ctx, now, true)
			}
			if active.observe(u, now, at, t.policy) {
				flush(ctx, now, false)
			}
		}
	}
}
