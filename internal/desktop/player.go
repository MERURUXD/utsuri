package desktop

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/app"
	"utsuri/internal/domain"
	"utsuri/internal/playback"
	"utsuri/internal/settings"
)

var speeds = []float64{0.5, 0.75, 1, 1.25, 1.5, 2, 3}

// ending is what shows once an episode has played to its end.
type ending uint8

const (
	endNone    ending = iota
	endNext           // another episode follows
	endMissing        // one follows, but has no file here
	endDone           // that was the last one
)

// billing is what the library knows about the item playing.
type billing struct {
	key          string // of the item
	ep           *domain.EpisodeView
	series       *domain.Series
	eps          []domain.EpisodeView
	next         *domain.EpisodeView // playlist target, or the missing episode at the end
	nextDuration time.Duration
}

// streams are the tracks of the file playing, and the subtitle files beside
// it.
type streams struct {
	tracks []playback.Track
	files  []domain.SubtitleTrack
}

// player is one stay in the player, over any number of episodes. Its fields
// belong to the main thread, but for what the comments name.
type player struct {
	grown *ui.Signal[bool] // the stage is about to fill the window
	*desk
	req    app.PlayRequest
	origin any // the identity of the picture it grew from
	ctx    context.Context
	cancel context.CancelFunc
	work   chan func(context.Context) // commands, run in order
	once   sync.Once

	// The first picture press, read and written only on the command queue.
	clickItem playback.Controls
	undoClick func(context.Context) error

	mu     sync.Mutex
	pb     *app.Playback // under mu until open is set, then fixed
	closed bool          // under mu

	open    *ui.Signal[*app.Playback]
	video   *ui.VideoPlayer
	screen  Screen
	snap    *ui.Signal[playback.Snapshot]
	bill    *ui.Signal[*billing]
	tracks  *ui.Signal[*streams]
	delay   *ui.Signal[time.Duration]
	err     *ui.Signal[error]
	end     *ui.Signal[ending]
	left    *ui.Signal[int] // seconds until the next episode, -1 for no countdown
	started *ui.Signal[bool]
	aim     *ui.Signal[time.Duration] // where a seek heads, -1 for nowhere
	bar     *ui.Signal[bool]          // whether the controls show
	hold    *ui.Signal[int]           // open menus, which keep them

	sent     time.Duration // target in flight, while aim holds the latest request
	rest     func()
	tick     func()
	entered  bool // full screen, by itself
	leaving  bool
	media    media
	playTier playback.Upscale
	danmaku  danmakuState
}

func (d *desk) play(r app.PlayRequest, origin any) {
	d.playWithTier(r, origin, playback.Upscale(d.prefs.Peek().Upscale))
}

func (d *desk) playWithTier(r app.PlayRequest, origin any, tier playback.Upscale) {
	if d.player.Peek() != nil || d.ctx.Err() != nil {
		return
	}
	set := d.prefs.Peek()
	r.Manual = true
	r.NoResume = !set.Resume
	r.Initial = &app.PlaybackSettings{Volume: set.Volume, Speed: set.Speed, Upscale: tier}
	r.AudioLanguages = []string{set.AudioLanguage}
	switch set.SubtitleLanguage {
	case "off":
		r.NoSubtitles = true
	case "zh-Hant":
		r.SubtitleLanguages = []string{"zh-Hant", "zh-Hans", "zh"}
	case "ja":
		r.SubtitleLanguages = []string{"ja", "zh-Hans", "zh"}
	default:
		r.SubtitleLanguages = []string{"zh-Hans", "zh", "zh-Hant"}
	}
	p := &player{
		desk: d, req: r, origin: origin, playTier: tier, work: make(chan func(context.Context), 32),
		open: ui.NewSignal[*app.Playback](nil), snap: ui.NewSignal(playback.Snapshot{State: playback.StateOpening, Index: -1, Speed: set.Speed, Volume: set.Volume}),
		bill: ui.NewSignal[*billing](nil), tracks: ui.NewSignal(&streams{}),
		delay: ui.NewSignal(time.Duration(0)), err: ui.NewSignal[error](nil), end: ui.NewSignal(endNone), left: ui.NewSignal(-1),
		started: ui.NewSignal(false), aim: ui.NewSignal(time.Duration(-1)), bar: ui.NewSignal(true), grown: ui.NewSignal(false), hold: ui.NewSignal(0),
	}
	p.ctx, p.cancel = context.WithCancel(d.ctx)
	d.player.Set(p)
	if ui.Untrack(d.c.Preferences).ReduceMotion {
		p.grown.Set(true)
		d.under.Set(true)
	} else {
		// The controls come when the picture has nearly arrived under them.
		d.c.After(openTime*3/5, func() { p.grown.Set(true) })
		// The pages go once the picture has grown over them.
		d.c.After(openTime+80*time.Millisecond, func() {
			if d.player.Peek() == p {
				d.under.Set(true)
			}
		})
	}
	d.jobs.Go(p.serve)
	p.begin()
}

