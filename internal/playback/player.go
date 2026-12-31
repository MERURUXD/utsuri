package playback

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"utsuri/internal/domain"
)

type Options struct {
	AutoAdvance bool
	// OpenTimeout defaults to 30 seconds.
	OpenTimeout time.Duration
	// Owner runs on the session loop at the first play of each generation.
	// It must be a nonblocking read of the current account ID.
	Owner func() int
}

// Player serializes state changes separately from potentially blocking engine calls.
type Player struct {
	requests   chan func(*session)
	quit, done chan struct{}
	once       sync.Once
	closeErr   error
	caps       Capabilities
}

type job struct {
	ctx    context.Context
	run    func(context.Context) error
	finish func(error)
}

// Limits accepted by SetSpeed.
const (
	MinSpeed = 0.1
	MaxSpeed = 16
)

type session struct {
	Snapshot
	opts          Options
	backend       Backend
	list          []Item
	subs          map[*subscription]bool
	dead, paused  bool
	pauseRead     *bool // only the latest queued read may publish its result
	ownerSet      bool
	timer         *time.Timer
	lastPosition  time.Time
	target, sent  time.Duration
	mode, using   SeekMode
	tracks        bool // reported before the item could answer Tracks
	unsent        bool // Position is newer than the last update
	life, itemCtx context.Context
	cancel        context.CancelFunc
	queue         []job
	load          load
}

// New takes ownership of backend. Transport commands acknowledge acceptance;
// Subscribe reports completion and asynchronous engine failures.
func New(backend Backend, opts Options) *Player {
	if opts.OpenTimeout <= 0 {
		opts.OpenTimeout = 30 * time.Second
	}
	p := &Player{requests: make(chan func(*session)), quit: make(chan struct{}), done: make(chan struct{}), caps: backend.Capabilities()}
	s := &session{Snapshot: Snapshot{State: StateIdle, Index: -1, Volume: 100, Speed: 1, Upscale: UpscaleOff, UpscaleActive: UpscaleOff}, backend: backend, opts: opts, subs: make(map[*subscription]bool)}
	go p.loop(s)
	return p
}

func (p *Player) loop(s *session) {
	defer close(p.done)
	life, cancel := context.WithCancel(context.Background())
	s.life = life
	jobs := make(chan job)
	results := make(chan func(), 1)
	var worker sync.WaitGroup
	worker.Go(func() {
		for j := range jobs {
			err := j.ctx.Err()
			if err == nil {
				err = j.run(j.ctx)
			}
			results <- func() {
				if j.finish != nil {
					j.finish(err)
				}
			}
		}
	})
	events := s.backend.Events()
	busy := false
	for {
		var send chan job
		var next job
		if !busy && len(s.queue) > 0 {
			send = jobs
			next = s.queue[0]
		}
		var timeout <-chan time.Time
		if s.timer != nil {
			timeout = s.timer.C
		}
		var sample <-chan time.Time
		if s.load.timer != nil {
			sample = s.load.timer.C
		}
		select {
		case <-p.quit:
			cancel()
			s.end(OutcomeStopped, nil)
			s.State = StateClosed
			s.emit(UpdateClosed)
			for sub := range s.subs {
				sub.seal()
			}
			close(jobs)
			p.closeErr = s.backend.Close()
			worker.Wait()
			return
		case f := <-p.requests:
			f(s)
		case send <- next:
			s.queue[0] = job{}
			s.queue = s.queue[1:]
			busy = true
		case finish := <-results:
			busy = false
			finish()
		case e, ok := <-events:
			if !ok {
				events = nil
				s.shutdown()
			} else {
				s.event(e)
			}
		case <-sample:
			s.sample()
		case <-timeout:
			s.end(OutcomeError, domain.E(domain.CodeTimeout, "open", nil))
			s.stop()
		}
	}
}

func (p *Player) Close() error {
	p.once.Do(func() { close(p.quit) })
	<-p.done
	return p.closeErr
}

