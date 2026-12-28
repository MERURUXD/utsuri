package glass

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A tint for both themes has no channels of its own until it is resolved.
func TestHoverKeepsTheTint(t *testing.T) {
	r := ui.NewTester(func() {
		ui.Box().Style(style.Background(style.Hex("#FFFFFF")), style.Width(200), style.Height(80)).Children(func() {
			ui.Button("x").Material(Material{Interactive: true, Tint: style.LightDark(style.Hex("#FFFFFF4D"), style.Hex("#141A3340"))}).
				Style(style.Width(200), style.Height(80))
		})
	}, 200, 80)
	defer r.Close()
	r.SetDark(false)
	r.MoveTo(ui.Point{X: 40, Y: 60})
	r.Advance(1e9)
	if c := r.Image().RGBAAt(30, 60); c.R < 200 {
		t.Errorf("hovered glass over white is %v", c)
	}
}
