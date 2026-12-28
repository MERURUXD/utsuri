package desktop

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

const (
	knobW, knobH  = 20, 16
	sliderThick   = 6
	sliderPart    = 1.4
	sliderStretch = 7 // how far a pull past an end stretches the track
)

// slider follows value between lo and hi. Its thumb turns into a lens while it
// is held, and the track gives a little at its ends.
func slider(value *ui.Signal[float64], lo, hi float64, options ...ui.SliderOptions) ui.Element {
	return paintSlider(ui.SliderBase(value, lo, hi, options...), value, func() (float64, float64) { return lo, hi }, accent, border)
}

func paintSlider(e ui.Element, value *ui.Signal[float64], span func() (lo, hi float64), front, back s.Color) ui.Element {
	return drawSlider(e, value, span, func(p *ui.Painter, t ui.Rect, x float32) {
		p.Fill(t, back, t.H/2)
		p.Fill(ui.Rect{X: t.X, Y: t.Y, W: x - t.X, H: t.H}, front, t.H/2)
	})
}

// drawSlider is a slider with a track of its own, drawn with its thumb at x.
func drawSlider(e ui.Element, value *ui.Signal[float64], span func() (lo, hi float64), track func(p *ui.Painter, t ui.Rect, x float32)) ui.Element {
	c := ui.Current()
	still := func() bool { return ui.Untrack(c.Preferences).ReduceMotion }
	held, stretch := ui.NewAnimated(0, ui.Animation{Duration: 140 * time.Millisecond}), ui.NewAnimated(0, thumbSpring)
	down := false
	e.FocusRing(false).Style(s.Height(24), s.Padding(0, knobW/2))
	e.OnPress(func(on bool) {
		down = on
		held.Set(number01(on))
		if !on {
			stretch.Set(0)
		}
	})
	e.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress, ui.PointerMove:
			if w := e.LayoutBounds().W; down && !still() && w > knobW {
				stretch.Jump(rubber(min(ev.X-knobW/2, 0)+max(ev.X-w+knobW/2, 0), sliderStretch))
			}
		case ui.PointerRelease, ui.PointerCancel:
			stretch.Set(0)
		}
	})
	lens := glass.NewLens()
	return live(e, func() { value.Get(); span(); held.Get(); stretch.Get(); e.FocusVisible() }, func(p *ui.Painter, r ui.Rect) {
		lo, hi := span()
		k := float32(0)
		if hi > lo {
			k = float32(min(max((value.Peek()-lo)/(hi-lo), 0), 1))
		}
		up, pull := held.Peek(), stretch.Peek()
		far := min(max(pull, -pull)/sliderStretch, 1)
		mid := r.Y + r.H/2
		// The pulled end goes along, the other a little, and the track gets
		// thinner in return.
		t := ui.Rect{X: r.X + 0.16*pull, Y: mid - sliderThick/2 + 0.6*far, W: r.W + 0.84*pull, H: sliderThick - 1.2*far}
		if pull < 0 {
			t.X, t.W = r.X+pull, r.W-0.84*pull
		}
		x := t.X + knobW/2 + max(t.W-knobW, 0)*k
		track(p, t, x)
		opaque := glass.Opaque(p)
		grow, solid := 1+0.35*up, 1-up
		if opaque {
			grow, solid = 1+0.12*up, 1
		}
		w, h := knobW*grow+3*far, knobH*grow-1.4*far
		knob := ui.Rect{X: x - w/2, Y: mid - h/2, W: w, H: h}
		if !opaque {
			lens.Bend(p, knob, up, sliderPart)
		}
		if solid > 0.005 {
			p.Shadow(knob, h/2, 0, 0.5, 1, 0, s.RGBA(0, 0, 0, 0.10*solid))
			p.Shadow(knob, h/2, 0, 1.5, 7, 0, s.RGBA(0, 0, 0, 0.16*solid))
			p.Fill(knob, white.Alpha(solid), h/2)
		}
		if e.FocusVisible() {
			p.FocusRing(knob, h/2)
		}
	})
}
