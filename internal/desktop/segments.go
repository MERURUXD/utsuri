package desktop

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/controls"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/glass"
)

const (
	segInset   = 4  // between the thumb and the edge, so that their corners stay concentric
	segGap     = 2  // between segments
	segPad     = 14 // beside a label
	segCount   = 6  // between a label and its number
	segLiftX   = 13 // how far a lifted thumb grows past the resting one at each side
	segLiftY   = 9
	segStretch = 6      // how far a drag takes the thumb past the last segment
	segDrag    = 4      // from here a press is a drag
	segLand    = 24     // this close to its place the lens starts to land
	segFlow    = 1.2e-4 // width gained per DIP per second
	segPart    = 2.4    // separation of the colors at the ends of the lens
)

var (
	thumbSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 400 * time.Millisecond, Bounce: 0.15}}
	dragSpring  = ui.Animation{Spring: ui.SpringOptions{Duration: 120 * time.Millisecond}}
	liftSpring  = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond}}
	flowSpring  = ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.40}}
	dimSpring   = ui.Animation{Spring: ui.SpringOptions{Duration: 480 * time.Millisecond}}
)

var (
	segTrack = wash
	segHover = s.RGB(128, 128, 128)
	segInk   = soft.Mix(muted, 0.55)
	segName  = s.Of(s.FontSize(14), s.FontWeight(s.Medium))
	segNum   = s.Of(s.FontSize(12), s.FontWeight(s.Medium))
)

// segment is one choice of a few. count, when given, tells how much is behind
// it, and says nothing at "".
type segment struct {
	name  string
	count func() string
}

type span struct{ x, w float32 }

// The plugin's ui.Segmented fallback only handles clicks. Keep the
// draggable bar when the system controls module is absent.
func wallSegments(chosen *ui.Signal[int], label string, covered func() bool, items ...segment) {
	if !systemControlsAvailable() {
		segments(chosen, label, false, items...)
		return
	}
	systemWallSegments(chosen, label, covered, items...)
}

// AppKit takes the labels once. Keep selection outside the view and
// replace it only when the counts or occlusion actually change.
func systemWallSegments(chosen *ui.Signal[int], label string, covered func() bool, items ...segment) {
	row := ui.Row().Style(yieldToOverlay(), s.Height(medium36.height()), s.NoShrink(true), s.Align(s.Center))
	var refocus bool
	labels := func() []string {
		refocus = ui.Untrack(row.FocusWithin)
		if covered != nil && covered() {
			return nil
		}
		names := make([]string, len(items))
		for i, item := range items {
			names[i] = item.name
			if item.count != nil {
				names[i] += spaceBefore(item.count())
			}
		}
		return names
	}
	row.Children(func() {
		ui.DynamicOnFunc(labels, func(names []string) {
			if names == nil {
				segments(chosen, label, refocus, items...)
				return
			}
			bar := controls.Segmented(chosen, names...).Label(label).Style(s.NoShrink(true)).
				OnKey(rangeKeys(chosen, 0, len(names)-1, 1, ui.KeyDown))
			if refocus {
				bar.AutoFocus(ui.FocusOptions{PreventScroll: true})
			}
		}, slices.Equal[[]string])
	})
}

