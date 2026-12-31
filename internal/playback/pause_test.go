package playback

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"utsuri/internal/domain"
)

type delayedPause struct {
	*Mock
	events chan Event
}

func (m *delayedPause) Events() <-chan Event { return m.events }

func TestDelayedPauseReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &delayedPause{NewMock(), make(chan Event)}
		p := New(m, Options{})
		defer p.Close()
		ctx := t.Context()
		check(t, p.Load(ctx, items(), 0))
		forward := func() {
			m.events <- <-m.Mock.Events()
			synctest.Wait()
		}
		forward() // loaded
		forward() // initial settings
		updates, off := p.Subscribe()
		defer off()
		check(t, p.Toggle(ctx))
		check(t, p.Toggle(ctx))
		forward() // first pause arrives after the resume
		if got := p.Snapshot().State; got != StatePlaying {
			t.Errorf("late pause interrupted playback: %s", got)
		}
		check(t, p.Toggle(ctx))
		forward()
		forward()
		if got := p.Snapshot().State; got != StatePaused || !m.State().Paused {
			t.Errorf("three presses: session %s, backend paused %t", got, m.State().Paused)
		}
		var states []State
		for len(updates) > 0 {
			if u := <-updates; u.Kind == UpdateState {
				states = append(states, u.Snapshot.State)
			}
		}
		if !slices.Equal(states, []State{StatePaused, StatePlaying, StatePaused}) {
			t.Errorf("unexpected pause transitions: %v", states)
		}
	})
}

// Keep a conflicting read in flight while a newer command or file wins.
type heldPauseRead struct {
	*Mock
	release chan struct{}
}

func (m *heldPauseRead) Paused(ctx context.Context) (bool, error) {
	v, err := m.Mock.Paused(ctx)
	select {
	case <-m.release:
	case <-ctx.Done():
	}
	return v, err
}

func TestPauseReadSuperseded(t *testing.T) {
	for _, action := range []string{"play", "toggle", "toggle twice", "undo", "undo after resume", "undo after next", "next", "external", "resume", "late play"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &heldPauseRead{NewMock(), make(chan struct{})}
				p := New(m, Options{})
				defer p.Close()
				ctx := t.Context()
				check(t, p.Load(ctx, items(), 0))
				synctest.Wait()
				emit(t, m.Mock, Event{Generation: 1, Kind: EventPaused, Flag: true})
				switch action {
				case "play":
					check(t, p.Play(ctx))
				case "toggle", "toggle twice":
					check(t, p.Toggle(ctx))
					if action == "toggle twice" {
						check(t, p.Toggle(ctx))
					}
				case "undo", "undo after resume", "undo after next":
					item, undo, err := p.ToggleWithUndo(ctx)
					check(t, err)
					if action == "undo after next" {
						check(t, p.Next(ctx))
						code(t, undo(ctx), domain.CodeInvalidState)
						code(t, item.Toggle(ctx), domain.CodeInvalidState)
						break
					}
					if action == "undo after resume" {
						// The engine changes again before the toggle gets to read it.
						emit(t, m.Mock, Event{Generation: 1, Kind: EventPaused, Flag: false})
					}
					check(t, undo(ctx))
				case "next":
					check(t, p.Next(ctx))
				case "resume":
					emit(t, m.Mock, Event{Generation: 1, Kind: EventPaused, Flag: false})
				case "late play":
					// Deliver an old report without changing the engine itself.
					check(t, m.send(ctx, Event{Generation: 1, Kind: EventPaused, Flag: false}))
					synctest.Wait()
				}
				close(m.release)
				synctest.Wait()
				wantPaused := action == "external" || action == "late play" || action == "toggle twice" || action == "undo"
				if got := p.Snapshot(); (got.State == StatePaused) != wantPaused || m.State().Paused != wantPaused {
					t.Fatalf("session %s, backend paused %t", got.State, m.State().Paused)
				}
			})
		})
	}
}
