package desktop

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The feel of glass buttons, segments, switches and sliders comes from Sukimi
// Desktop: see NOTICE.

const (
	pressSwell    = 6    // growth of the longer side while held, in DIPs
	pressSwellMax = 0.14 // and at most this share of it, for short buttons
	pressPull     = 12   // how far a pointer that leaves takes the button along
	pressHover    = 0.5  // share of the swelling under a resting pointer
	pressEdge     = 4    // room kept to the window's edge
	pressStretch  = 0.5  // share of a pull that stretches rather than moves
	// A quick click swells this long before it springs back, or it would show
	// nothing.
	pressRise = 130 * time.Millisecond
)

var (
	elasticSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.35}}
	elasticFollow = ui.Animation{Spring: ui.SpringOptions{Duration: 130 * time.Millisecond}}
)

// elastic makes a glass button swell while it is held and stretch after a
// pointer that leaves it. Only its pose changes; the layout stays at rest. A
// button whose popover is open does not move, as the popover follows it.
type elastic struct {
	c          *ui.Context
	el         ui.Element
	lift, x, y *ui.Animated
	over       func() bool
	open       func() bool

	down, hears, finger bool
	at                  time.Time
	turn                int
}

func newElastic(b ui.Element, over, open func() bool) {
	e := &elastic{c: ui.Current(), el: b, over: over, open: open,
		lift: ui.NewAnimated(0, elasticSpring), x: ui.NewAnimated(0, elasticSpring), y: ui.NewAnimated(0, elasticSpring)}
	b.Style(ui.LivePose(e.pose))
	b.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown {
			e.finger = ev.Pointer == ui.PointerTouch
		}
	})
	b.OnPress(e.press)
	ui.Watch(func() bool { return over() && (open == nil || !open()) }, func(bool, bool) {
		if !e.down && e.c.Now().Sub(e.at) >= pressRise {
			e.settle()
		}
	})
}

func (e *elastic) still() bool {
	return ui.Untrack(e.c.Preferences).ReduceMotion || e.open != nil && ui.Untrack(e.open)
}

func (e *elastic) growth(b ui.Rect) float32 {
	return min(pressSwellMax, pressSwell/max(b.W, b.H, 1))
}

func (e *elastic) pose() s.Transform {
	lift, x, y := e.lift.Get(), e.x.Get(), e.y.Get()
	b := e.el.LayoutBounds()
	if lift == 0 && x == 0 && y == 0 || b.W <= 0 || b.H <= 0 {
		return s.Transform{}
	}
	grow := 1 + lift*e.growth(b)
	return s.Transform{
		X: x * (1 - pressStretch/2), Y: y * (1 - pressStretch/2),
		ScaleX: grow * (1 + pressStretch*max(x, -x)/b.W),
		ScaleY: grow * (1 + pressStretch*max(y, -y)/b.H),
	}
}

func (e *elastic) press(down bool) {
	if !down {
		if e.down {
			e.release()
		}
		return
	}
	if e.still() {
		return
	}
	e.down, e.at = true, e.c.Now()
	e.turn++
	e.lift.Set(1)
	if !e.hears && !e.finger {
		// Listening from the start would keep a finger from scrolling the
		// page by a button.
		e.hears = true
		e.el.OnPointer(func(ev ui.PointerEvent) {
			if e.down && ev.Kind == ui.PointerMove && ev.Pointer != ui.PointerTouch {
				e.pull(ev.Window)
			}
		})
	}
}

func (e *elastic) release() {
	e.down = false
	e.x.Set(0)
	e.y.Set(0)
	left := pressRise - e.c.Now().Sub(e.at)
	if left <= 0 {
		e.settle()
		return
	}
	turn := e.turn
	e.c.After(left, func() {
		if turn == e.turn && !e.down && e.el.Valid() {
			e.settle()
		}
	})
}

// settle returns to rest, which is a little swollen under the pointer.
func (e *elastic) settle() {
	e.x.Set(0)
	e.y.Set(0)
	if ui.Untrack(e.over) && !e.finger && !e.still() {
		e.lift.Set(pressHover)
	} else {
		e.lift.Set(0)
	}
}

// pull follows a pointer that left the button, but never past the window.
func (e *elastic) pull(at ui.Point) {
	b, win := e.el.LayoutBounds(), e.c.Size().Peek()
	limit := min(pressPull, 0.2*min(b.W, b.H))
	along := func(p, lo, size, end float32) float32 {
		half := size * e.growth(b) / 2
		switch {
		case p < lo:
			return rubber(p-lo, min(limit, lo-half-pressEdge))
		case p > lo+size:
			return rubber(p-lo-size, min(limit, end-lo-size-half-pressEdge))
		}
		return 0
	}
	e.x.Animate(along(at.X, b.X, b.W, win.Width), elasticFollow)
	e.y.Animate(along(at.Y, b.Y, b.H, win.Height), elasticFollow)
}

// rubber maps what goes over an end into less than limit, on either side.
func rubber(over, limit float32) float32 {
	switch {
	case over == 0 || limit <= 0:
		return 0
	case over < 0:
		return -rubber(-over, limit)
	}
	return limit * over / (over + limit/0.38)
}
