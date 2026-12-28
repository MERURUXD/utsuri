package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/playback/mpv"
)

// screen shows an engine's pictures through a video element. Only pictures
// pass here: transport stays with the player session, which outranks what the
// element asks for as it comes and goes.
type screen struct {
	*mpv.Surface
	width, height int
	pictures      map[uintptr]ui.VideoPicture // the few buffers the engine reuses
}

func newScreen(s *mpv.Surface) *screen {
	return &screen{Surface: s, pictures: map[uintptr]ui.VideoPicture{}}
}

func (s *screen) Resize(w, h int) {
	clear(s.pictures) // the engine makes buffers of the new size
	s.Surface.Resize(w, h)
}

func (s *screen) Frame(time.Time) (ui.VideoPicture, bool, bool) {
	p, changed, ok := s.Take()
	if !ok || p.Buffer == 0 {
		return ui.VideoPicture{}, false, false
	}
	s.width, s.height = p.Width, p.Height
	v, known := s.pictures[p.Buffer]
	if !known {
		if len(s.pictures) > 8 {
			clear(s.pictures)
		}
		v = wrap(p.Buffer)
		s.pictures[p.Buffer] = v
	}
	return v, changed, true
}

func (s *screen) State() (ui.VideoState, error) {
	if s.Frames() == 0 {
		return ui.VideoLoading, nil
	}
	return ui.VideoReady, nil
}

func (s *screen) Size() (int, int)        { return s.width, s.height }
func (s *screen) Interval() time.Duration { return 0 } // the engine wakes the window itself
func (s *screen) Duration() time.Duration { return 0 }
func (s *screen) Position() time.Duration { return 0 }
func (s *screen) Play()                   {}
func (s *screen) Pause()                  {}
func (s *screen) Seek(time.Duration)      {}
func (s *screen) SetLoop(bool)            {}
func (s *screen) SetRate(float64)         {}
func (s *screen) SetVolume(float64)       {}
func (s *screen) SetMuted(bool)           {}

func (s *screen) Close() error {
	s.SetWake(nil)
	return nil
}
