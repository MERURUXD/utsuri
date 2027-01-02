// Package glass softens artwork behind floating content and scrolling edges.
package glass

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Role uint8

const (
	Clear Role = iota
	Panel
	Toolbar
	Sidebar
)

// Material keeps custom panels legible without simulating the refracted
// edges of AppKit controls. The software renderer uses a solid surface.
type Material struct {
	Role        Role
	Tint, Solid style.Color
	Interactive bool
}

func (m Material) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if box.Empty() {
		return
	}
	t := p.Theme()
	bg := t.Resolve(m.Solid)
	if bg.A == 0 {
		bg = t.Surface
	}
	if !solidEdge(p) && p.Accelerated() {
		blur := glass.Blur{Radius: 12}
		blur.PaintMaterial(p, box, radii)
		bg = t.Resolve(m.Tint)
	}
	p.FillRadii(box, radii, bg)
	if m.Interactive && p.Hovered() {
		p.FillRadii(box, radii, t.Text.Alpha(.06))
	}
	if m.Role != Sidebar || p.Preferences().HighContrast {
		color := t.Border.Alpha(.58)
		if p.Preferences().HighContrast {
			color = t.Text
		}
		p.Border(box, color, 1, max(radii[0], radii[1], radii[2], radii[3]))
	}
}