// serve runs commands one after another, so that quick presses keep order.
func (p *player) serve() {
	for {
		select {
		case fn := <-p.work:
			fn(p.ctx)
		case <-p.ctx.Done():
			// Closing the window can cancel the timer for the picture's return.
			p.shut()
			return
		}
	}
}

func (p *player) begin() {
	p.err.Set(nil)
	p.jobs.Go(func() {
		pb, err := p.App.OpenPlayer(p.ctx, p.req)
		if err != nil {
			if p.ctx.Err() == nil {
				p.Logger.Error("open player", "error", err)
				p.c.Post(func() { p.err.Set(err) })
			}
			return
		}
		p.mu.Lock()
		late := p.closed
		if !late {
			p.pb = pb
		}
		p.mu.Unlock()
		if late {
			p.release(pb)
			return
		}
		p.c.Post(func() { p.attach(pb) })
	})
}

func (p *player) release(pb *app.Playback) {
	if err := pb.Close(); err != nil {
		p.Logger.Error("close player", "error", err)
	}
}

func (p *player) attach(pb *app.Playback) {
	if p.leaving || p.ctx.Err() != nil {
		return
	}
	if p.Screen != nil {
		if v := p.Screen(); v != nil {
			p.screen = v
			p.video = ui.NewEngineVideoPlayer(v)
		}
	}
	p.open.Set(pb)
	if p.prefs.Peek().AutoFullscreen && !p.full() {
		p.entered = true
		p.ToggleFullScreen()
		if p.leaving || p.ctx.Err() != nil {
			return
		}
	}
	p.wake()
	// Entering fullscreen can pump a nested window loop. Start posting
	// only after it returns so a new state cannot overtake the opening
	// snapshot in the outer loop's batch.
	p.jobs.Go(func() {
		for u := range pb.Updates {
			p.c.Post(func() { p.apply(u) })
		}
	})
}

func (p *player) full() bool { return p.c.TitleBar().Peek().ControlsLeft == 0 }

func (p *player) apply(u playback.Update) {
	s, prev := u.Snapshot, p.snap.Peek()
	if p.leaving || p.ctx.Err() != nil || s.Generation < prev.Generation {
		return
	}
	if u.Kind == playback.UpdateItemEnded {
		if u.Outcome == playback.OutcomeEOF && prev.State == playback.StateEnded {
			p.finish()
		}
		p.reload()
		return
	}
	if u.Kind == playback.UpdateClosed {
		p.countdown(-1)
		p.stopMedia()
		return
	}
	p.updateDanmaku(u)
	p.snap.Set(s)
	if s.Generation != prev.Generation {
		p.aim.Set(-1)
		p.bill.Set(nil)
		p.tracks.Set(&streams{})
		p.delay.Set(0)
		p.identify(s)
	} else if s.State != playback.StatePlaying && s.State != playback.StatePaused {
		p.aim.Set(-1)
	} else if u.Kind == playback.UpdateSeeked && prev.Seeking {
		// The session can finish before the command queue returns from
		// SeekTo. Only the ordered updates know when to drop the preview.
		if to := p.aim.Peek(); to >= 0 && to != p.sent && s.Err == nil {
			p.sendSeek(to)
		} else {
			p.aim.Set(-1)
		}
	}
	// A shutdown can replace an ending even without opening another file.
	if s.State != playback.StateEnded && p.end.Peek() != endNone {
		p.end.Set(endNone)
		p.countdown(-1)
	}
	if s.State == playback.StateFailed {
		if s.Err != nil {
			p.err.Set(s.Err)
		} else {
			p.err.Set(domain.E(domain.CodeOpenFailed, "play", nil))
		}
	} else {
		p.err.Set(nil)
	}
	p.updateMedia(u, prev)
	if u.Kind == playback.UpdateTracks || u.Kind == playback.UpdateState && (s.State == playback.StatePlaying || s.State == playback.StatePaused) {
		p.listTracks(s.Generation, nil)
	}
	if u.Kind == playback.UpdateState {
		p.wake()
	}
}

