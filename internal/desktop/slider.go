package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	knobW, knobH = 20, 16
	sliderThick  = 6
)

func paintSlider(e ui.Element, value *ui.Signal[float64], span func() (lo, hi float64), front, back s.Color) ui.Element {
	return drawSlider(e, value, span, func(p *ui.Painter, t ui.Rect, x float32) {
		p.Fill(t, back, t.H/2)
		p.Fill(ui.Rect{X: t.X, Y: t.Y, W: x - t.X, H: t.H}, front, t.H/2)
	})
}

// drawSlider is a slider with a track of its own, drawn with its thumb at x.
func drawSlider(e ui.Element, value *ui.Signal[float64], span func() (lo, hi float64), track func(p *ui.Painter, t ui.Rect, x float32)) ui.Element {
	e.FocusRing(false).Style(s.Height(24), s.Padding(0, knobW/2))
	return live(e, func() { value.Get(); span(); e.FocusVisible() }, func(p *ui.Painter, r ui.Rect) {
		lo, hi := span()
		k := float32(0)
		if hi > lo {
			k = float32(min(max((value.Peek()-lo)/(hi-lo), 0), 1))
		}
		mid := r.Y + r.H/2
		t := ui.Rect{X: r.X, Y: mid - sliderThick/2, W: r.W, H: sliderThick}
		x := r.X + knobW/2 + max(r.W-knobW, 0)*k
		track(p, t, x)
		knob := ui.Rect{X: x - knobW/2, Y: mid - knobH/2, W: knobW, H: knobH}
		p.Shadow(knob, knobH/2, 0, 1, 3, 0, s.RGBA(0, 0, 0, 0.24))
		p.Fill(knob, white, knobH/2)
		p.Border(knob, s.RGBA(0, 0, 0, 0.14), 1, knobH/2)
		if e.FocusVisible() {
			p.FocusRing(knob, knobH/2)
		}
	})
}
