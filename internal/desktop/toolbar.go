package desktop

import (
	"github.com/egoist/mygo/plugins/controls"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func toolbarRefresh(refresh func()) ui.Element {
	if systemControlsAvailable() {
		return heroIcon("刷新", iconRefresh, refresh)
	}
	turn := ui.NewAnimated(0, ui.Animation{Duration: openTime, Ease: glide})
	icon := func(size float32, _ func() bool) ui.Element {
		return glyph(iconRefresh, size).Style(ui.LivePose(ui.AnimatedPose{Rotate: turn}))
	}
	return roundButton("刷新", icon, barHeight, dressing{dress: glassy}, func() {
		turn.Set(turn.Target() + 360)
		refresh()
	})
}

func toolbarTop(top func()) {
	if systemControlsAvailable() {
		systemButton("回到顶部", top, controls.ButtonOptions{
			Look: controls.Glass, Symbol: "chevron.up", IconOnly: true, Large: true,
		}).Style(roundFrame(44))
		return
	}
	up := func(size float32, _ func() bool) ui.Element { return glyph(iconChevronDown, size).Style(s.Rotate(180)) }
	roundButton("回到顶部", up, 44, dressing{dress: glassy}, top)
}