func (p *player) current(g playback.Generation) bool {
	return !p.leaving && p.ctx.Err() == nil && p.snap.Peek().Generation == g
}

func (p *player) identify(s playback.Snapshot) {
	pb := p.open.Peek()
	if pb == nil {
		p.mu.Lock()
		pb = p.pb
		p.mu.Unlock()
	}
	p.jobs.Go(func() {
		b := &billing{key: s.Item.Path}
		var err error
		var prefs domain.AssetPrefs
		b.ep, b.series, err = pb.Identify(p.ctx, s.Item)
		if err == nil && b.series != nil {
			b.eps, err = p.App.Episodes(p.ctx, b.series.ID)
			// Use the same unambiguous titles as the detail page without
			// changing local names or fetching metadata during playback.
			if meta, e := p.App.Metadata(p.ctx, b.series.ID); e == nil {
				titles := app.EpisodeTitles(b.eps, meta)
				for i := range b.eps {
					ep := &b.eps[i].Episode
					if ep.Title == "" {
						ep.Title = titles[ep.ID].Title
					}
				}
				if b.ep.Episode.Title == "" {
					b.ep.Episode.Title = titles[b.ep.Episode.ID].Title
				}
			}
			for _, a := range b.ep.Assets {
				if a.Path == b.key {
					prefs, _ = p.App.Prefs(p.ctx, a.Asset.ID)
				}
			}
			b.eps = slices.DeleteFunc(b.eps, func(e domain.EpisodeView) bool { return e.Episode.Kind.Extra() && e.Episode.ID != b.ep.Episode.ID })
			b.findNext(pb.Playlist(), s.Index)
		}
		if err != nil && p.ctx.Err() == nil {
			p.Logger.Error("identify", "error", err)
		}
		p.c.Post(func() {
			if p.current(s.Generation) {
				p.bill.Set(b)
				if p.end.Peek() == endDone && b.next != nil {
					p.end.Set(endMissing)
				}
				p.delay.Set(prefs.SubtitleDelay)
				p.publishMedia(b)
			}
		})
	})
}

func (b *billing) findNext(list []playback.Item, index int) {
	i := slices.IndexFunc(b.eps, func(e domain.EpisodeView) bool { return e.Episode.ID == b.ep.Episode.ID })
	if i < 0 {
		return
	}
	for _, e := range b.eps[i+1:] {
		if index+1 < len(list) {
			// The playlist skips offline files and chooses a particular version.
			for _, a := range e.Assets {
				if a.Path == list[index+1].Path {
					b.next, b.nextDuration = &e, duration(a)
					return
				}
			}
		} else if !slices.ContainsFunc(e.Assets, func(a domain.AssetView) bool { return a.Path == b.key }) {
			// At the end of a combined file, report the first episode it lacks.
			b.next = &e
			return
		}
	}
}

func (p *player) listTracks(g playback.Generation, ready func()) {
	p.do(func(ctx context.Context, pb *app.Playback) error {
		ts, err := pb.For(g).Tracks(ctx)
		if err != nil && ready == nil {
			return nil // a file on its way in or out has none
		}
		subs, _ := pb.Sidecars()
		p.c.Post(func() {
			if !p.current(g) {
				return
			}
			// Even when the track query failed, the file picker and
			// external subtitle files are still useful.
			p.tracks.Set(&streams{ts, subs})
			if ready != nil {
				ready()
			}
		})
		return nil
	})
}

// do queues a command. Presses beyond what the queue holds are dropped, as
// the engine is stuck then.
func (p *player) do(fn func(context.Context, *app.Playback) error) {
	p.doFor(0, fn)
}

// The queue can be a file ahead of the window. Only session-wide commands
// (generation zero) may follow it to the new file.
func (p *player) doFor(g playback.Generation, fn func(context.Context, *app.Playback) error) bool {
	pb := p.open.Peek()
	if pb == nil {
		return false
	}
	select {
	case p.work <- func(ctx context.Context) {
		if g != 0 && pb.Snapshot().Generation != g {
			return
		}
		if err := fn(ctx, pb); err != nil && ctx.Err() == nil && domain.CodeOf(err) != domain.CodeInvalidState {
			p.Logger.Warn("playback command", "error", err)
			p.c.Post(func() {
				if !p.leaving && (g == 0 || p.current(g)) {
					p.fail(failure(err))
				}
			})
		}
	}:
		return true
	default:
		return false
	}
}

func (p *player) playing() bool { return p.snap.Get().State == playback.StatePlaying }

func (p *player) toggle() { p.togglePlayback(0) }

