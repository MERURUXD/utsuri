// Package glass is the material of surfaces that float over content. It bends,
// blurs and tones what lies below, so text on it can follow the theme alone.
//
// The shader and its driver come from Sukimi Desktop. See NOTICE.
package glass

import (
	_ "embed"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// Role says what a surface is used for, which decides how much it diffuses.
type Role uint8

const (
	Clear   Role = iota // buttons and small capsules: the backdrop stays recognizable
	Panel               // menus with text: strong diffusion and a narrow tonal range
	Toolbar             // video controls: soften fine detail but keep the picture's colors and the lit rim
	Sidebar             // a tall surface that also reflects the colors beside it
)

// Material fills an element with glass. Solid replaces it where the backdrop
// cannot or must not show.
type Material struct {
	Role        Role
	Tint        style.Color
	Solid       style.Color
	Interactive bool // answers hover
}

//go:embed regular.kage
var source string

var (
	regular  = shader.MustCompile(source)
	uniforms = struct {
		platter, radii, state, tint, sigma, size, panel, light, edge shader.Uniform
	}{
		regular.Uniform("Platter"), regular.Uniform("PlatterRadii"), regular.Uniform("State"),
		regular.Uniform("PlatterTint"), regular.Uniform("Sigma"), regular.Uniform("Size"),
		regular.Uniform("Panel"), regular.Uniform("Light"), regular.Uniform("Edge"),
	}
)

func (m Material) AttachMaterial(ui.Element) ui.Material {
	return &attached{Material: m, values: regular.NewValues()}
}

// PaintMaterial serves a material used without an element of its own.
func (m Material) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	(&attached{Material: m, values: regular.NewValues()}).PaintMaterial(p, box, radii)
}

type attached struct {
	Material
	values *shader.Values
	hover  tween
}

func (a *attached) UpdateMaterial(_ ui.Element, next ui.Material) bool {
	m, ok := next.(Material)
	if ok {
		a.Material = m
	}
	return ok
}

func (a *attached) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if box.W <= 0 || box.H <= 0 {
		return
	}
	prefs := p.Preferences()
	var hover float32
	if a.Interactive {
		hover = a.hover.to(p.Hovered(), 120*time.Millisecond, p.Now(), prefs.ReduceMotion)
		if a.hover.run {
			p.RepaintNext()
		}
	}
	dark := p.Theme().Dark
	tint := p.Theme().Resolve(a.Tint) // a pair of colors cannot be mixed
	if hover > 0 {
		wash := style.RGBA(0, 0, 0, 0.035*hover)
		if dark {
			wash = style.RGBA(255, 255, 255, 0.08*hover)
		}
		tint = over(wash, tint)
	}
	switch {
	case prefs.ReduceTransparency || prefs.HighContrast:
		solid := a.Solid
		if solid.A == 0 {
			solid = p.Theme().Surface
		}
		p.FillRadii(box, radii, solid)
		if hover > 0 {
			p.FillRadii(box, radii, over(tint, style.Color{}))
		}
		p.Border(box, p.Theme().Border, 1, max(radii[0], radii[1], radii[2], radii[3]))
	case !p.Accelerated():
		cheap(p, box, radii, dark, tint)
	default:
		a.draw(p, box, radii, dark, tint)
	}
}

