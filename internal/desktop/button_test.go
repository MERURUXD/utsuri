package desktop

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Paint the full host frame so the icon itself cannot hide square corners.
func TestRoundButtonFrame(t *testing.T) {
	for _, side := range []int{32, 36, 40, 44} {
		w := ui.NewTester(func() {
			ui.Box().Style(roundFrame(float32(side)), s.Background(s.RGB(255, 0, 0)))
		}, float32(side), float32(side))
		w.Frame()
		img := w.Image()
		mid := side / 2
		red := func(x, y int) bool {
			c := img.RGBAAt(x, y)
			return c.R > 200 && c.G < 50
		}
		if red(2, 2) || red(side-3, side-3) || !red(mid, 2) || !red(2, mid) {
			t.Errorf("button frame at %d should keep the edge midpoints and clip the corners", side)
		}
		w.Close()
	}
}

func TestHomeActionRow(t *testing.T) {
	r := newRig(t, "星海")
	r.see("开始播放")
	r.rest()
	for _, width := range []float32{900, 1440} {
		r.Resize(width, 720)
		r.rest()
		play, ok := r.AccessByRole(ui.RoleButton, "开始播放")
		page, hasPage := r.AccessByRole(ui.RoleButton, "番剧页")
		more, hasMore := r.AccessByRole(ui.RoleMenuButton, "更多")
		a, b, c := play.Bounds, page.Bounds, more.Bounds
		if !ok || !hasPage || !hasMore || a.H != barHeight || a.Y != b.Y || b.Y != c.Y ||
			a.H != b.H || b.H != c.H || b.W != b.H || c.W != c.H || b.X-a.X-a.W != c.X-b.X-b.W {
			t.Errorf("misaligned actions at %v: %v %v %v", width, a, b, c)
		}
	}
}