// clicks is the picture's click count, or zero for a button or shortcut.
func (p *player) togglePlayback(clicks int) {
	p.wake()
	if p.err.Peek() != nil || p.end.Peek() != endNone {
		return
	}
	var g playback.Generation
	if clicks != 0 {
		// A second press on a fading Next button can hit the picture.
		// Only toggle a file that was ready at the time of the press.
		s := p.snap.Peek()
		if s.State == playback.StateOpening {
			return
		}
		g = s.Generation
	}
	p.doFor(g, func(ctx context.Context, pb *app.Playback) error {
		switch clicks {
		case 1:
			var err error
			p.clickItem, p.undoClick, err = pb.ToggleWithUndo(ctx)
			return err
		case 2:
			if p.undoClick != nil {
				return p.undoClick(ctx)
			}
			return p.clickItem.Toggle(ctx)
		default:
			// Keep a Space press between the two clicks.
			p.undoClick = nil
			return pb.Toggle(ctx)
		}
	})
}

// now is the position to show: a seek shows where it goes at once.
func (p *player) now() time.Duration {
	if v := p.aim.Get(); v >= 0 {
		return v
	}
	return p.snap.Get().Position
}

// seek goes to v. While one seek runs, later ones replace each other.
func (p *player) seek(v time.Duration) {
	s := p.snap.Peek()
	if s.State != playback.StatePlaying && s.State != playback.StatePaused {
		return
	}
	pending := p.aim.Peek() >= 0
	to := max(0, min(v, s.Duration))
	p.aim.Set(to)
	p.wake()
	if !pending {
		p.sendSeek(to)
	}
}

func (p *player) sendSeek(to time.Duration) {
	g := p.snap.Peek().Generation
	p.sent = to
	queued := p.doFor(g, func(ctx context.Context, pb *app.Playback) error {
		err := pb.SeekTo(ctx, to, playback.SeekExact)
		if err != nil {
			p.c.Post(func() {
				if p.current(g) {
					p.aim.Set(-1)
				}
			})
		}
		return err
	})
	if !queued {
		p.aim.Set(-1)
	}
}

func (p *player) step(way float64) {
	from := p.snap.Peek().Position
	if v := p.aim.Peek(); v >= 0 {
		from = v
	}
	p.seek(from + time.Duration(way*float64(p.prefs.Peek().SeekStep)*float64(time.Second)))
}

func (p *player) speed(v float64) {
	p.do(func(ctx context.Context, pb *app.Playback) error { return pb.SetSpeed(ctx, v) })
}

func (p *player) volume(v float64) {
	v = max(0, min(v, 100))
	p.do(func(ctx context.Context, pb *app.Playback) error {
		if v > 0 && pb.Snapshot().Muted {
			if err := pb.SetMuted(ctx, false); err != nil {
				return err
			}
		}
		return pb.SetVolume(ctx, v)
	})
	p.wake()
}

func (p *player) mute() {
	p.do(func(ctx context.Context, pb *app.Playback) error { return pb.SetMuted(ctx, !pb.Snapshot().Muted) })
	p.wake()
}

func (p *player) previous() {
	if s := p.snap.Peek(); s.State != playback.StateOpening {
		p.playIndex(s.Index - 1)
	}
}

// follows says whether the engine has an item after this one.
func (p *player) follows() bool {
	pb, i := p.open.Get(), p.snap.Get().Index
	return pb != nil && i >= 0 && i+1 < len(pb.Playlist())
}

func (p *player) advance() {
	if p.snap.Peek().State != playback.StateOpening && p.follows() {
		p.playIndex(p.snap.Peek().Index + 1)
	}
}

func (p *player) playIndex(i int) {
	if i < 0 || p.leaving {
		return
	}
	p.countdown(-1)
	p.doFor(p.snap.Peek().Generation, func(ctx context.Context, pb *app.Playback) error { return pb.Jump(ctx, i) })
}

// jump plays an episode of the same series, through the playlist when it has it.
func (p *player) jump(e domain.EpisodeView) {
	a := local(e)
	pb := p.open.Peek()
	if a == nil || pb == nil {
		return
	}
	if i := slices.IndexFunc(pb.Playlist(), func(i playback.Item) bool { return i.Path == a.Path }); i >= 0 {
		p.playIndex(i)
		return
	}
	p.restart(app.PlayRequest{EpisodeID: e.Episode.ID})
}