func (p *Player) dispatch(ctx context.Context, f func(*session)) error {
	select {
	case <-p.quit:
		return domain.E(domain.CodeClosed, "player", nil)
	default:
	}
	if ctx.Err() != nil {
		return domain.E(domain.CodeCanceled, "player", ctx.Err())
	}
	select {
	case <-p.quit:
		return domain.E(domain.CodeClosed, "player", nil)
	case <-ctx.Done():
		return domain.E(domain.CodeCanceled, "player", ctx.Err())
	case p.requests <- f:
		return nil
	}
}

func (p *Player) call(ctx context.Context, f func(*session) error) error {
	reply := make(chan error, 1)
	if err := p.dispatch(ctx, func(s *session) {
		if s.dead {
			reply <- domain.E(domain.CodeBackendUnavailable, "player", nil)
			return
		}
		reply <- f(s)
	}); err != nil {
		return err
	}
	return <-reply
}

func (p *Player) Snapshot() Snapshot {
	ch := make(chan Snapshot, 1)
	if p.dispatch(context.Background(), func(s *session) { ch <- s.Snapshot }) != nil {
		return Snapshot{State: StateClosed, Index: -1, Err: domain.E(domain.CodeClosed, "snapshot", nil)}
	}
	return <-ch
}

func (p *Player) Playlist() []Item {
	ch := make(chan []Item, 1)
	if p.dispatch(context.Background(), func(s *session) { ch <- slices.Clone(s.list) }) != nil {
		return nil
	}
	return <-ch
}

func (p *Player) Capabilities() Capabilities {
	c := p.caps
	c.RenderSurfaceKinds = slices.Clone(c.RenderSurfaceKinds)
	return c
}

func invalid() error { return domain.E(domain.CodeInvalidState, "playback", nil) }
func badArg() error  { return domain.E(domain.CodeInvalidArgument, "playback", nil) }
func valid(items []Item) bool {
	for _, i := range items {
		if i.Path == "" || strings.ContainsRune(i.Path, 0) || i.Start < 0 {
			return false
		}
	}
	return len(items) > 0
}

func (p *Player) Load(ctx context.Context, items []Item, index int) error {
	return p.call(ctx, func(s *session) error {
		if !valid(items) || index < 0 || index >= len(items) {
			return badArg()
		}
		s.list = slices.Clone(items)
		return s.open(index)
	})
}

func (p *Player) Append(ctx context.Context, items []Item) error {
	return p.call(ctx, func(s *session) error {
		if !valid(items) {
			return badArg()
		}
		s.list = append(s.list, items...)
		return nil
	})
}

func (p *Player) Next(ctx context.Context) error {
	return p.call(ctx, func(s *session) error { return s.open(s.Index + 1) })
}

func (p *Player) Previous(ctx context.Context) error {
	return p.call(ctx, func(s *session) error { return s.open(s.Index - 1) })
}

func (p *Player) Jump(ctx context.Context, index int) error {
	return p.call(ctx, func(s *session) error {
		if index < 0 || index >= len(s.list) {
			return badArg()
		}
		return s.open(index)
	})
}

func (s *session) loaded() bool { return s.State == StatePlaying || s.State == StatePaused }
func (s *session) active() bool { return s.loaded() || s.State == StateOpening }
func (s *session) open(index int) error {
	if index < 0 || index >= len(s.list) {
		return invalid()
	}
	replacing := s.active()
	s.end(OutcomeStopped, nil)
	item := s.list[index]
	s.Snapshot = Snapshot{
		Generation: s.Generation + 1,
		State:      StateOpening,
		Item:       item,
		Index:      index,
		Position:   item.Start,
		Volume:     s.Volume,
		Muted:      s.Muted,
		Speed:      s.Speed,

		Upscale:       s.Upscale,
		UpscaleActive: s.UpscaleActive,
	}
	s.itemCtx, s.cancel = context.WithCancel(s.life)
	s.timer = time.NewTimer(s.opts.OpenTimeout)
	s.paused, s.ownerSet = false, false
	s.tracks, s.unsent = false, false
	s.lastPosition = time.Time{}
	s.emit(UpdateState)
	if replacing {
		// The engine can keep playing the previous file while preparing
		// shaders and fonts. Hold its last frame without pausing the new item.
		s.enqueue(func(ctx context.Context) error { return s.backend.SetPaused(ctx, true) }, s.warn)
	}
	if s.UpscaleActive != UpscaleOff {
		// Before the file, or its first frames would wait for the compiler.
		s.applyUpscale()
	}
	// Open silently. EventLoaded applies volume, mute and speed before
	// honoring the latest play or pause request.
	req := OpenRequest{Generation: s.Generation, Path: item.Path, Start: item.Start, Paused: true}
	s.enqueue(func(ctx context.Context) error { return s.backend.Open(ctx, req) }, func(err error) {
		s.end(OutcomeError, err)
		s.stop()
	})
	return nil
}

