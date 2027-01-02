package desktop

import (
	"math"

	"github.com/egoist/mygo/plugins/controls"
	"github.com/egoist/mygo/ui"
)

// The player draws its own menus above video. A native view would sit
// above the menu's overlays, even when the menu is fading away.
type controlStyle bool

const (
	playerControls   controlStyle = false
	settingsControls controlStyle = true
)

// Tab can focus MyGo's host before AppKit's view takes first responder.
// Handle activation there too, without repeating a held key.
func activationKey(do func()) func(ui.KeyEvent) bool {
	return func(k ui.KeyEvent) bool {
		if k.Mods != 0 || (k.Key != ui.KeySpace && k.Key != ui.KeyEnter) {
			return false
		}
		if !k.Repeat {
			do()
		}
		return true
	}
}

func settingsButton[V ui.StringValue](label V, do func(), options ...controls.ButtonOptions) ui.Element {
	return controls.Button(label, do, options...).OnKey(activationKey(do))
}

// Native controls write their signals directly, without Element.OnChange.
// Compare against the source so mirroring a change never writes it back.
func (style controlStyle) switchRow(on *ui.Signal[bool], label, note string, current func() bool, save func()) {
	if style == playerControls {
		toggle(on, label).Description(note).OnChange(save)
		return
	}
	controls.Switch(on, "").Label(label).Description(note).OnKey(activationKey(func() { on.Set(!on.Peek()) }))
	ui.Watch(on.Get, func(v, _ bool) {
		if v != current() {
			save()
		}
	})
}

func (style controlStyle) percentSlider(n *ui.Signal[float64], lo, hi float64, label string, current func() int, save func(int)) ui.Element {
	if style == playerControls {
		return slider(n, lo, hi, ui.SliderOptions{Step: 5}).Label(label).OnChange(func() { save(int(n.Peek())) })
	}
	e := controls.Slider(n, lo, hi).Label(label)
	ui.Watch(n.Get, func(v, _ float64) {
		if v == float64(current()) {
			return
		}
		step := int(math.Round(v/5)) * 5
		if step != current() {
			save(step)
		}
		n.Set(float64(current()))
	})
	// Keep the five-point step on the host and in the ui.Slider fallback.
	return e.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyHome:
			n.Set(lo)
		case ui.KeyEnd:
			n.Set(hi)
		case ui.KeyRight, ui.KeyUp:
			n.Set(min(hi, n.Peek()+5))
		case ui.KeyLeft, ui.KeyDown:
			n.Set(max(lo, n.Peek()-5))
		default:
			return false
		}
		return true
	})
}

func (style controlStyle) area(i *ui.Signal[int], current func() int, save func(int)) {
	if style == playerControls {
		segments(i, "显示区域", segment{name: "25%"}, segment{name: "50%"}, segment{name: "75%"}, segment{name: "100%"}).OnChange(func() { save(i.Peek()) })
		return
	}
	controls.Segmented(i, "25%", "50%", "75%", "100%").Label("显示区域").OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyHome:
			i.Set(0)
		case ui.KeyEnd:
			i.Set(3)
		case ui.KeyRight, ui.KeyDown:
			i.Set(min(3, i.Peek()+1))
		case ui.KeyLeft, ui.KeyUp:
			i.Set(max(0, i.Peek()-1))
		default:
			return false
		}
		return true
	})
	ui.Watch(i.Get, func(v, _ int) {
		if v != current() {
			save(v)
			i.Set(current())
		}
	})
}
