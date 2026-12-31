package playback

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func code(t *testing.T, err error, want domain.Code) {
	t.Helper()
	if domain.CodeOf(err) != want {
		t.Fatalf("want %s, got %v", want, err)
	}
}
func items() []Item { return []Item{{Path: "a", Start: time.Second}, {Path: "b"}, {Path: "c"}} }
func emit(t *testing.T, m *Mock, e Event) {
	t.Helper()
	check(t, m.Emit(t.Context(), e))
	synctest.Wait()
}
func TestTransitions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := t.Context()
		m := NewMock()
		p := New(m, Options{})
		defer p.Close()
		if p.Snapshot().Index != -1 || p.Snapshot().State != StateIdle {
			t.Fatal(p.Snapshot())
		}
		for _, err := range []error{p.Next(c), p.Play(c), p.Pause(c), p.Toggle(c), p.Stop(c), p.SeekBy(c, time.Second, SeekExact)} {
			code(t, err, domain.CodeInvalidState)
		}
		code(t, p.Load(c, nil, 0), domain.CodeInvalidArgument)
		code(t, p.Jump(c, -1), domain.CodeInvalidArgument)
		code(t, p.SetVolume(c, -1), domain.CodeInvalidArgument)
		code(t, p.SetSpeed(c, 0), domain.CodeInvalidArgument)
		ctx, cancel := context.WithCancel(c)
		cancel()
		code(t, p.Load(ctx, items(), 0), domain.CodeCanceled)
		list := items()
		check(t, p.Load(c, list[:2], 1))
		list[1].Path = "changed"
		check(t, p.Append(c, list[2:]))
		p.Playlist()[1].Path = "changed"
		if !slices.Equal(p.Playlist(), items()) {
			t.Fatal(p.Playlist())
		}
		synctest.Wait()
		check(t, p.Pause(c))
		synctest.Wait()
		if p.Snapshot().State != StatePaused || !m.State().Paused {
			t.Fatal(p.Snapshot())
		}
		check(t, p.Toggle(c))
		synctest.Wait()
		if p.Snapshot().State != StatePlaying {
			t.Fatal(p.Snapshot())
		}
		check(t, p.Previous(c))
		check(t, p.Jump(c, 2))
		code(t, p.Next(c), domain.CodeInvalidState)
		synctest.Wait()
		if p.Snapshot().Item.Path != "c" {
			t.Fatal(p.Snapshot())
		}
		check(t, p.Stop(c))
		synctest.Wait()
		if p.Snapshot().State != StateIdle || m.State().Stops != 1 {
			t.Fatal(p.Snapshot())
		}
		check(t, p.Close())
		check(t, p.Close())
		code(t, p.Load(c, items(), 0), domain.CodeClosed)
		code(t, p.Pause(c), domain.CodeClosed)
		if p.Snapshot().State != StateClosed || !m.State().Closed {
			t.Fatal(p.Snapshot())
		}
		ch, off := p.Subscribe()
		off()
		if _, ok := <-ch; ok {
			t.Fatal("subscription still open")
		}
	})
}
func TestOpeningAndSeeks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := t.Context()
		m := NewMock()
		m.HoldOpen = true
		m.HoldSeek = true
		p := New(m, Options{})
		defer p.Close()
		check(t, p.Load(c, items(), 0))
		check(t, p.Pause(c))
		check(t, p.SetVolume(c, 34))
		check(t, p.SetMuted(c, true))
		check(t, p.SetSpeed(c, 2))
		check(t, p.SeekTo(c, 10*time.Second, SeekExact))
		synctest.Wait()
		if v := m.State(); !v.Paused || len(v.Seeks) != 0 || v.Opens[0].Start != time.Second {
			t.Fatal(v)
		}
		emit(t, m, Event{Kind: EventLoaded, Generation: 1, Duration: time.Minute})
		if v := m.State(); !v.Paused || v.Volume != 34 || !v.Muted || v.Speed != 2 || !slices.Equal(v.Seeks, []time.Duration{10 * time.Second}) {
			t.Fatal(v)
		}
		for range 10 {
			check(t, p.SeekBy(c, 2*time.Second, SeekExact))
		}
		emit(t, m, Event{Kind: EventPosition, Generation: 1, Position: 0})
		if s := p.Snapshot(); !s.Seeking || s.Position != time.Second || len(m.State().Seeks) != 1 {
			t.Fatal(s, m.State())
		}
		complete := Event{Kind: EventSeeked, Generation: 1, Position: -1}
		emit(t, m, complete)
		if !slices.Equal(m.State().Seeks, []time.Duration{10 * time.Second, 30 * time.Second}) {
			t.Fatal(m.State())
		}
		emit(t, m, complete)
		if s := p.Snapshot(); s.Seeking || s.Position != 30*time.Second || s.State != StatePaused {
			t.Fatal(s)
		}
		check(t, p.SeekBy(c, time.Hour, SeekKeyframe))
		synctest.Wait()
		emit(t, m, complete)
		if p.Snapshot().Position != time.Minute {
			t.Fatal(p.Snapshot())
		}
		check(t, p.SeekBy(c, -time.Hour, SeekExact))
		synctest.Wait()
		emit(t, m, complete)
		if p.Snapshot().Position != 0 {
			t.Fatal(p.Snapshot())
		}
		check(t, p.Next(c))
		synctest.Wait()
		if !m.State().Paused {
			t.Fatal("the new file started before its mute and volume settings were applied")
		}
		emit(t, m, Event{Generation: 2, Kind: EventLoaded, Duration: time.Minute})
		if s := p.Snapshot(); s.Volume != 34 || !s.Muted || s.Speed != 2 || s.State != StatePlaying || m.State().Paused {
			t.Fatal(s)
		}
	})
}
func TestOrderedUpdates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := t.Context()
		m := NewMock()
		m.HoldOpen = true
		p := New(m, Options{AutoAdvance: true})
		defer p.Close()
		ch, off := p.Subscribe()
		defer off()
		for range 100 {
			check(t, p.Load(c, items(), 0))
			check(t, p.Next(c))
		}
		synctest.Wait()
		emit(t, m, Event{Kind: EventLoaded, Generation: 199})
		emit(t, m, Event{Kind: EventEnded, Outcome: OutcomeEOF, Generation: 199})
		emit(t, m, Event{Kind: EventShutdown, Generation: 199})
		if p.Snapshot().State != StateOpening {
			t.Fatal(p.Snapshot())
		}
		emit(t, m, Event{Kind: EventLoaded, Generation: 200, Duration: time.Minute})
		emit(t, m, Event{Kind: EventEnded, Generation: 200, Outcome: OutcomeEOF})
		if s := p.Snapshot(); s.Index != 2 || s.Generation != 201 {
			t.Fatal(s)
		}
		emit(t, m, Event{Kind: EventLoaded, Generation: 201, Duration: time.Minute})
		for i := range 50 {
			emit(t, m, Event{Kind: EventPosition, Generation: 201, Position: time.Duration(i) * time.Second})
			time.Sleep(20 * time.Millisecond)
		}
		check(t, p.Close())
		var ended Generation
		var positions int
		var last UpdateKind
		for u := range ch {
			last = u.Kind
			if last == UpdateClosed {
				continue
			}
			if u.Snapshot.Generation != ended+1 {
				t.Fatal(ended, u)
			}
			if last == UpdatePosition {
				positions++
			}
			if last != UpdateItemEnded {
				continue
			}
			ended++
			switch ended {
			case 200:
				if u.Outcome != OutcomeEOF || u.Snapshot.State != StateEnded || u.Snapshot.Position != time.Minute {
					t.Fatal(u)
				}
			case 201:
				if u.Snapshot.Position != 49*time.Second {
					t.Fatal(u)
				}
			default:
				if u.Outcome != OutcomeStopped {
					t.Fatal(u)
				}
			}
		}
		if ended != 201 || last != UpdateClosed || positions == 0 || positions > 5 {
			t.Fatal(ended, last, positions)
		}
	})
}
func TestFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMock()
		m.HoldOpen = true
		p := New(m, Options{AutoAdvance: true})
		defer p.Close()
		c := t.Context()
		check(t, p.Load(c, items(), 0))
		time.Sleep(30 * time.Second)
		synctest.Wait()
		code(t, p.Snapshot().Err, domain.CodeTimeout)
		if m.State().Stops != 1 || p.Snapshot().State != StateFailed || p.Snapshot().Index != 0 {
			t.Fatal(p.Snapshot(), m.State())
		}
		check(t, p.Next(c))
		synctest.Wait()
		emit(t, m, Event{Generation: 2, Kind: EventShutdown})
		code(t, p.Snapshot().Err, domain.CodeBackendUnavailable)
		code(t, p.Next(c), domain.CodeBackendUnavailable)
		check(t, p.Close())
		m = NewMock()
		m.OpenError = domain.E(domain.CodeOpenFailed, "decode", nil)
		p = New(m, Options{AutoAdvance: true})
		defer p.Close()
		check(t, p.Load(c, items(), 0))
		synctest.Wait()
		if s := p.Snapshot(); s.Index != 0 || s.State != StateFailed || s.Err != m.OpenError {
			t.Fatal(s)
		}
	})
}
func TestDelayedClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMock()
		m.Delay = time.Hour
		p := New(m, Options{})
		start := time.Now()
		check(t, p.Load(t.Context(), items(), 0))
		synctest.Wait()
		emit(t, m, Event{Generation: 1, Kind: EventBuffering, Flag: true})
		if !p.Snapshot().Buffering {
			t.Fatal(p.Snapshot())
		}
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() { p.Snapshot(); p.Close() })
		}
		wg.Wait()
		if time.Since(start) != 0 || !m.State().Closed {
			t.Fatal("close waited on engine delay")
		}
	})
}
func TestTracksAndStats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMock()
		m.Streams = []Track{{Kind: TrackAudio, ID: "a"}}
		m.Metrics.Width = 640
		p := New(m, Options{})
		defer p.Close()
		c := t.Context()
		_, err := p.Tracks(c)
		code(t, err, domain.CodeInvalidState)
		check(t, p.Load(c, items(), 0))
		synctest.Wait()
		check(t, p.AddSubtitle(c, "a.srt", "A", "eng", true))
		check(t, p.SelectTrack(c, TrackAudio, "a"))
		code(t, p.SelectTrack(c, TrackAudio, "b"), domain.CodeInvalidArgument)
		check(t, p.SetSubtitleDelay(c, time.Second))
		ts, err := p.Tracks(c)
		check(t, err)
		st, err := p.Stats(c)
		check(t, err)
		if st.Width != 640 || len(ts) != 2 || !ts[0].Selected || !ts[1].Selected || m.State().SubtitleDelay != time.Second || !p.Capabilities().ExternalSubtitles {
			t.Fatal(ts, st)
		}
	})
}