// segments chooses one of a few with a thumb that a click sends over and a
// drag takes along. Held or on its way, the thumb is a lens over the labels.
func segments(chosen *ui.Signal[int], label string, refocus bool, items ...segment) ui.Element {
	c := ui.Current()
	still := func() bool { return ui.Untrack(c.Preferences).ReduceMotion }
	parts := ui.SegmentedBase(chosen)
	bar := parts.Group.Label(label).Style(s.Height(medium36.height()), s.Padding(segInset), s.Gap(segGap), s.Radius(medium36.height()/2), s.Align(s.Stretch), s.NoShrink(true))

	els := make([]ui.Element, len(items))
	hover, dim := make([]*ui.Animated, len(items)), make([]*ui.Animated, len(items))
	for i := range items {
		hover[i] = ui.NewAnimated(0, ui.Animation{Duration: hoverTime})
		dim[i] = ui.NewAnimated(0, dimSpring)
	}
	x, w := ui.NewAnimated(0, thumbSpring), ui.NewAnimated(0, thumbSpring)
	stretch, lift, flow := ui.NewAnimated(0, thumbSpring), ui.NewAnimated(0, liftSpring), ui.NewAnimated(1, flowSpring)
	held := ui.NewSignal(false)
	placed, dragging, moved, byKey := false, false, false, false
	var from, grip, toX, toW float32

	spans := func() []span {
		all, out := bar.LayoutBounds(), make([]span, len(els))
		for i, e := range els {
			if b := e.LayoutBounds(); all.W > 0 && b.W > 0 {
				out[i] = span{b.X - all.X, b.W}
			}
		}
		return out
	}
	nearest := func(all []span, at float32) int {
		best, far := -1, float32(math.Inf(1))
		for i, v := range all {
			if n := max(v.x-at, at-v.x-v.w, 0); v.w > 0 && n < far {
				best, far = i, n
			}
		}
		return best
	}
	settle := func(jump bool) {
		all, i := spans(), chosen.Peek()
		if i < 0 || i >= len(all) || all[i].w <= 0 {
			return
		}
		if jump || !placed {
			placed = true
			x.Jump(all[i].x)
			w.Jump(all[i].w)
			stretch.Jump(0)
			return
		}
		x.Set(all[i].x)
		w.Set(all[i].w)
		stretch.Set(0)
	}
	dimOnly := func(at int) {
		for i, d := range dim {
			d.Set(number01(i == at))
		}
	}
	pointer := func(e ui.PointerEvent) {
		all := spans()
		if len(all) == 0 || all[0].w <= 0 {
			return
		}
		lo, hi := all[0].x, all[len(all)-1].x+all[len(all)-1].w
		switch e.Kind {
		case ui.PointerPress:
			if e.Button != 0 {
				return
			}
			dragging, moved, from = true, false, e.X
			toX, toW, grip = x.Peek(), w.Peek(), 0.5
			if toW > 0 {
				grip = min(max((e.X-toX)/toW, 0.15), 0.85)
			}
			// Only the thumb itself lifts at once. Another label dims until
			// the press turns into a drag.
			if e.X >= toX && e.X <= toX+toW {
				held.Set(true)
			} else {
				dimOnly(nearest(all, e.X))
			}
		case ui.PointerMove:
			if !dragging {
				return
			}
			if moved = moved || max(e.X-from, from-e.X) >= segDrag; !moved {
				return
			}
			held.Set(true)
			dimOnly(-1)
			w.Set(all[nearest(all, e.X)].w)
			toW = max(w.Peek(), 1)
			want := e.X - grip*toW
			toX = min(max(want, lo), max(hi-toW, lo))
			x.Animate(toX, dragSpring)
			if !still() {
				stretch.Jump(rubber(want-toX, segStretch))
			}
		case ui.PointerRelease, ui.PointerCancel:
			was := dragging && moved && e.Kind == ui.PointerRelease
			dragging, moved = false, false
			held.Set(false)
			dimOnly(-1)
			if i := nearest(all, toX+toW/2); was && i >= 0 && i != chosen.Peek() {
				chosen.Set(i)
				bar.SetChanged()
			}
			settle(false)
		}
	}
	bar.OnPointer(pointer)
	bar.OnKey(func(k ui.KeyEvent) bool {
		switch k.Key {
		case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd:
			byKey = true // who types does not wait for the thumb
		}
		return false
	})
	count := func(i int) string {
		if items[i].count == nil {
			return ""
		}
		return items[i].count()
	}
	bar.Children(func() {
		for i, v := range items {
			e := parts.Segment().Label(func() string { return v.name + spaceBefore(count(i)) }).
				Style(s.Padding(0, segPad), s.Gap(segCount), s.Radius((medium36.height()-2*segInset)/2), center, s.NoShrink(true))
			els[i] = e
			if refocus && i == chosen.Peek() {
				e.AutoFocus(ui.FocusOptions{PreventScroll: true})
			}
			e.OnHover(func(in bool) { hover[i].Set(number01(in)) }).OnPointer(func(ev ui.PointerEvent) {
				ev.X += e.LayoutBounds().X - bar.LayoutBounds().X
				pointer(ev)
			}).Children(func() {
				// These make the room. The bar draws the labels, whose color
				// changes at the edge of the thumb.
				ui.Text(v.name).Style(segName, s.TextColor(s.Transparent), s.NoWrap(true))
				ui.Show(func() bool { return count(i) != "" }, func() {
					ui.Text(func() string { return count(i) }).Style(segNum, s.TextColor(s.Transparent), s.NoWrap(true), s.FontFeatures("tnum"))
				})
			})
		}
	})
	size := bar.Size()
	ui.Watch(size.Get, func(v, _ ui.Size) {
		if v.Width > 0 && !dragging {
			settle(true)
		}
	})
	ui.Watch(chosen.Get, func(_, _ int) {
		jump := byKey
		byKey = false
		if !dragging {
			settle(jump)
		}
	})
	ui.Watch(func() bool {
		away := x.Get() - x.Target()
		return held.Get() || !still() && (max(away, -away) > segLand || max(stretch.Get(), -stretch.Get()) > 0.35)
	}, func(up, _ bool) { lift.Set(number01(up)) })
	ui.Watch(func() float32 {
		if x.Get(); still() || x.Settled() {
			return 0
		}
		return max(x.Velocity(), -x.Velocity())
	}, func(speed, _ float32) { flow.Set(1 + min(segFlow*speed, 0.30)) })
	ui.Effect(func() {
		chosen.Get()
		size.Get()
		for _, v := range []*ui.Animated{x, w, stretch, lift, flow} {
			v.Get()
		}
		for i := range items {
			hover[i].Get()
			dim[i].Get()
			count(i)
		}
		bar.Repaint()
	})
	lens := glass.NewLens()
	return bar.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, segTrack, r.H/2)
		if p.Preferences().HighContrast {
			p.Border(r, muted, 1, r.H/2)
		}
		all := spans()
		if !placed || w.Peek() <= 0 {
			return
		}
		up := min(max(lift.Peek(), 0), 1)
		inner := r.H - 2*segInset
		for i, v := range all {
			if h := hover[i].Peek() * (1 - up); i != chosen.Peek() && h > 0.01 {
				p.Fill(ui.Rect{X: r.X + v.x, Y: r.Y + segInset, W: v.w, H: inner}, segHover.Alpha(0.12*h), inner/2)
			}
		}
		left := min(max(r.X+x.Peek(), r.X+segInset), max(r.X+r.W-segInset-w.Peek(), r.X+segInset))
		opaque := glass.Opaque(p)
		dx, dy := 1.5*up, 0.8*up
		if !opaque {
			left += stretch.Peek()
			dx, dy = segLiftX*up, segLiftY*up
		}
		box := ui.Rect{X: left - dx, Y: r.Y + segInset - dy, W: w.Peek() + 2*dx, H: inner + 2*dy}
		if f := min(max(flow.Peek(), 0.80), 1.30); f != 1 {
			// It travels long and thin, and stopping squashes it back.
			grow := min(max(box.W*(f-1), -10), 10)
			h := box.H * box.W / max(box.W+grow, 1)
			if opaque {
				h = min(h, r.H)
			}
			box = ui.Rect{X: box.X - grow/2, Y: box.Y + (box.H-h)/2, W: box.W + grow, H: h}
		}
		labels := func(inside bool, k float32) {
			for i, v := range all {
				name := p.ShapeText(items[i].name, segName, 0)
				num := count(i)
				wide := name.Width
				var tail *ui.TextLayout
				if num != "" {
					tail = p.ShapeText(num, s.Of(segNum, s.FontFeatures("tnum")), 0)
					wide += segCount + tail.Width
				}
				tx, ty := r.X+v.x+(v.w-wide)/2, r.Y+(r.H-name.Height)/2
				paint := func(l *ui.TextLayout, at, y float32, col s.Color) {
					part := func(a, b float32) {
						if b > a {
							p.Clip(ui.Rect{X: a, Y: r.Y, W: b - a, H: r.H}, 0, func() { p.Text(l, at, y, col) })
						}
					}
					a, b := at-2, at+l.Width+2
					if inside {
						part(max(a, box.X), min(b, box.X+box.W))
						return
					}
					part(a, min(b, box.X))
					part(max(a, box.X+box.W), b)
				}
				t := p.Theme()
				main, side := t.Resolve(ink), t.Resolve(muted)
				if !inside {
					h := 0.5 * hover[i].Peek() * (1 - up)
					main = t.Resolve(segInk).Mix(main, h)
					k = 1 - 0.8*min(max(dim[i].Peek(), 0), 1)
				}
				paint(name, tx, ty, main.Alpha(k))
				if tail != nil {
					y := ty
					if len(name.Lines) > 0 && len(tail.Lines) > 0 {
						y += name.Lines[0].Baseline - tail.Lines[0].Baseline
					}
					paint(tail, tx+name.Width+segCount, y, side.Alpha(k))
				}
			}
		}
		labels(false, 1)
		solid := float32(1)
		if !opaque && up > 0.004 {
			// The lens bends the ink below it. The solid thumb fades out over
			// it, so that its outline always fills the lens.
			solid = 1 - up
			labels(true, 1)
			lens.Bend(p, box, up, segPart)
		}
		if solid > 0.004 {
			if p.Theme().Dark {
				p.Fill(box, white.Alpha(0.15*solid), box.H/2)
			} else {
				p.Shadow(box, box.H/2, 0, 1, 2, 0, s.RGBA(4, 8, 24, 0.10*solid))
				p.Fill(box, white.Alpha(solid), box.H/2)
				p.Border(box, s.RGBA(4, 8, 24, 0.05*solid), 1, box.H/2)
			}
			labels(true, min(2*solid, 1))
		}
	})
}

func spaceBefore(v string) string {
	if v == "" {
		return ""
	}
	return " " + v
}

func number01(on bool) float32 {
	if on {
		return 1
	}
	return 0
}