// enqueue schedules an engine call for the current item. failed runs on the
// session loop unless the item has ended meanwhile.
func (s *session) enqueue(run func(context.Context) error, failed func(error)) {
	ctx := s.itemCtx
	s.queue = append(s.queue, job{ctx, run, func(err error) {
		if err != nil && ctx.Err() == nil {
			failed(err)
		}
	}})
}

// warn reports a failed control. Playback itself continues.
func (s *session) warn(err error) {
	s.Err = err
	s.emit(UpdateSettings)
	s.Err = nil
}

func (s *session) stop() { s.queue = append(s.queue, job{s.life, s.backend.Stop, nil}) }
func (p *Player) Stop(ctx context.Context) error {
	return p.call(ctx, func(s *session) error {
		if !s.active() {
			return invalid()
		}
		s.end(OutcomeStopped, nil)
		s.stop()
		return nil
	})
}

func (s *session) end(out Outcome, err error) {
	if !s.active() {
		return
	}
	s.flush()
	s.load.stop()
	s.cancel()
	s.pauseRead = nil
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.Buffering = false
	s.Seeking = false
	switch out {
	case OutcomeEOF:
		s.State = StateEnded
		if s.Duration > 0 {
			s.Position = s.Duration
		}
	case OutcomeStopped:
		s.State = StateIdle
	default:
		s.State = StateFailed
		if err == nil {
			err = domain.E(domain.CodeOpenFailed, "playback", nil)
		}
		s.Err = err
	}
	s.emit(UpdateState)
	s.publish(Update{Kind: UpdateItemEnded, Snapshot: s.Snapshot, Outcome: out})
}

// shutdown reports a dead engine even between items: every later command fails.
func (s *session) shutdown() {
	if s.dead {
		return
	}
	s.dead = true
	err := domain.E(domain.CodeBackendUnavailable, "engine shutdown", nil)
	if s.active() {
		s.end(OutcomeError, err)
		return
	}
	s.State = StateFailed
	s.Err = err
	s.emit(UpdateState)
}

func (s *session) event(e Event) {
	if e.Generation != s.Generation || s.dead {
		return
	}
	if e.Kind == EventShutdown {
		s.shutdown()
		return
	}
	if !s.active() {
		return
	}
	switch e.Kind {
	case EventEnded:
		s.end(e.Outcome, e.Err)
		if e.Outcome == OutcomeEOF && s.opts.AutoAdvance && s.Index+1 < len(s.list) {
			s.open(s.Index + 1)
		}
	case EventLoaded:
		if s.State != StateOpening {
			return
		}
		s.timer.Stop()
		s.timer = nil
		s.Duration = e.Duration
		s.Position = s.clamp(s.Position)
		s.setPauseState(s.paused)
		v, m, r, paused := s.Volume, s.Muted, s.Speed, s.paused
		s.enqueue(func(ctx context.Context) error {
			return errors.Join(s.backend.SetVolume(ctx, v), s.backend.SetMuted(ctx, m), s.backend.SetSpeed(ctx, r), s.backend.SetPaused(ctx, paused))
		}, s.warn)
		if s.tracks {
			s.tracks = false
			s.emit(UpdateTracks)
		}
		if s.Seeking {
			s.target = s.clamp(s.target)
			s.seek()
		}
	case EventPaused:
		if s.loaded() && (s.paused != e.Flag || s.pauseRead != nil) {
			s.queuePause(s.backend.Paused)
		}
	case EventBuffering:
		s.Buffering = e.Flag
		s.emit(UpdateState)
	case EventTracksChanged:
		if s.tracks = !s.loaded(); !s.tracks {
			s.emit(UpdateTracks)
		}
	case EventPosition:
		if !s.loaded() || s.Seeking {
			return
		}
		s.Position = s.clamp(e.Position)
		s.unsent = true
		if time.Since(s.lastPosition) >= 200*time.Millisecond {
			s.flush()
		}
	case EventJumped:
		// A seek of the engine's own making has no request to complete. Announce
		// it anyway, or watching up to here would count as reaching the new place.
		if s.loaded() && !s.Seeking {
			s.unsent = false
			s.load.reset()
			s.emit(UpdateSeeked)
		}
	case EventSeeked:
		if !s.loaded() || !s.Seeking {
			return
		}
		s.Position = s.sent
		if e.Position >= 0 {
			s.Position = s.clamp(e.Position)
		}
		if s.sent != s.target || s.using != s.mode {
			s.seek()
			return
		}
		s.Seeking = false
		s.emit(UpdateSeeked)
	}
}

