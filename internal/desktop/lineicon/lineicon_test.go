package lineicon

import (
	"bytes"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestIconsParseMoveAndComeToRest(t *testing.T) {
	colors := RenderColors{Dark: "#111111", Light: "#999999", Fill: "#DDDDDD"}
	for _, name := range Names() {
		ic := MustGet(name)
		for _, v := range []Variant{VariantOutline, VariantLineDuo, VariantFill} {
			o := RenderOptions{Variant: v, Colors: colors}
			still := RenderSVG(ic, o, nil)
			svg, err := ui.ParseSVG(still)
			if err != nil {
				t.Fatalf("%s (%s): %v", name, v, err)
			}
			if u := svg.Unsupported(); len(u) > 0 {
				t.Errorf("%s (%s) needs %v, which MyGo does not draw", name, v, u)
			}
			m := NewMotion(ic, DefaultStroke, v)
			moved := false
			for at := 20.0; at < m.Duration(); at += 40 {
				frame := RenderSVG(ic, o, m.Evaluate(at, false))
				if _, err := ui.ParseSVG(frame); err != nil {
					t.Fatalf("%s (%s) at %v ms: %v", name, v, at, err)
				}
				moved = moved || !bytes.Equal(frame, still)
			}
			if !moved {
				t.Errorf("%s (%s) does not move", name, v)
			}
			if m.Evaluate(m.Duration(), true) != nil {
				t.Errorf("%s (%s) does not come to rest", name, v)
			}
		}
	}
}