func (p *player) retry() {
	s := p.snap.Peek()
	if p.open.Peek() == nil || s.Index < 0 || s.Item.Path == "" {
		// Only repeat the original request if no playlist item was resolved.
		p.restart(p.req)
	} else if domain.CodeOf(s.Err) == domain.CodeBackendUnavailable {
		r := app.PlayRequest{Path: s.Item.Path, NoNext: p.req.NoNext}
		if s.Index == 0 {
			// Only the first item inherits the requested starting position.
			r.StartOver, r.From = p.req.StartOver, p.req.From
		}
		p.restart(r)
	} else {
		// Keep the exact version, start position and the rest of this playlist.
		p.playIndex(s.Index)
	}
}

// restart opens something else in the same player.
func (p *player) restart(r app.PlayRequest) {
	d := p.desk
	p.quit(func() { d.playWithTier(r, p.origin, p.playTier) })
}

func (p *player) finish() {
	switch b := p.bill.Peek(); {
	case p.follows():
		p.end.Set(endNext)
		if set := p.prefs.Peek(); set.AutoNext {
			if set.NextDelay == 0 {
				p.advance()
				return
			}
			p.countdown(set.NextDelay)
		}
	case b != nil && b.next != nil:
		p.end.Set(endMissing)
	default:
		p.end.Set(endDone)
	}
	p.bar.Set(true)
}

func (p *player) countdown(n int) {
	if p.tick != nil {
		p.tick()
		p.tick = nil
	}
	p.left.Set(n)
	switch {
	case n > 0:
		g := p.snap.Peek().Generation
		p.tick = p.c.After(time.Second, func() {
			if p.current(g) && p.end.Peek() == endNext {
				p.tick = nil
				p.countdown(n - 1)
			}
		})
	case n == 0:
		p.advance()
	}
}

// wake shows the controls, and hides them once the pointer has rested.
func (p *player) controls() bool { return p.bar.Get() && p.grown.Get() }

func (p *player) wake() {
	if p.rest != nil {
		p.rest()
		p.rest = nil
	}
	p.bar.Set(true)
	p.rest = p.c.After(time.Duration(p.prefs.Peek().HideAfter*float64(time.Second)), func() {
		p.rest = nil
		if p.playing() && p.hold.Peek() == 0 && p.aim.Peek() < 0 && p.err.Peek() == nil && p.end.Peek() == endNone {
			p.bar.Set(false)
		}
	})
}

func (p *player) keep(open bool) {
	if open {
		// Assistive technology can open a menu while the controls are idle.
		p.bar.Set(true)
		p.hold.Set(p.hold.Peek() + 1)
	} else {
		p.hold.Set(max(0, p.hold.Peek()-1))
		p.wake()
	}
}

// back leaves the player: the page returns under it, and its picture shrinks
// into the card it came from.
func (p *player) back() { p.quit(nil) }

func (p *player) quit(then func()) {
	if p.leaving {
		return
	}
	p.leaving = true
	p.danmaku.close()
	p.stopMedia()
	for _, stop := range []func(){p.rest, p.tick} {
		if stop != nil {
			stop()
		}
	}
	d := p.desk
	if v := p.snap.Peek().Volume; p.open.Peek() != nil && v != d.prefs.Peek().Volume {
		d.set(func(s *settings.Settings) { s.Volume = v })
	}
	if p.entered && p.full() && then == nil {
		p.ToggleFullScreen()
	}
	if p.snap.Peek().State == playback.StateOpening {
		// A file that finishes opening during the return animation would
		// start playing and create a history entry after Back.
		p.cancel()
	} else if p.playing() {
		p.do(func(ctx context.Context, pb *app.Playback) error { return pb.Pause(ctx) })
	}
	end := func() {
		if p.video != nil {
			p.video.Close()
		}
		d.jobs.Go(func() {
			p.shut()
			d.c.Post(func() {
				d.reload()
				if then != nil {
					then()
				}
			})
		})
	}
	if then != nil {
		d.player.Set(nil)
		end()
		return
	}
	d.under.Set(false)
	d.player.Set(nil)
	if ui.Untrack(d.c.Preferences).ReduceMotion {
		end()
	} else {
		// The last picture stays up until it has landed.
		d.c.After(openTime+80*time.Millisecond, end)
	}
}

// shut closes the engine and waits until the position is saved. It may run on
// any thread, and more than once.
func (p *player) shut() {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		pb := p.pb
		p.mu.Unlock()
		p.cancel()
		// OnWillQuit waits for us. Never wait for the main thread here.
		p.c.Post(p.stopMedia)
		if pb != nil {
			p.release(pb)
		}
	})
}
