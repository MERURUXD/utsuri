package desktop

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop/lineicon"
)

// glyph draws an icon in the color of the text. It plays its motion each time
// one of the cues turns true: usually the pointer over the control it is in.
func glyph(v *mark, size float32, cues ...func() bool) ui.Element {
	fit := func(e ui.Element) ui.Element {
		return e.AccessHidden(true).Style(s.Size(s.Px(size)), s.NoShrink(true))
	}
	if len(cues) == 0 {
		return fit(ui.Icon(v.rest))
	}
	c := ui.Current()
	shown := ui.NewSignal(v.rest)
	motion := lineicon.NewMotion(v.icon, lineicon.DefaultStroke, v.look.Variant)
	span := time.Duration(max(motion.Duration(), 1) * float64(time.Millisecond))
	var start time.Time
	playing := false
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if !playing {
			return false
		}
		at := c.Now().Sub(start)
		held := motion.Loops() && ui.Untrack(cues[0]) && !ui.Untrack(c.Preferences).ReduceMotion
		if at >= span && !held {
			playing = false
			shown.Set(v.rest)
			return false
		}
		ms := float64(at) / float64(time.Millisecond)
		if !motion.Loops() {
			ms = math.Min(ms, motion.Duration())
		}
		shown.Set(v.frame(motion.Evaluate(ms, false)))
		return true
	})
	for _, cue := range cues {
		first := true
		ui.Watch(cue, func(on, _ bool) {
			// What is there already as the icon appears does not set it off.
			if on && !first && !playing && !ui.Untrack(c.Preferences).ReduceMotion && motion.HasEffects() {
				playing, start = true, c.Now()
				loop.Start()
			}
			first = false
		})
	}
	return fit(ui.Icon(shown.Get))
}

// glyphOf turns one icon into another as its state changes.
func glyphOf(v func() *mark, size float32) ui.Element {
	return ui.Icon(func() *ui.SVG { return v().rest }).ContentTransition(swap).AccessHidden(true).Style(s.Size(s.Px(size)), s.NoShrink(true))
}

// hovering follows the pointer over e, which must hear of it from nowhere else.
func hovering(e ui.Element) func() bool {
	over := ui.NewSignal(false)
	e.OnHover(over.Set)
	return over.Get
}
