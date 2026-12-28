package desktop

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

const (
	toggleW, toggleH = 44, 26
	toggleInset      = 3
	toggleLens       = 34 // height of the lifted thumb: 4 DIPs past the track at each side
	togglePart       = 1.8
)

var toggleOff = s.LightDark(s.Hex("#C3CEE3"), s.Hex("#4A4A4A"))

// toggle switches on by a click, or by a drag of its thumb.
func toggle(on *ui.Signal[bool], label string) ui.Element {
	c := ui.Current()
	still := func() bool { return ui.Untrack(c.Preferences).ReduceMotion }
	b := ui.ButtonBase().Role(ui.RoleSwitch).Label(label).Checked(on.Get)
	b.Style(s.Width(toggleW), s.Height(toggleH), s.Radius(toggleH/2), s.NoShrink(true))
	knob := ui.NewAnimated(number01(on.Peek()), ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.35}})
	lift := ui.NewAnimated(0, ui.Animation{Spring: ui.SpringOptions{Duration: 170 * time.Millisecond}})
	held := ui.NewSignal(false)
	set := func(v bool) {
		if v != on.Peek() {
			on.Set(v)
			b.SetChanged()
		}
		knob.Set(number01(on.Peek()))
	}
	var dragging, moved, start bool
	var from, at float32
	var dropped *bool // where a drag ended: the click that comes after it does not switch once more
	b.OnPress(held.Set).OnClick(func() {
		if v := dropped; v != nil {
			dropped = nil
			set(*v)
			return
		}
		set(!on.Peek())
	})
	b.OnPointer(func(e ui.PointerEvent) {
		switch e.Kind {
		case ui.PointerPress:
			dropped = nil
			if e.Button == 0 {
				dragging, moved, start, from = true, false, on.Peek(), e.X
			}
		case ui.PointerMove:
			if !dragging {
				return
			}
			if moved = moved || max(e.X-from, from-e.X) >= 3; moved {
				at = min(max(number01(start)+(e.X-from)/(toggleW-toggleH), 0), 1)
				knob.Jump(at)
			}
		case ui.PointerRelease, ui.PointerCancel:
			was := dragging && moved
			dragging, moved = false, false
			if !was {
				return
			}
			to := at >= 0.5
			switch {
			case e.Kind == ui.PointerCancel:
				set(on.Peek())
			case e.X >= 0 && e.X < toggleW && e.Y >= 0 && e.Y < toggleH:
				dropped = &to
			default:
				set(to)
			}
		}
	})
	ui.Watch(on.Get, func(v, _ bool) {
		if !dragging {
			knob.Set(number01(v))
		}
	})
	ui.Watch(func() bool {
		away := math.Abs(float64(knob.Get() - knob.Target()))
		return held.Get() || !still() && !knob.Settled() && (away > 0.05 || math.Abs(float64(knob.Velocity())) > 1.5)
	}, func(up, _ bool) { lift.Set(number01(up)) })
	lens := glass.NewLens()
	return live(b, func() { on.Get(); knob.Get(); lift.Get() }, func(p *ui.Painter, r ui.Rect) {
		t, pos := p.Theme(), knob.Peek()
		k, up := min(max(pos, 0), 1), min(max(lift.Peek(), 0), 1)
		p.Fill(r, t.Resolve(toggleOff).Mix(t.Resolve(accent), k), r.H/2)
		if p.Preferences().HighContrast {
			p.Border(r, muted, 1, r.H/2)
		}
		// The spring may overshoot, but the thumb stays in the track.
		const d, travel = toggleH - 2*toggleInset, toggleW - toggleH
		over := float32(toggleInset-1) / travel
		x := r.X + r.H/2 + min(max(pos, -over), 1+over)*travel
		half := float32(math.Sin(math.Pi * float64(k))) // longer on its way
		w, h := d+8*half, d-2*half
		opaque := glass.Opaque(p)
		if opaque {
			w, h = w+3*up, h+up
		} else {
			w += (toggleLens - w + 8*half) * up
			h += (toggleLens - h - 2*half) * up
		}
		thumb := ui.Rect{X: x - w/2, Y: r.Y + r.H/2 - h/2, W: w, H: h}
		solid := float32(1)
		if !opaque {
			solid = 1 - up
			lens.Bend(p, thumb, up, togglePart)
		}
		if solid > 0.005 {
			p.Shadow(thumb, h/2, 0, 1, 3, 0, s.RGBA(0, 0, 0, 0.25*solid))
			p.Fill(thumb, white.Mix(t.Resolve(onAccent), k).Alpha(solid), h/2)
		}
	})
}
