package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

// live draws an element, and again whenever what read reads changes: drawing
// itself follows nothing.
func live(e ui.Element, read func(), draw func(*ui.Painter, ui.Rect)) ui.Element {
	e.Draw(draw)
	ui.Effect(func() {
		read()
		e.Repaint()
	})
	return e
}

func progress(value func() float64, h float32, back s.Color) ui.Element {
	return live(fraction(h), func() { value() }, func(p *ui.Painter, r ui.Rect) { fillTo(p, r, value(), h, back, accent) })
}

// done is progress that stays as it is, over a picture or a plain color.
func done(value float64, h float32, pictured bool) ui.Element {
	return fraction(h).Draw(func(p *ui.Painter, r ui.Rect) {
		front, back := accent, washDown
		if pictured {
			front, _ = onArt.Lookup(p.Theme())
			back = track
		}
		fillTo(p, r, value, h, back, front)
	})
}

func fraction(h float32) ui.Element {
	return ui.Box().AccessHidden(true).Style(s.Height(h), s.NoShrink(true))
}

func fillTo(p *ui.Painter, r ui.Rect, value float64, h float32, back, front s.Color) {
	p.Fill(r, back, h/2)
	if v := float32(min(max(value, 0), 1)); v > 0 {
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(h, r.W*v), H: r.H}, front, h/2)
	}
}

// ring is the mark of a chosen option: a ring, thick when chosen.
func ring(on func() bool) ui.Element {
	return live(ui.Box().AccessHidden(true).Style(s.Size(s.Px(16)), s.NoShrink(true)), func() { on() }, func(p *ui.Painter, r ui.Rect) {
		if on() {
			p.Border(r, accent, 5, 8)
		} else {
			p.Border(r, muted, 1.5, 8)
		}
	})
}

// floating is a popover on glass.
func floating(anchor ui.Element, open *ui.Signal[bool], place ui.Placement, width float32, fn func()) {
	if place.Offset == 0 {
		place.Offset = 8
	}
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		onGlass(panel, glass.Panel).Style(
			s.Width(width), s.Padding(8), s.Gap(2), s.Radius(14), s.TextColor(ink), s.FontSize(13), s.Overflow(s.Scroll),
			ui.Animate(&ui.Transition{Opacity: true, Pose: true, Flip: true, Animation: ui.Animation{Duration: menuTime, Ease: arrive}, ExitDuration: exitTime, ExitEase: ui.EaseIn}),
			// MyGo puts the origin at the button it belongs to.
			s.Enter(s.Opacity(0), s.Scale(0.96)), s.Exit(s.Opacity(0), s.Scale(0.98)),
		)
		panel.Children(fn)
	}, place)
}

func option(label string, on func() bool, do func(), more func()) ui.Element {
	return ui.ButtonBase().Role(ui.RoleRadio).Checked(on).OnClick(do).Style(
		s.MinHeight(36), s.Padding(4, 10), s.Gap(10), s.Radius(10), s.Justify(s.Start), s.NoShrink(true), s.Width(s.Fill), fadeColors,
		s.Hover(s.Background(wash)), s.Checked(s.Background(picked), s.TextColor(ink)),
	).Children(func() {
		ring(on)
		ui.Text(label).Style(s.FontWeight(s.Medium), cut, s.Grow(1), s.TextAlign(s.Start), s.TextColor(ink))
		if more != nil {
			more()
		}
	})
}

func heading(text string) {
	ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(muted), s.Padding(8, 10, 4, 10))
}

// look dresses a text field.
func look(in ui.Element) ui.Element {
	return in.Style(
		s.Height(barHeight), s.Padding(0, 14), s.Radius(barHeight/2), s.FontSize(14), s.TextColor(ink),
		s.Background(field), s.BorderWidth(1), s.BorderColor(fieldEdg), s.PlaceholderColor(muted),
	)
}

// underlay lies under a row of a list whose mark slides to what is chosen. It
// answers the pointer, but not on the chosen row, and it is gone as soon as
// the row is chosen: the mark must not arrive where a fill already waits.
func underlay(over, on func() bool, radius float32) ui.Element {
	k := ui.NewAnimated(0, ui.Animation{Duration: hoverTime})
	ui.Watch(func() [2]bool { return [2]bool{over(), on()} }, func(v, _ [2]bool) {
		if v[1] {
			k.Jump(0)
		} else {
			k.Set(number01(v[0]))
		}
	})
	return live(ui.Box().PassThrough(true).AccessHidden(true).Style(cover), func() { k.Get() }, func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, p.Theme().Resolve(wash).Alpha(k.Peek()), radius)
	})
}
