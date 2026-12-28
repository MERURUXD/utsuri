//go:build mpv && darwin

package mpv

import (
	"context"
	"testing"
	"time"

	"utsuri/internal/playback"
)

func waitFrames(t *testing.T, s *Surface, n int64) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); s.Frames() < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d pictures", s.Frames(), n)
		}
	}
}

func TestSurface(t *testing.T) {
	path, _ := clip(t)
	b, err := Open(Options{Video: VideoSurface, Audio: AudioNull})
	must(t, err)
	defer b.Close()
	s := b.Surface()
	woke := make(chan struct{}, 1)
	s.SetWake(func() {
		select {
		case woke <- struct{}{}:
		default:
		}
	})
	s.Resize(320, 240)
	must(t, b.Open(context.Background(), playback.OpenRequest{Generation: 1, Path: path}))
	waitFrames(t, s, 15)
	<-woke
	p, changed, ok := s.Take()
	if !ok || !changed || p.Buffer == 0 || p.Width != 320 || p.Height != 240 {
		t.Fatalf("picture %+v changed=%v ok=%v", p, changed, ok)
	}
	// A paused engine still redraws for a new size.
	must(t, b.SetPaused(context.Background(), true))
	time.Sleep(100 * time.Millisecond)
	before := s.Frames()
	s.Resize(640, 360)
	waitFrames(t, s, before+1)
	if p, _, _ = s.Take(); p.Width != 640 {
		t.Fatalf("not resized: %+v", p)
	}
	must(t, b.Close())
	if _, _, ok = s.Take(); ok {
		t.Fatal("picture after close")
	}
	s.Resize(10, 10)
}

func TestSurfaceLifecycle(t *testing.T) {
	path, _ := clip(t)
	for range 20 {
		b, err := Open(Options{Video: VideoSurface, Audio: AudioNull})
		must(t, err)
		must(t, b.Open(context.Background(), playback.OpenRequest{Generation: 1, Path: path}))
		waitFrames(t, b.Surface(), 2)
		must(t, b.Close())
	}
}
