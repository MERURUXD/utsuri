package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"utsuri/internal/schedule"
)

func TestCalendarEpisodeActionsLineUp(t *testing.T) {
	const short = "山港"
	const long = "等下一班渡轮穿过海雾的时候我们一起去远方的岛屿旅行"
	r := newRig(t, short, long)
	r.SetReduceMotion(true)
	openWeek(t, r, schedule.Week{}, map[string]int{short: 0, long: 0})
	r.press(dayLabel(0))
	for _, width := range []float32{900, 1100, 1280, 1440} {
		r.Resize(width, 600)
		r.rest()
		a, b := r.at("播放《"+short+"》"), r.at("播放《"+long+"》")
		if a.Empty() || b.Empty() || a.X == b.X || a.Y != b.Y {
			t.Errorf("width %v: play buttons at %v and %v", width, a, b)
		}
		for _, name := range []string{short, long} {
			poster, ok := r.AccessByRole(ui.RoleButton, name)
			line, found := r.Find(name + "之二")
			play := r.at("播放《" + name + "》")
			if p := poster.Bounds; !ok || !found || line.Y+line.H > play.Y || p.Y+p.H < play.Y+play.H || p.X+p.W > line.X || line.X+line.W > width {
				t.Errorf("width %v: %s poster %v, episode %v, action %v", width, name, p, line, play)
			}
		}
	}
}
