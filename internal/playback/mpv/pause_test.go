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

func TestLatePauseReports(t *testing.T) {
	file, _ := clip(t)
	b := newEngine(t)
	a := &heldPauseReports{b, make(chan playback.Event)}
	p := playback.New(a, playback.Options{})
	defer p.Close()
	ctx := t.Context()
	must(t, p.Load(ctx, []playback.Item{{Path: file}}, 0))
	a.reports <- wait(t, b, 1, playback.EventLoaded)
	// Let the native player execute both commands while its notifications
	// are held back. Only the delivery to the session is delayed.
	report := func(paused bool) playback.Event {
		t.Helper()
		for {
			if e := wait(t, b, 1, playback.EventPaused); e.Flag == paused {
				return e
			}
		}
	}
	must(t, p.Toggle(ctx))
	first := report(true)
	must(t, p.Toggle(ctx))
	second := report(false)
	a.reports <- first
	if state := p.Snapshot().State; state != playback.StatePlaying {
		t.Errorf("first report rolled session back to %s", state)
	}
	must(t, p.Toggle(ctx))
	a.reports <- second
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
