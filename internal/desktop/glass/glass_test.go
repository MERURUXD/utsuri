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

func TestScrollingEdgesRevealTheArtworkGradually(t *testing.T) {
	// Contrasting halves stand in for two adjacent covers.
	r := ui.NewTester(func() {
		ui.Box().Style(style.Width(160), style.Height(100)).Draw(func(p *ui.Painter, b ui.Rect) {
			p.Fill(b, style.RGB(244, 20, 20), 0)
			p.Fill(ui.Rect{X: 80, W: 80, H: 100}, style.RGB(20, 20, 244), 0)
			Bar(p, ui.Rect{W: 160, H: 48}, 1)
			Feather(p, ui.Rect{Y: 52, W: 160, H: 48}, style.RGB(20, 20, 20))
		})
	}, 160, 100)
	defer r.Close()
	r.SetDark(true)
	im := r.Image()
	for _, y := range []int{4, 32, 74, 96} {
		left, right := im.RGBAAt(32, y), im.RGBAAt(128, y)
		if left.R <= left.B+30 || right.B <= right.R+30 {
			t.Fatalf("covers flattened at y=%d: %v %v", y, left, right)
		}
	}
	for _, y := range []int{0, 52} {
		top, mid, end := im.RGBAAt(32, y), im.RGBAAt(32, y+24), im.RGBAAt(32, y+47)
		if top.R >= mid.R || mid.R >= end.R || end.R < 230 {
			t.Fatalf("hard edge at y=%d: %v %v %v", y, top, mid, end)
		}
	}
	for _, pref := range []ui.Preferences{{ReduceTransparency: true}, {HighContrast: true}} {
		r.SetPreferences(pref)
		im = r.Image()
		if im.RGBAAt(32, 32) != im.RGBAAt(128, 32) || im.RGBAAt(32, 55).R < 230 {
			t.Fatal("accessibility preferences left a translucent layer")
		}
	}
}

func TestScrimHidesCoversBehindTheTitleThenFades(t *testing.T) {
	const solid, end = 52, 96
	r := ui.NewTester(func() {
		ui.Box().Style(style.Width(200), style.Height(120)).Draw(func(p *ui.Painter, b ui.Rect) {
			p.Fill(b, style.RGB(240, 240, 240), 0)
			p.Fill(ui.Rect{X: 100, W: 100, H: 120}, style.RGB(10, 10, 10), 0)
			Scrim(p, ui.Rect{W: 200, H: end}, solid, 1)
		})
	}, 200, 120)
	defer r.Close()
	for _, dark := range []bool{false, true} {
		r.SetPreferences(ui.Preferences{})
		r.SetDark(dark)
		im := r.Image()
		between := func(y int) int { return int(im.RGBAAt(40, y).R) - int(im.RGBAAt(160, y).R) }
		for _, y := range []int{1, 20, 40} { // the lines of the title
			if v := between(y); v > 20 {
				t.Errorf("dark %v, y=%d: covers still differ by %d behind the title", dark, y, v)
			}
		}
		last := between(40)
		for y := 41; y < end; y++ {
			v := between(y)
			if v < last-1 || v > last+14 {
				t.Fatalf("dark %v, y=%d: an edge from %d to %d", dark, y, last, v)
			}
			last = v
		}
		if v := between(end); v != 230 {
			t.Errorf("dark %v: covers below the fade differ by %d", dark, v)
		}
		for _, pref := range []ui.Preferences{{ReduceTransparency: true}, {HighContrast: true}} {
			r.SetPreferences(pref)
			if im = r.Image(); between(solid-1) != 0 || between(solid) != 230 {
				t.Errorf("dark %v, %+v: not solid to the end of the bar", dark, pref)
			}
		}
	}
}
