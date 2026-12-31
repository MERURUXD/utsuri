package playback

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"utsuri/internal/domain"
)

// Mock is a scriptable engine. Configure fields before use. HoldOpen and
// HoldSeek leave completion to Emit. Delay applies to each engine operation.
type Mock struct {
	HoldOpen, HoldSeek bool
	Shaders            bool
	Delay, Duration    time.Duration
	OpenError          error
	Streams            []Track
	Sections           []Chapter
	Metrics            Stats

	once, closeOnce sync.Once
	mu              sync.Mutex
	events          chan Event
	done            chan struct{}
	state           MockState
}

type MockState struct {
	Opens                 []OpenRequest
	Seeks                 []time.Duration
	Stops                 int
	Paused, Muted, Closed bool
	Speed, Volume         float64
	SubtitleDelay         time.Duration
	Upscale               Upscale
}

func NewMock() *Mock { return &Mock{Duration: time.Minute} }
func (m *Mock) setup() {
	m.once.Do(func() {
		m.events = make(chan Event, 64)
		m.done = make(chan struct{})
		m.state.Volume = 100
		m.state.Speed = 1
		m.Streams = slices.Clone(m.Streams)
	})
}

func (m *Mock) State() MockState {
	m.setup()
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.state
	v.Opens = slices.Clone(v.Opens)
	v.Seeks = slices.Clone(v.Seeks)
	return v
}

func (m *Mock) Events() <-chan Event { m.setup(); return m.events }
func (m *Mock) Capabilities() Capabilities {
	return Capabilities{Engine: "mock", ExternalSubtitles: true, Shaders: m.Shaders}
}

func (m *Mock) Close() error {
	m.setup()
	// Unblock senders before waiting for the state lock.
	m.closeOnce.Do(func() { close(m.done) })
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.state.Closed {
		m.state.Closed = true
		close(m.events)
	}
	return nil
}

func (m *Mock) do(ctx context.Context, f func() error) error {
	m.setup()
	if m.Delay > 0 {
		select {
		case <-time.After(m.Delay):
		case <-ctx.Done():
		case <-m.done:
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil {
		return domain.E(domain.CodeCanceled, "mock", ctx.Err())
	}
	select {
	case <-m.done:
		return domain.E(domain.CodeClosed, "mock", nil)
	default:
		return f()
	}
}

func (m *Mock) send(ctx context.Context, e Event) error {
	select {
	case m.events <- e:
		return nil
	case <-ctx.Done():
		return domain.E(domain.CodeCanceled, "mock", ctx.Err())
	case <-m.done:
		return domain.E(domain.CodeClosed, "mock", nil)
	}
}

func (m *Mock) Emit(ctx context.Context, e Event) error {
	m.setup()
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil {
		return domain.E(domain.CodeCanceled, "mock", ctx.Err())
	}
	if m.state.Closed {
		return domain.E(domain.CodeClosed, "mock", nil)
	}
	if err := m.send(ctx, e); err != nil {
		return err
	}
	// An injected pause models a change made at the engine itself.
	if e.Kind == EventPaused && e.Generation == m.gen() {
		m.state.Paused = e.Flag
	}
	return nil
}

func (m *Mock) gen() Generation {
	if len(m.state.Opens) == 0 {
		return 0
	}
	return m.state.Opens[len(m.state.Opens)-1].Generation
}

func (m *Mock) Open(ctx context.Context, r OpenRequest) error {
	return m.do(ctx, func() error {
		m.state.Opens = append(m.state.Opens, r)
		m.state.Paused = r.Paused
		if m.OpenError != nil {
			return m.send(ctx, Event{Generation: r.Generation, Kind: EventEnded, Outcome: OutcomeError, Err: m.OpenError})
		}
		if m.HoldOpen {
			return nil
		}
		return m.send(ctx, Event{Generation: r.Generation, Kind: EventLoaded, Duration: m.Duration})
	})
}

func (m *Mock) Stop(ctx context.Context) error {
	return m.do(ctx, func() error {
		m.state.Stops++
		return m.send(ctx, Event{Generation: m.gen(), Kind: EventEnded, Outcome: OutcomeStopped})
	})
}

func (m *Mock) Seek(ctx context.Context, v time.Duration, _ SeekMode) error {
	return m.do(ctx, func() error {
		m.state.Seeks = append(m.state.Seeks, v)
		if m.HoldSeek {
			return nil
		}
		return m.send(ctx, Event{Kind: EventSeeked, Generation: m.gen(), Position: v})
	})
}

func (m *Mock) Paused(ctx context.Context) (v bool, err error) {
	err = m.do(ctx, func() error { v = m.state.Paused; return nil })
	return
}

func (m *Mock) SetPaused(ctx context.Context, v bool) error {
	return m.do(ctx, func() error {
		m.state.Paused = v
		return m.send(ctx, Event{Generation: m.gen(), Kind: EventPaused, Flag: v})
	})
}

func (m *Mock) SetVolume(ctx context.Context, v float64) error {
	return m.do(ctx, func() error { m.state.Volume = v; return nil })
}

func (m *Mock) SetMuted(ctx context.Context, v bool) error {
	return m.do(ctx, func() error { m.state.Muted = v; return nil })
}

func (m *Mock) SetSpeed(ctx context.Context, v float64) error {
	return m.do(ctx, func() error { m.state.Speed = v; return nil })
}

func (m *Mock) SetSubtitleDelay(ctx context.Context, v time.Duration) error {
	return m.do(ctx, func() error { m.state.SubtitleDelay = v; return nil })
}

func (m *Mock) SetUpscale(ctx context.Context, v Upscale) error {
	return m.do(ctx, func() error { m.state.Upscale = v; return nil })
}

// SetMetrics changes what Stats reports while the engine runs.
func (m *Mock) SetMetrics(v Stats) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Metrics = v
}

func (m *Mock) Chapters(ctx context.Context) (v []Chapter, err error) {
	err = m.do(ctx, func() error { v = slices.Clone(m.Sections); return nil })
	return
}

func (m *Mock) Tracks(ctx context.Context) (v []Track, err error) {
	err = m.do(ctx, func() error { v = slices.Clone(m.Streams); return nil })
	return
}

func (m *Mock) Stats(ctx context.Context) (v Stats, err error) {
	err = m.do(ctx, func() error { v = m.Metrics; return nil })
	return
}

func (m *Mock) SelectTrack(ctx context.Context, k TrackKind, id TrackID) error {
	return m.do(ctx, func() error {
		if id != "" && !slices.ContainsFunc(m.Streams, func(t Track) bool { return t.Kind == k && t.ID == id }) {
			return badArg()
		}
		for i, t := range m.Streams {
			if t.Kind == k {
				m.Streams[i].Selected = id != "" && t.ID == id
			}
		}
		return m.send(ctx, Event{Kind: EventTracksChanged, Generation: m.gen()})
	})
}

func (m *Mock) AddSubtitle(ctx context.Context, path, title, lang string, selected bool) error {
	return m.do(ctx, func() error {
		if path == "" {
			return badArg()
		}
		if selected {
			for i, t := range m.Streams {
				if t.Kind == TrackSubtitle {
					m.Streams[i].Selected = false
				}
			}
		}
		m.Streams = append(m.Streams, Track{
			Kind:     TrackSubtitle,
			ID:       TrackID(fmt.Sprint("external-", len(m.Streams))),
			Title:    title,
			Language: lang,
			External: true,
			Selected: selected,
		})
		return m.send(ctx, Event{Kind: EventTracksChanged, Generation: m.gen()})
	})
}
