package glass

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Bar leaves some of the scrolling content for the lenses of the controls
// above it. A separate, opaque layer here would flatten their backdrop.
func Bar(p *ui.Painter, r ui.Rect, strength float32) {
	if strength <= 0 || r.Empty() {
		return
	}
	bg := p.Theme().Background
	if solidEdge(p) {
		p.Fill(r, bg, 0)
		return
	}
	diffuse(p, r, 7*strength)
	p.FillGradient(r, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: bg.Alpha(.65 * strength), At: 0},
		{Color: bg.Alpha(.48 * strength), At: .42},
		{Color: bg.Alpha(.23 * strength), At: .73},
		{Color: bg.Alpha(0), At: 1},
	}}, 0)
}

// Feather meets a fixed header exactly at its bottom color. Only the small
// overlap with the scrolling wall needs to be sampled.
func Feather(p *ui.Painter, r ui.Rect, bg style.Color) {
	if r.Empty() {
		return
	}
	if solidEdge(p) {
		return
	}
	diffuse(p, r, 9)
	p.FillGradient(r, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: bg, At: 0}, {Color: bg.Alpha(.83), At: .26},
		{Color: bg.Alpha(.28), At: .67}, {Color: bg.Alpha(0), At: 1},
	}}, 0)
}

func solidEdge(p *ui.Painter) bool {
	v := p.Preferences()
	return v.ReduceTransparency || v.HighContrast
}

func diffuse(p *ui.Painter, r ui.Rect, radius float32) {
	blur := glass.Blur{Radius: radius, Mask: &ui.LinearGradient{Angle: 180, From: style.RGB(0, 0, 0), To: style.Transparent}}
	blur.PaintMaterial(p, r, [4]float32{})
}

// Scrim fades what scrolls under a title bar into the page, without blur. It
// stays nearly opaque down to solid, where the text stands. Without
// transparency it ends there.
func Scrim(p *ui.Painter, r ui.Rect, solid, strength float32) {
	if strength <= 0 || r.H <= solid || r.W <= 0 {
		return
	}
	bg := p.Theme().Background
	if solidEdge(p) {
		r.H = solid
		p.Fill(r, bg, 0)
		return
	}
	at := solid / r.H
	p.FillGradient(r, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: bg.Alpha(.98 * strength), At: 0}, {Color: bg.Alpha(.94 * strength), At: at * .8},
		{Color: bg.Alpha(.78 * strength), At: at}, {Color: bg.Alpha(.26 * strength), At: at + (1-at)*.55},
		{Color: bg.Alpha(0), At: 1},
	}}, 0)
}