// synctest also fails the test if any worker, relay or actor outlives the bubble.
func TestBackpressureAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMock()
		p := New(m, Options{})
		defer p.Close()
		_, off := p.Subscribe()
		c := t.Context()
		check(t, p.Load(c, items(), 0))
		synctest.Wait()
		for i := range 400 {
			check(t, p.SetMuted(c, i%2 == 0))
		}
		synctest.Wait()
		if m.State().Muted || p.Snapshot().Muted {
			t.Fatal("last mute lost")
		}
		off()
		off()
		_, off = p.Subscribe()
		for range 200 {
			check(t, p.SetVolume(c, 10))
		}
		check(t, p.Close())
		off()
		m = NewMock()
		for range cap(m.Events()) {
			check(t, m.Emit(c, Event{Kind: EventPosition}))
		}
		done := make(chan error, 1)
		go func() { done <- m.Emit(c, Event{Kind: EventLoaded}) }()
		synctest.Wait()
		check(t, m.Close())
		code(t, <-done, domain.CodeClosed)
	})
}

func TestSlowQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMock()
		m.Delay = time.Second
		p := New(m, Options{})
		defer p.Close()
		check(t, p.Load(t.Context(), items(), 0))
		time.Sleep(6 * time.Second)
		synctest.Wait()
		c, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { _, err := p.Stats(c); result <- err }()
		synctest.Wait()
		emit(t, m, Event{Generation: 1, Kind: EventPosition, Position: 12 * time.Second})
		if p.Snapshot().Position != 12*time.Second {
			t.Fatal(p.Snapshot())
		}
		cancel()
		code(t, <-result, domain.CodeCanceled)
	})
}

func TestPositionCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMock()
		p := New(m, Options{})
		defer p.Close()
		ch, off := p.Subscribe()
		defer off()
		check(t, p.Load(t.Context(), items(), 0))
		synctest.Wait()
		for i := range 100 {
			emit(t, m, Event{Generation: 1, Kind: EventPosition, Position: time.Second + time.Duration(i)*10*time.Millisecond})
			time.Sleep(10 * time.Millisecond)
		}
		check(t, p.Stop(t.Context()))
		check(t, p.Close())
		var count int
		for u := range ch {
			switch u.Kind {
			case UpdatePosition:
				count++
			case UpdateItemEnded:
				if u.Snapshot.Position != 1990*time.Millisecond {
					t.Fatal(u)
				}
			}
		}
		// Five at the regular rate, and the last one held back until the stop.
		if count != 6 {
			t.Fatalf("got %d position updates in one second", count)
		}
	})
}

// brokenControls refuses every control but opens media normally.
type brokenControls struct{ *Mock }

func (brokenControls) Seek(context.Context, time.Duration, SeekMode) error {
	return domain.E(domain.CodeUnsupported, "seek", nil)
}
func (brokenControls) SetVolume(context.Context, float64) error {
	return domain.E(domain.CodeUnsupported, "volume", nil)
}