// flush publishes a position held back by the update rate, so that pausing and
// stopping never lose the last moments.
func (s *session) flush() {
	if s.unsent && s.loaded() && !s.Seeking {
		s.unsent = false
		s.lastPosition = time.Now()
		s.emit(UpdatePosition)
	}
}

// While a conflicting report is unresolved, even a matching report can
// be stale. Only the latest queued operation may publish its result.
func (s *session) queuePause(run func(context.Context) (bool, error)) {
	ctx := s.itemCtx
	var paused bool
	s.pauseRead = &paused
	s.queue = append(s.queue, job{ctx, func(ctx context.Context) error {
		var err error
		paused, err = run(ctx)
		return err
	}, func(err error) {
		if ctx.Err() != nil || s.pauseRead != &paused {
			return
		}
		s.pauseRead = nil
		if err != nil {
			s.warn(err)
		} else if paused != s.paused {
			s.setPauseState(paused)
		}
	}})
}

func (s *session) setPauseState(v bool) {
	s.pauseRead = nil
	s.flush()
	s.load.reset()
	s.paused = v
	s.State = StatePlaying
	if v {
		s.State = StatePaused
	} else if !s.ownerSet && s.opts.Owner != nil {
		// A paused open has no viewer yet. Resuming a viewing keeps its
		// original owner, including the signed-out library (zero).
		s.Owner = s.opts.Owner()
		s.ownerSet = true
	}
	s.watchLoad()
	s.emit(UpdateState)
}

func (s *session) pause(v bool) {
	if s.State == StateOpening {
		s.paused = v
		return
	}
	s.setPauseState(v)
	s.enqueue(func(ctx context.Context) error { return s.backend.SetPaused(ctx, v) }, s.warn)
}

// toggle returns an action that restores the very value it inverted.
func (s *session) toggle() func(*session) {
	if s.pauseRead == nil {
		before := s.paused
		s.pause(!before)
		return func(s *session) { s.pause(before) }
	}
	// The session snapshot is stale. Both operations use the same worker,
	// so even an immediate undo sees the result of the first read.
	var before bool
	var readErr error
	s.queuePause(func(ctx context.Context) (bool, error) {
		before, readErr = s.backend.Paused(ctx)
		if readErr != nil {
			return false, readErr
		}
		return !before, s.backend.SetPaused(ctx, !before)
	})
	return func(s *session) {
		s.queuePause(func(ctx context.Context) (bool, error) {
			if readErr != nil {
				return false, readErr
			}
			return before, s.backend.SetPaused(ctx, before)
		})
	}
}

func (c Controls) transport(ctx context.Context, action func(*session)) error {
	if c.p == nil {
		return invalid()
	}
	return c.p.call(ctx, func(s *session) error {
		if !s.active() || c.g != 0 && c.g != s.Generation {
			return invalid()
		}
		action(s)
		return nil
	})
}

func (p *Player) Play(ctx context.Context) error {
	return p.For(0).transport(ctx, func(s *session) { s.pause(false) })
}

