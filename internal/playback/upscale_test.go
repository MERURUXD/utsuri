package playback

import (
	"testing"
	"testing/synctest"
	"time"

	"utsuri/internal/domain"
)

func TestUpscaleSelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := t.Context()
		plain := New(NewMock(), Options{})
		defer plain.Close()
		code(t, plain.SetUpscale(c, UpscaleLight), domain.CodeUnsupported)
		check(t, plain.SetUpscale(c, UpscaleOff))

		m := NewMock()
		m.Shaders = true
		p := New(m, Options{})
		defer p.Close()
		code(t, p.SetUpscale(c, "best"), domain.CodeInvalidArgument)
		check(t, p.SetUpscale(c, UpscaleRestore))
		if m.State().Upscale != "" {
			t.Fatal("applied without an item")
		}
		check(t, p.Load(c, items(), 0))
		synctest.Wait()
		check(t, p.Next(c))
		synctest.Wait()
		if s := p.Snapshot(); m.State().Upscale != UpscaleRestore || s.Upscale != UpscaleRestore || s.UpscaleActive != UpscaleRestore {
			t.Fatal(m.State(), s)
		}
		check(t, p.SetUpscale(c, UpscaleOff))
		synctest.Wait()
		if m.State().Upscale != UpscaleOff {
			t.Fatal(m.State())
		}
	})
}

func TestUpscaleStepsDown(t *testing.T) {
	const fps = 24
	for name, tc := range map[string]struct {
		perSecond int64
		speed     float64
		act       func(*testing.T, *Player, int)
		want      Upscale
	}{
		"smooth":      {2, 1, nil, UpscaleRestore},
		"overloaded":  {12, 1, nil, UpscaleOff},
		"fast":        {40, 4, nil, UpscaleRestore},
		"seeking":     {12, 1, func(t *testing.T, p *Player, i int) { check(t, p.SeekTo(t.Context(), time.Second, SeekExact)) }, UpscaleRestore},
		"paused":      {12, 1, func(t *testing.T, p *Player, i int) { check(t, p.Pause(t.Context())) }, UpscaleRestore},
		"one bad run": {0, 1, nil, UpscaleRestore},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := t.Context()
				m := NewMock()
				m.Shaders = true
				p := New(m, Options{})
				defer p.Close()
				check(t, p.SetSpeed(c, tc.speed))
				check(t, p.SetUpscale(c, UpscaleRestore))
				check(t, p.Load(c, items(), 0))
				var drops int64
				for i := range 20 {
					drops += tc.perSecond
					if name == "one bad run" && i%4 < 2 {
						drops += 20
					}
					m.SetMetrics(Stats{FPS: fps, DroppedFrames: drops})
					if tc.act != nil {
						tc.act(t, p, i)
					}
					time.Sleep(time.Second)
					synctest.Wait()
				}
				s := p.Snapshot()
				if s.Upscale != UpscaleRestore || s.UpscaleActive != tc.want || m.State().Upscale != tc.want {
					t.Fatal(s, m.State())
				}
				if tc.want == UpscaleOff {
					check(t, p.Next(c))
					synctest.Wait()
					if p.Snapshot().UpscaleActive != UpscaleOff {
						t.Fatal("a proven overload was forgotten")
					}
					check(t, p.SetUpscale(c, UpscaleLight))
					synctest.Wait()
					if m.State().Upscale != UpscaleLight {
						t.Fatal("a new choice was ignored")
					}
				}
			})
		})
	}
}
