package desktop

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Exiting elements have already left the access tree. Compare the pixels of
// the same entrance from two different places, outside the moving selection.
func TestSwitchPaintsOnlyDestination(t *testing.T) {
	check := func(w *ui.Tester, start image.Point, a, b, dest string) {
		t.Helper()
		enter := func(src string) *image.RGBA {
			t.Helper()
			if err := w.Click(src); err != nil {
				t.Fatal(err)
			}
			w.Advance(time.Second)
			if err := w.Click(dest); err != nil {
				t.Fatal(err)
			}
			w.Frame()
			im := w.Image()
			w.Advance(time.Second)
			return im
		}
		first, second := enter(a), enter(b)
		for y := start.Y; y < first.Bounds().Max.Y; y++ {
			for x := start.X; x < first.Bounds().Max.X; x++ {
				if first.RGBAAt(x, y) != second.RGBAAt(x, y) {
					t.Errorf("%s still shows pixels from %s or %s at (%d, %d)", dest, a, b, x, y)
					return
				}
			}
		}
	}
	r := newRig(t, "纸船")
	r.Resize(960, 640)
	r.see("最近添加")
	r.rest()
	check(r.Tester, image.Pt(sideWidth+24, 0), "追番", "探索", "下载")
	r.press("追番")
	r.see("全部")
	r.rest()
	check(r.Tester, image.Pt(sideWidth+24, pageTop+choicesH), "在看", "看完", "喜欢")

	w := ui.NewTester(r.desk.SettingsView, 560, 480)
	defer w.Close()
	w.Advance(time.Second)
	check(w, image.Pt(0, pageTop), "播放", "通用", "字幕和音轨")
}

func TestBackDropsPlayerControls(t *testing.T) {
	r := newRig(t, "纸船")
	r.see("开始播放")
	r.rest()
	r.press("开始播放")
	nextMock(r)
	r.until("player ready", func() bool { return r.desk.under.Peek() && r.shows("播放位置") })
	r.Advance(enterTime)
	// The picture flies back into the hero. The transport below it must
	// disappear as soon as Back restores the page.
	p := r.at("播放位置").Center()
	x, y := int(p.X), int(p.Y)
	control := r.Image().RGBAAt(x, y)
	r.press("返回")
	r.Advance(openTime / 2)
	mid := r.Image()
	r.rest()
	rest := r.Image()
	if got, want := mid.RGBAAt(x, y), rest.RGBAAt(x, y); got != want || control == want {
		t.Errorf("return painted %v over the page %v (player %v)", got, want, control)
	}
	// The backdrop must not fly over the page's own controls.
	button := r.at("开始播放")
	x, y = int(button.Center().X), int(button.Y+6)
	if got, want := mid.RGBAAt(x, y), rest.RGBAAt(x, y); got != want {
		t.Errorf("backdrop covered the play button: %v, want %v", got, want)
	}
}

func TestBackDropsDetailDuringCoverFlight(t *testing.T) {
	r := newRig(t, "纸船")
	r.see("最近添加")
	r.press("追番")
	r.until("poster", func() bool { return r.shows("纸船，未看") })
	r.rest()
	r.press("纸船，未看")
	r.see("第 3 集")
	r.rest()
	// The third episode is over empty space on a wall with one poster.
	p := r.at("第 3 集").Center()
	x, y := int(p.X), int(p.Y)
	card := r.Image().RGBAAt(x, y)
	r.press("返回")
	first := r.Image().RGBAAt(x, y)
	r.press("下载")
	next := r.Image().RGBAAt(x, y)
	r.rest()
	ground := r.Image().RGBAAt(x, y)
	if card == ground || first != ground || next != ground {
		t.Errorf("episode %v, back %v, interrupted %v, ground %v", card, first, next, ground)
	}
}