func TestFailedControlsKeepPlaying(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMock()
		p := New(brokenControls{m}, Options{})
		defer p.Close()
		updates, cancel := p.Subscribe()
		defer cancel()
		check(t, p.Load(t.Context(), items(), 1))
		synctest.Wait()
		check(t, p.SeekTo(t.Context(), 20*time.Second, SeekExact))
		check(t, p.SetVolume(t.Context(), 30))
		synctest.Wait()
		if s := p.Snapshot(); s.State != StatePlaying || s.Seeking || s.Err != nil || m.State().Stops != 0 {
			t.Fatalf("control failure ended playback: %+v", s)
		}
		reported := 0
		for len(updates) > 0 {
			if u := <-updates; domain.CodeOf(u.Snapshot.Err) == domain.CodeUnsupported {
				reported++
			}
		}
		if reported != 3 { // volume at load, the seek, the volume change
			t.Fatalf("got %d reports", reported)
		}
		emit(t, m, Event{Generation: 1, Kind: EventPosition, Position: 5 * time.Second})
		if p.Snapshot().Position != 5*time.Second {
			t.Fatal("position is stuck after a failed seek")
		}
	})
}

func TestOpeningFailuresAndTracks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := t.Context()
		m := NewMock()
		m.HoldOpen = true
		p := New(brokenControls{m}, Options{})
		defer p.Close()
		ch, off := p.Subscribe()
		defer off()
		check(t, p.Load(c, items(), 0))
		check(t, p.Pause(c))
		emit(t, m, Event{Kind: EventTracksChanged, Generation: 1})
		emit(t, m, Event{Kind: EventLoaded, Generation: 1, Duration: time.Minute})
		if !m.State().Paused {
			t.Fatal("a refused volume swallowed the pause")
		}
		code(t, p.SetSpeed(c, 1000), domain.CodeInvalidArgument)
		check(t, p.Close())
		var state State
		tracks := 0
		for u := range ch {
			if u.At.IsZero() {
				t.Fatal("update without a time")
			}
			if u.Kind == UpdateState {
				state = u.Snapshot.State
			}
			if u.Kind == UpdateTracks {
				tracks++
				if state != StatePaused {
					t.Fatal("tracks announced before they can be read")
				}
			}
		}
		if tracks != 1 {
			t.Fatal(tracks)
		}
	})
}

func TestSeekResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := t.Context()
		m := NewMock()
		m.HoldSeek = true
		p := New(m, Options{})
		defer p.Close()
		check(t, p.Load(c, items(), 0))
		synctest.Wait()
		check(t, p.SeekTo(c, 3*time.Second, SeekKeyframe))
		check(t, p.SeekTo(c, 3*time.Second, SeekExact))
		synctest.Wait()
		emit(t, m, Event{Kind: EventSeeked, Generation: 1})
		if s := p.Snapshot(); !s.Seeking || len(m.State().Seeks) != 2 {
			t.Fatal("exact seek dropped", s, m.State().Seeks)
		}
		emit(t, m, Event{Kind: EventSeeked, Generation: 1})
		if s := p.Snapshot(); s.Seeking || s.Position != 0 {
			t.Fatal("landing at zero ignored", s)
		}
	})
}

func TestBoundControlsAndJump(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := t.Context()
		m := NewMock()
		p := New(m, Options{})
		defer p.Close()
		check(t, p.Load(c, items(), 0))
		synctest.Wait()
		first := p.For(1)
		check(t, first.SetSubtitleDelay(c, time.Second))
		ch, off := p.Subscribe()
		defer off()
		emit(t, m, Event{Kind: EventJumped, Generation: 1})
		if u := <-ch; u.Kind != UpdateSeeked {
			t.Fatal(u)
		}
		check(t, p.Next(c))
		synctest.Wait()
		code(t, first.SetSubtitleDelay(c, 2*time.Second), domain.CodeInvalidState)
		if m.State().SubtitleDelay != time.Second {
			t.Fatal("stale control reached the next item")
		}
		emit(t, m, Event{Kind: EventEnded, Outcome: OutcomeStopped, Generation: 2})
		emit(t, m, Event{Kind: EventShutdown, Generation: 2})
		if s := p.Snapshot(); s.State != StateFailed || domain.CodeOf(s.Err) != domain.CodeBackendUnavailable {
			t.Fatal("silent engine death", s)
		}
	})
}

func TestOwnerAtFirstPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m := NewMock()
		m.HoldOpen = true
		owner, reads := 5, 0
		p := New(m, Options{Owner: func() int {
			reads++
			return owner
		}})
		defer p.Close()
		check(t, p.Load(ctx, items(), 0))
		check(t, p.Pause(ctx))
		emit(t, m, Event{Kind: EventLoaded, Generation: 1})
		if s := p.Snapshot(); s.State != StatePaused || reads != 0 {
			t.Fatal(s, reads)
		}
		owner = 0
		check(t, p.Play(ctx))
		synctest.Wait()
		owner = 6
		check(t, p.Pause(ctx))
		check(t, p.Play(ctx))
		synctest.Wait()
		if s := p.Snapshot(); s.State != StatePlaying || s.Owner != 0 || reads != 1 {
			t.Fatal(s, reads)
		}
		check(t, p.Jump(ctx, 0))
		emit(t, m, Event{Kind: EventLoaded, Generation: 2})
		if s := p.Snapshot(); s.State != StatePlaying || s.Owner != 6 || reads != 2 {
			t.Fatal(s, reads)
		}
	})
}
