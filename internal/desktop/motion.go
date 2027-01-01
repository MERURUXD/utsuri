package desktop

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

// revealAction keeps a secondary action out of the hit path until the
// user can see which action would receive the click. It stops accepting
// clicks as soon as the pointer or keyboard leaves.
func revealAction(visible func() bool) (opacity s.Attr, hidden func() bool) {
	alpha := ui.AnimateTo(func() float32 { return number01(visible()) }, ui.Animation{Duration: hoverTime})
	// With reduced motion a move and a press in the same event batch
	// jump straight to full opacity, before a single frame was shown.
	ready := ui.NewSignal(false)
	ui.Watch(func() bool { return visible() && alpha.Get() >= .5 }, func(on, _ bool) {
		if on {
			ui.AfterFrame(func() { ready.Set(true) })
		} else {
			ready.Set(false)
		}
	})
	return s.Opacity(alpha.Get), func() bool { return !ready.Get() }
}

// One curve per role: what grows from one place to another leaves fast and
// settles slowly, what arrives eases out, what leaves eases in.
var (
	glide  = ui.CubicBezier(0.32, 0.72, 0, 1)
	arrive = ui.CubicBezier(0.22, 1, 0.36, 1)

	hoverTime = 120 * time.Millisecond
	exitTime  = 120 * time.Millisecond
	menuTime  = 160 * time.Millisecond
	enterTime = 240 * time.Millisecond
	foldTime  = 560 * time.Millisecond
	openTime  = 420 * time.Millisecond

	// The calendar's days come in before what is in them unfolds.
	unfoldWait = 180 * time.Millisecond
	frameTime  = 16 * time.Millisecond
	// A page that rests this long is where the user wants it.
	restTime = 200 * time.Millisecond

	// The seasons to explore come in one after the other, then the covers.
	cellStep = 30 * time.Millisecond
	tileStep = 25 * time.Millisecond
	tileWait = 160 * time.Millisecond

	fadeColors = ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: hoverTime, Ease: arrive}})
	// fadeOpacity is for what gets clearer under the pointer.
	fadeOpacity = ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: hoverTime, Ease: arrive}})
	raise       = ui.Animate(&ui.Transition{Pose: true, Shadow: true, Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: arrive}})
	fade        = s.Of(
		ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 160 * time.Millisecond}, ExitDuration: exitTime, ExitEase: ui.EaseIn}),
		s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
	)
	pageIn = from(0, 0)
	appear = from(0, 8)
	// blend turns the color behind a page into another.
	blend = ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: enterTime, Ease: ui.Linear}})

	// crossfade turns a large picture into another in place.
	crossfade = s.Of(
		ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: enterTime, Ease: ui.Linear}, ExitDuration: enterTime, ExitEase: ui.Linear}),
		s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
	)
	// settleIn is how the picture of a page comes in with it.
	settleIn = s.Of(
		ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: openTime, Ease: glide}}),
		s.Enter(s.Opacity(0), s.Scale(1.03)),
	)

	// settle moves the rows of a list into the room others leave.
	settle = s.Of(
		ui.Animate(&ui.Transition{Position: true, Opacity: true, Pose: true, Animation: ui.Animation{Duration: enterTime, Ease: arrive}, ExitDuration: exitTime, ExitEase: ui.EaseIn}),
		s.Enter(s.Opacity(0), s.Y(8)), s.Exit(s.Opacity(0)),
	)
	// clearing empties a page: what was there is gone before what says so comes.
	clearing = s.Of(
		ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: enterTime, Ease: arrive}, ExitDuration: exitTime, ExitEase: ui.EaseIn, AfterExits: true}),
		s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
	)
	// swap turns one icon into another in place.
	swap = ui.ContentTransition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: arrive}}
	// slide moves the mark of what is chosen along a list.
	slide = ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond}}
	digit = ui.ContentTransition{Numeric: true, Animation: ui.Animation{Duration: 380 * time.Millisecond, Ease: arrive}}
)

// Only the destination moves. An Exit would keep the old text and controls
// behind it. Start partly opaque so a fast turn doesn't flash the background.
func from(x, y float32) s.Attr {
	return s.Of(
		ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: enterTime, Ease: arrive}}),
		s.Enter(s.Opacity(0.6), s.X(x), s.Y(y)),
	)
}

// arriving is from for what is deeper in a part that appears as a whole, where
// an Enter does not play, and for what follows something else with a delay.
func arriving(x, y float32, delay time.Duration) s.Attr {
	return arrival(x, y, delay).style
}

type entrance struct {
	style    s.Attr
	progress *ui.Animated
}

func arrival(x, y float32, delay time.Duration) entrance {
	k := ui.NewAnimated(0, ui.Animation{Duration: enterTime, Ease: arrive, Delay: delay})
	k.Set(1)
	style := s.Of(ui.LiveOpacity(k), ui.LivePose(func() s.Transform {
		left := 1 - k.Get()
		return s.Transform{X: x * left, Y: y * left}
	}))
	return entrance{style, k}
}

// Ignore presses and context menus during a card's invisible delay.
// Reduced motion jumps straight to the final value.
func (in entrance) apply(el ui.Element) ui.Element {
	if in.progress != nil {
		hidden := ui.NewMemo(func() bool { return in.progress.Get() == 0 })
		el.Disabled(hidden).DimDisabled(false).IgnoreInput(hidden)
	}
	return el.Style(in.style)
}

// What carries over from one view to the next has one of these identities in
// both. A series can show several times on a page, so a cover also names the
// shelf it stands on.
type (
	coverKey struct {
		series domain.SeriesID
		shelf  string
	}
	heroKey  struct{ series domain.SeriesID }
	sceneKey struct{ series domain.SeriesID } // of the home page, which the page of the series does not take over: a flight would pass over its text
	stillKey struct {
		asset domain.AssetID
		tone  tone
	}
)

// carry lets an element continue another of the same identity. With scale its
// content keeps its layout and grows with it.
func carry(key any, scale bool) s.Attr {
	return ui.Animate(&ui.Transition{Opacity: true, Radius: true, Match: key, Fly: true, ScaleContent: scale, Animation: ui.Animation{Duration: openTime, Ease: glide}})
}

// Only the picture should fly back. Matching the backdrop or an episode
// button itself would lift it above the rest of the restored page.
func playerTarget(key any, radius float32) {
	ui.Box().PassThrough(true).AccessHidden(true).Style(cover, s.Radius(radius), carry(key, false))
}
