package glass

import (
	_ "embed"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

//go:embed lens.kage
var lensSource string

var (
	bend      = shader.MustCompile(lensSource)
	bendLift  = bend.Uniform("Lift")
	bendLight = bend.Uniform("Light")
	bendPart  = bend.Uniform("Part")
)

// Lens is what the solid thumb of a control turns into while it is held or
// travels. Each control has its own.
type Lens struct{ values *shader.Values }

func NewLens() *Lens { return &Lens{bend.NewValues()} }

// Opaque reports whether a thumb has to stay solid, as the backdrop cannot or
// must not show.
func Opaque(p *ui.Painter) bool {
	prefs := p.Preferences()
	return prefs.ReduceTransparency || prefs.HighContrast || !p.Accelerated()
}

// Bend draws in what lies below from the rim, with the shadow the lens casts.
// part is how far the colors separate at its round ends, in DIPs.
func (l *Lens) Bend(p *ui.Painter, box ui.Rect, lift, part float32) {
	if box.W <= 0 || box.H <= 0 || lift <= 0.004 {
		return
	}
	shade := float32(0.13)
	if p.Theme().Dark {
		shade = 0.40
	}
	p.Shadow(box, min(box.W, box.H)/2, 0, 3, 9, 0, style.RGBA(0, 0, 0, shade*lift))
	l.values.Float(bendLift, lift).Bool(bendLight, !p.Theme().Dark).Float(bendPart, part)
	bend.Draw(p, box, shader.Options{Values: l.values})
}
