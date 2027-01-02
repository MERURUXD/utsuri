package desktop

import (
	"math"

	"github.com/egoist/mygo/plugins/controls"
	"github.com/egoist/mygo/ui"
)

func controlSwitch(on *ui.Signal[bool], label string) ui.Element {
	return controls.Switch(on, "").Label(label).OnKey(activationKey(func() { on.Set(!on.Peek()) }))
}

// Native controls write their signals directly, without Element.OnChange.
// Compare against the source so mirroring a change never writes it back.
func switchRow(on *ui.Signal[bool], label, note string, current func() bool, save func()) {
	controlSwitch(on, label).Description(note)
	ui.Watch(on.Get, func(v, _ bool) {
		if v != current() {
			save()
		}
	})
}

func steppedSlider(n *ui.Signal[float64], lo, hi, step float64, label string, current func() int, save func(int)) ui.Element {
	e := controls.Slider(n, lo, hi).Label(label)
	ui.Watch(n.Get, func(v, _ float64) {
		if v == float64(current()) {
			return
		}
		snapped := int(lo + math.Round((v-lo)/step)*step)
		if snapped != current() {
			save(snapped)
		}
		n.Set(float64(current()))
	})
	return e.OnKey(rangeKeys(n, lo, hi, step, ui.KeyUp))
}

// A slider increases upwards, a list of choices advances downwards.
func rangeKeys[T int | float64](v *ui.Signal[T], lo, hi, step T, forward ui.Key) func(ui.KeyEvent) bool {
	return func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyHome:
			v.Set(lo)
		case ui.KeyEnd:
			v.Set(hi)
		case ui.KeyRight, forward:
			v.Set(min(hi, v.Peek()+step))
		case ui.KeyLeft, ui.KeyUp, ui.KeyDown:
			v.Set(max(lo, v.Peek()-step))
		default:
			return false
		}
		return true
	}
}