func (p *Player) Pause(ctx context.Context) error {
	return p.For(0).transport(ctx, func(s *session) { s.pause(true) })
}

func (p *Player) Toggle(ctx context.Context) error { return p.For(0).Toggle(ctx) }

func (c Controls) Toggle(ctx context.Context) error {
	return c.transport(ctx, func(s *session) { s.toggle() })
}

// ToggleWithUndo accepts a toggle immediately and binds both follow-up
// controls and undo to the item it actually affected.
func (p *Player) ToggleWithUndo(ctx context.Context) (Controls, func(context.Context) error, error) {
	var c Controls
	var undo func(context.Context) error
	err := p.For(0).transport(ctx, func(s *session) {
		c = p.For(s.Generation)
		restore := s.toggle()
		undo = func(ctx context.Context) error {
			return c.transport(ctx, restore)
		}
	})
	return c, undo, err
}

func (s *session) clamp(v time.Duration) time.Duration {
	if s.Duration > 0 {
		v = min(v, s.Duration)
	}
	return max(0, v)
}

func (s *session) seek() {
	s.sent, s.using = s.target, s.mode
	target, mode := s.sent, s.mode
	s.enqueue(func(ctx context.Context) error { return s.backend.Seek(ctx, target, mode) }, func(err error) {
		// Unseekable media keeps playing from where it is.
		s.Seeking = false
		s.Err = err
		s.emit(UpdateSeeked)
		s.Err = nil
	})
}

func (c Controls) seek(ctx context.Context, v time.Duration, relative bool, mode SeekMode) error {
	return c.p.call(ctx, func(s *session) error {
		if !s.active() || c.g != 0 && c.g != s.Generation {
			return invalid()
		}
		if mode != SeekExact && mode != SeekKeyframe {
			return badArg()
		}
		if relative {
			base := s.Position
			if s.Seeking {
				base = s.target
			}
			v = base + min(v, math.MaxInt64-base)
		}
		s.target = s.clamp(v)
		s.mode = mode
		if !s.Seeking {
			s.Seeking = true
			s.load.reset()
			s.emit(UpdateSeekStarted)
			if s.loaded() {
				s.seek()
			}
		}
		return nil
	})
}

func (p *Player) SeekTo(ctx context.Context, v time.Duration, mode SeekMode) error {
	return p.For(0).seek(ctx, v, false, mode)
}

func (p *Player) SeekBy(ctx context.Context, v time.Duration, mode SeekMode) error {
	return p.For(0).seek(ctx, v, true, mode)
}

func (p *Player) SetVolume(ctx context.Context, v float64) error {
	return p.call(ctx, func(s *session) error {
		if !(v >= 0 && v <= 100) {
			return badArg()
		}
		s.Volume = v
		s.emit(UpdateSettings)
		if s.loaded() {
			s.enqueue(func(ctx context.Context) error { return s.backend.SetVolume(ctx, v) }, s.warn)
		}
		return nil
	})
}

func (p *Player) SetMuted(ctx context.Context, v bool) error {
	return p.call(ctx, func(s *session) error {
		s.Muted = v
		s.emit(UpdateSettings)
		if s.loaded() {
			s.enqueue(func(ctx context.Context) error { return s.backend.SetMuted(ctx, v) }, s.warn)
		}
		return nil
	})
}

func (p *Player) SetSpeed(ctx context.Context, v float64) error {
	return p.call(ctx, func(s *session) error {
		if !(v >= MinSpeed && v <= MaxSpeed) {
			return badArg()
		}
		s.Speed = v
		s.load.reset()
		s.emit(UpdateSettings)
		if s.loaded() {
			s.enqueue(func(ctx context.Context) error { return s.backend.SetSpeed(ctx, v) }, s.warn)
		}
		return nil
	})
}

