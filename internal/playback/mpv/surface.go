package mpv

import (
	"sync"
	"sync/atomic"
	"unsafe"
)

// Surface is where VideoSurface engines put their pictures: on the GPU, in
// buffers the host's renderer can draw without a copy. Its methods may be
// called from any goroutine and stay valid, doing nothing, once it closed.
type Surface struct {
	mu      sync.Mutex
	wake    func()
	picture Picture
	seen    uint64
	size    [2]int
	closed  bool
	kick    chan struct{} // something to draw, or a new size
	stop    chan struct{}
	done    chan struct{}
	frames  atomic.Int64
}

// Picture is a rendered frame. Buffer is a CVPixelBufferRef in BGRA on macOS.
// It stays unchanged until several later pictures were taken.
type Picture struct {
	Buffer        uintptr
	Width, Height int
	Serial        uint64
}

func newSurface() *Surface {
	return &Surface{
		size: [2]int{1280, 720},
		kick: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
}

// SetWake sets what runs, on a goroutine of the engine, when a new picture is
// ready. It must return promptly.
func (s *Surface) SetWake(f func()) {
	s.mu.Lock()
	s.wake = f
	ready := s.picture.Buffer != 0
	s.mu.Unlock()
	if ready && f != nil {
		f()
	}
}

// Resize sets the size, in pixels, of the pictures to come. Letterboxing is
// the engine's, so that subtitles can use the bars.
func (s *Surface) Resize(w, h int) {
	w, h = min(max(w, 16), 8192), min(max(h, 16), 8192)
	s.mu.Lock()
	same := s.size == [2]int{w, h}
	s.size = [2]int{w, h}
	s.mu.Unlock()
	if !same {
		s.notify()
	}
}

// Take hands the latest picture to use, with whether it is another than Take
// last gave, and reports whether there was one. The engine may free the buffer
// as soon as use returns, so use must retain what it keeps. It must return
// promptly and not call the surface.
func (s *Surface) Take(use func(p Picture, changed bool)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.picture.Buffer == 0 {
		return false
	}
	changed := s.picture.Serial != s.seen
	s.seen = s.picture.Serial
	use(s.picture, changed)
	return true
}

// Frames counts the pictures rendered so far.
func (s *Surface) Frames() int64 { return s.frames.Load() }

func (s *Surface) notify() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Surface) publish(p Picture) {
	s.mu.Lock()
	p.Serial = s.picture.Serial + 1
	s.picture = p
	wake := s.wake
	s.mu.Unlock()
	s.frames.Add(1)
	if wake != nil {
		wake()
	}
}

// withdraw takes back the latest picture, so that its buffer can be freed.
func (s *Surface) withdraw() {
	s.mu.Lock()
	s.picture.Buffer = 0
	s.mu.Unlock()
}

func (s *Surface) wanted() (w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.size[0], s.size[1]
}

func (s *Surface) retire() {
	s.mu.Lock()
	s.closed, s.wake, s.picture = true, nil, Picture{}
	s.mu.Unlock()
}

type renderParam struct {
	Kind int32
	_    int32
	Data unsafe.Pointer
}

const (
	paramAPIType = 1
	paramGLInit  = 2
	paramGLFBO   = 3
	paramFlipY   = 4
	paramBlock   = 12
	updateFrame  = 1
)
