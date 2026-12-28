//go:build mpv && darwin

package mpv

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ebitengine/purego"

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
	var p Picture
	var changed bool
	take := func() bool { return s.Take(func(v Picture, c bool) { p, changed = v, c }) }
	ok := take()
	if !ok || !changed || p.Buffer == 0 || p.Width != 320 || p.Height != 240 {
		t.Fatalf("picture %+v changed=%v ok=%v", p, changed, ok)
	}
	// A paused engine still redraws for a new size.
	must(t, b.SetPaused(context.Background(), true))
	time.Sleep(100 * time.Millisecond)
	before := s.Frames()
	s.Resize(640, 360)
	waitFrames(t, s, before+1)
	if !take() || p.Width != 640 {
		t.Fatalf("not resized: %+v", p)
	}
	must(t, b.Close())
	if take() {
		t.Fatal("picture after close")
	}
	s.Resize(10, 10)
}

// A new size frees the buffers while the host may be taking a picture.
func TestSurfaceResizeWhileTaking(t *testing.T) {
	path, _ := clip(t)
	b, err := Open(Options{Video: VideoSurface, Audio: AudioNull})
	must(t, err)
	defer b.Close()
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW)
	must(t, err)
	var retain func(uintptr) uintptr
	var release func(uintptr)
	purego.RegisterLibFunc(&retain, cf, "CFRetain")
	purego.RegisterLibFunc(&release, cf, "CFRelease")
	s := b.Surface()
	must(t, b.Open(t.Context(), playback.OpenRequest{Generation: 1, Path: path}))
	waitFrames(t, s, 2)
	n := 0
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); n++ {
		if n%2000 == 0 {
			s.Resize(320+n/2000%7*16, 240)
		}
		s.Take(func(p Picture, _ bool) { release(retain(p.Buffer)) })
	}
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

// The surface draws with its own context, so the shaders have to build there
// too, and go away with the engine.
func TestSurfaceUpscales(t *testing.T) {
	path, _ := clip(t)
	var mu sync.Mutex
	var logs []string
	b, err := Open(Options{Video: VideoSurface, Audio: AudioNull, LogFunc: func(text string) {
		mu.Lock()
		defer mu.Unlock()
		logs = append(logs, text)
	}})
	must(t, err)
	defer b.Close()
	if !b.Capabilities().Shaders {
		t.Error("players refuse to upscale without this")
	}
	s := b.Surface()
	s.Resize(1920, 1440)
	must(t, b.Open(t.Context(), playback.OpenRequest{Generation: 1, Path: path}))
	for _, v := range []playback.Upscale{playback.UpscaleLight, playback.UpscaleStandard, playback.UpscaleRestore, playback.UpscaleOff} {
		must(t, b.SetUpscale(t.Context(), v))
		waitFrames(t, s, s.Frames()+3)
	}
	dir := b.shaders
	must(t, b.Close())
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("shader files left behind", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, l := range logs {
		if strings.Contains(l, "shader") || strings.Contains(l, "libplacebo") {
			t.Error(l)
		}
	}
}