// engine waits for a result without tying up the session loop.
func engine[T any](ctx context.Context, p *Player, g Generation, fn func(context.Context, Backend) (T, error)) (T, error) {
	var zero, value T
	done := make(chan error, 1)
	err := p.call(ctx, func(s *session) error {
		if !s.loaded() || g != 0 && g != s.Generation {
			return invalid()
		}
		item := s.itemCtx
		s.queue = append(s.queue, job{item, func(c context.Context) error {
			c, cancel := context.WithCancel(c)
			defer cancel()
			stop := context.AfterFunc(ctx, cancel)
			defer stop()
			if ctx.Err() != nil {
				return domain.E(domain.CodeCanceled, "player", ctx.Err())
			}
			var err error
			value, err = fn(c, s.backend)
			return err
		}, func(err error) {
			if item.Err() != nil {
				err = invalid()
			}
			done <- err
		}})
		return nil
	})
	if err != nil {
		return zero, err
	}
	select {
	case err := <-done:
		return value, err
	case <-p.quit:
		return zero, domain.E(domain.CodeClosed, "player", nil)
	case <-ctx.Done():
		return zero, domain.E(domain.CodeCanceled, "player", ctx.Err())
	}
}

// Controls act on one opened item. They fail with CodeInvalidState once another
// item has replaced it, so a choice made for one file never lands on the next.
type Controls struct {
	p *Player
	g Generation
}

// For binds item controls to a generation; the same methods on Player act on
// whatever is current.
func (p *Player) For(g Generation) Controls { return Controls{p, g} }

func (c Controls) Chapters(ctx context.Context) ([]Chapter, error) {
	return engine(ctx, c.p, c.g, func(ctx context.Context, b Backend) ([]Chapter, error) { return b.Chapters(ctx) })
}

// JumpChapter uses the same seek events as a timeline jump so skipped time
// cannot count towards watched coverage. Index is zero-based.
func (c Controls) JumpChapter(ctx context.Context, index int) error {
	if c.g == 0 {
		c.g = c.p.Snapshot().Generation
		if c.g == 0 {
			return invalid()
		}
	}
	chapters, err := c.Chapters(ctx)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(chapters) {
		return badArg()
	}
	return c.seek(ctx, chapters[index].Start, false, SeekExact)
}

func (p *Player) Chapters(ctx context.Context) ([]Chapter, error) { return p.For(0).Chapters(ctx) }

func (p *Player) JumpChapter(ctx context.Context, index int) error {
	return p.For(0).JumpChapter(ctx, index)
}

func (c Controls) Tracks(ctx context.Context) ([]Track, error) {
	return engine(ctx, c.p, c.g, func(ctx context.Context, b Backend) ([]Track, error) { return b.Tracks(ctx) })
}

func (c Controls) do(ctx context.Context, f func(context.Context, Backend) error) error {
	_, err := engine(ctx, c.p, c.g, func(ctx context.Context, b Backend) (struct{}, error) { return struct{}{}, f(ctx, b) })
	return err
}

func (c Controls) SelectTrack(ctx context.Context, k TrackKind, id TrackID) error {
	return c.do(ctx, func(ctx context.Context, b Backend) error { return b.SelectTrack(ctx, k, id) })
}

func (c Controls) AddSubtitle(ctx context.Context, path, title, lang string, selected bool) error {
	return c.do(ctx, func(ctx context.Context, b Backend) error { return b.AddSubtitle(ctx, path, title, lang, selected) })
}

func (c Controls) SetSubtitleDelay(ctx context.Context, d time.Duration) error {
	return c.do(ctx, func(ctx context.Context, b Backend) error { return b.SetSubtitleDelay(ctx, d) })
}

func (p *Player) Tracks(ctx context.Context) ([]Track, error) { return p.For(0).Tracks(ctx) }

func (p *Player) Stats(ctx context.Context) (Stats, error) {
	return engine(ctx, p, 0, func(ctx context.Context, b Backend) (Stats, error) { return b.Stats(ctx) })
}

func (p *Player) SelectTrack(ctx context.Context, k TrackKind, id TrackID) error {
	return p.For(0).SelectTrack(ctx, k, id)
}

func (p *Player) AddSubtitle(ctx context.Context, path, title, lang string, selected bool) error {
	return p.For(0).AddSubtitle(ctx, path, title, lang, selected)
}

func (p *Player) SetSubtitleDelay(ctx context.Context, d time.Duration) error {
	return p.For(0).SetSubtitleDelay(ctx, d)
}
