//go:build mpv && !windows

package mpv

import (
	"testing"

	"utsuri/internal/playback"
)

type heldPauseReports struct {
	*Backend
	reports chan playback.Event
}

func (b *heldPauseReports) Events() <-chan playback.Event { return b.reports }

func playWithHeldReports(t *testing.T) (*playback.Player, *heldPauseReports) {
	t.Helper()
	file, _ := clip(t)
	b := &heldPauseReports{newEngine(t), make(chan playback.Event)}
	p := playback.New(b, playback.Options{})
	t.Cleanup(func() { must(t, p.Close()) })
	must(t, p.Load(t.Context(), []playback.Item{{Path: file}}, 0))
	loaded := wait(t, b.Backend, 1, playback.EventLoaded)
	paused, err := b.Paused(t.Context())
	must(t, err)
	if !paused {
		t.Fatal("native playback started before the session received the load event")
	}
	b.reports <- loaded
	// Let the initial resume reach the observer before testing later toggles.
	b.reports <- b.report(t, false)
	return p, b
}

func (b *heldPauseReports) report(t *testing.T, paused bool) playback.Event {
	t.Helper()
	for {
		if e := wait(t, b.Backend, 1, playback.EventPaused); e.Flag == paused {
			return e
		}
	}
}

func TestLatePauseReports(t *testing.T) {
	p, b := playWithHeldReports(t)
	ctx := t.Context()
	// Let the native player execute both commands while its notifications
	// are held back. Only the delivery to the session is delayed.
	must(t, p.Toggle(ctx))
	first := b.report(t, true)
	must(t, p.Toggle(ctx))
	second := b.report(t, false)
	b.reports <- first
	if state := p.Snapshot().State; state != playback.StatePlaying {
		t.Errorf("first report rolled session back to %s", state)
	}
	must(t, p.Toggle(ctx))
	b.reports <- second
	_, err := p.Tracks(ctx) // drain the worker before inspecting the native property
	must(t, err)
	must(t, b.with(ctx, func() error {
		if b.str("pause") != "yes" {
			t.Error("third press did not pause the native player")
		}
		return nil
	}))
	if state := p.Snapshot().State; state != playback.StatePaused {
		t.Errorf("session after three presses: %s", state)
	}
}

func TestToggleDuringExternalPause(t *testing.T) {
	p, b := playWithHeldReports(t)
	ctx := t.Context()
	_, err := p.Tracks(ctx) // finish initial settings
	must(t, err)
	for _, external := range []bool{true, false} {
		if !external {
			must(t, p.Pause(ctx))
			b.reports <- b.report(t, true)
		}
		must(t, b.SetPaused(ctx, external))
		e := b.report(t, external)
		// Deliver the external change first, then hold the property read
		// behind the native gate until the session accepts the key press.
		must(t, b.with(ctx, func() error {
			b.reports <- e
			return p.Toggle(ctx)
		}))
		_, err = p.Tracks(ctx)
		must(t, err)
		paused, err := b.Paused(ctx)
		must(t, err)
		if got := p.Snapshot().State; paused == external || (got == playback.StatePaused) != paused {
			t.Fatalf("toggle after native pause=%t: native paused %t, session %s", external, paused, got)
		}
		// Let the observer see the toggle before the next write can coalesce it.
		b.reports <- b.report(t, paused)
	}
}

func TestMatchingReportDuringPauseRead(t *testing.T) {
	p, b := playWithHeldReports(t)
	ctx := t.Context()
	_, err := p.Tracks(ctx) // finish initial settings
	must(t, err)
	// Keep the native reports in order. The resume matches the session
	// snapshot, but playback has already paused again at the engine.
	var reports []playback.Event
	for _, paused := range []bool{true, false, true} {
		must(t, b.SetPaused(ctx, paused))
		reports = append(reports, b.report(t, paused))
	}
	must(t, b.with(ctx, func() error {
		b.reports <- reports[0]
		b.reports <- reports[1]
		return nil
	}))
	_, err = p.Tracks(ctx)
	must(t, err)
	if got := p.Snapshot().State; got != playback.StatePaused {
		t.Errorf("matching report discarded the native pause: %s", got)
	}
	b.reports <- reports[2]
}