// draw captures more of the backdrop than it covers, since rim and blur read
// beyond the outline, and clips the rest away.
func (a *attached) draw(p *ui.Painter, box ui.Rect, radii [4]float32, dark bool, tint style.Color) {
	const pad = 1 // the outer line sits half a DIP outside the box
	short := min(box.W, box.H)
	size := short
	var panel, sigma float32
	switch a.Role {
	case Clear:
		size = min(size, 64)
	case Panel:
		panel, sigma = 1, 10.5
	case Toolbar:
		// Keep the lens of a clear control but blur subtitles behind it.
		size, sigma = min(size, 64), 10.5
	case Sidebar:
		sigma = min(5, max(0, (size-64)*(.075+.014*max(0, 1-(size-64)/20))))
	}
	ambient := short > 112 && a.Role == Sidebar
	left, right, y := padding(sigma)
	if ambient {
		// The reflection samples a fixed grid along the edge and 54 DIP past it.
		y, right = 24, max(right, 56)
	}
	c, _ := p.EffectColor(tint)
	u := &uniforms
	a.values.Vec4(u.platter, left, y, box.W, box.H).
		Vec4(u.radii, radii[0], radii[1], radii[2], radii[3]).
		Vec4(u.tint, c[0], c[1], c[2], c[3]).
		Vec4(u.state, 1, 1, number(a.Role == Sidebar), number(ambient)).
		Float(u.sigma, sigma).Float(u.size, size).Float(u.panel, panel).
		Bool(u.light, !dark).Vec2(u.edge, 1, 0)
	area := ui.Rect{X: box.X - left, Y: box.Y - y, W: box.W + left + right, H: box.H + 2*y}
	p.Clip(ui.Rect{X: box.X - pad, Y: box.Y - pad, W: box.W + 2*pad, H: box.H + 2*pad}, 0, func() {
		regular.Draw(p, area, shader.Options{Values: a.values, BackdropBlur: sigma})
	})
}

// padding keeps the captured area on the grid the backdrop is downsampled on,
// or the blur shimmers as the surface moves.
func padding(sigma float32) (left, right, y float32) {
	align := func(v float64, step int) float32 {
		return float32((int(math.Ceil(v)) + step - 1) / step * step)
	}
	if sigma <= 0 {
		return 20, 20, 20
	}
	r := math.Sqrt(max(0, 90.25-float64(sigma*sigma)))
	if sigma >= 3.5 {
		left = align(r*1.46+3, 8)
		return left, align(r*1.46+3, 4), left
	}
	left, y = align(r*2.033+2, 8), align(r*1.738+2, 8)
	if sigma > 2.5 {
		broad := align(r*1.46+3, 8)
		left, y = max(left, broad), max(y, broad)
	}
	return left, left, y
}

// cheap is for windows drawn without a GPU, where the shader would run per
// pixel on the CPU. It cannot adapt to the backdrop, so its base is denser.
func cheap(p *ui.Painter, box ui.Rect, radii [4]float32, dark bool, on style.Color) {
	base, dense := style.RGBA(255, 255, 255, 0.8), float32(1.06)
	if dark {
		base, dense = style.RGBA(26, 26, 26, 0.72), 1
	}
	tint, _ := p.EffectColor(over(on, base))
	k, rim := p.Scale(), min(30, min(box.W, box.H)/3.5)
	p.Effect(glass.Effect, box, radii, 8*k, [5][4]float32{
		{rim * k, 1.3 * rim * k, 0.1, 1}, tint, {0, dense, 1, 1.6}, {-0.7071, -0.7071}, tint,
	})
}

func number(v bool) float32 {
	if v {
		return 1
	}
	return 0
}

// over composites straight-alpha colors.
func over(top, bottom style.Color) style.Color {
	ta, ba := float32(top.A)/255, float32(bottom.A)/255
	a := ta + ba*(1-ta)
	if a <= 0 {
		return style.Color{}
	}
	ch := func(t, b uint8) uint8 { return uint8((float32(t)*ta+float32(b)*ba*(1-ta))/a + 0.5) }
	return style.RGBA(ch(top.R, bottom.R), ch(top.G, bottom.G), ch(top.B, bottom.B), a)
}

// tween eases from wherever it is when its target changes.
type tween struct {
	from, target, v float32
	start           time.Time
	run, set        bool
}

func (t *tween) to(on bool, d time.Duration, now time.Time, jump bool) float32 {
	target := number(on)
	if !t.set || jump {
		*t = tween{target: target, v: target, set: true}
		return target
	}
	if target != t.target {
		t.from, t.target, t.start, t.run = t.v, target, now, true
	}
	if t.run {
		k := float32(now.Sub(t.start)) / float32(d)
		if k >= 1 {
			t.v, t.run = t.target, false
		} else {
			t.v = t.from + (t.target-t.from)*ui.EaseOut(max(k, 0))
		}
	}
	return t.v
}
