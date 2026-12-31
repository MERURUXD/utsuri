package desktop

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The same control follows the edge and keeps focus across an interrupted
// fold. Neither it nor navigation may pass under the macOS window buttons.
func TestSidebarKeepsItsControls(t *testing.T) {
	r := newRig(t, "风之声")
	r.Resize(900, 600)
	r.SetTitleBar(ui.TitleBar{ControlsLeft: 82})
	r.see("最近添加")
	r.rest()
	control := func() ui.AccessInfo {
		a, ok := r.AccessByRole(ui.RoleButton, "切换侧栏")
		if !ok || a.Bounds.X < 82 || a.Bounds.W < 32 || a.Bounds.H < 32 {
			t.Fatalf("inaccessible sidebar toggle: %+v", a)
		}
		return a
	}
	start := control()
	if start.Bounds.X+start.Bounds.W > sideWidth {
		t.Fatal("the open sidebar took space from the page heading")
	}
	if err := r.Focus("切换侧栏"); err != nil {
		t.Fatal(err)
	}
	for _, duration := range []time.Duration{90 * time.Millisecond, 35 * time.Millisecond, time.Second} {
		r.desk.ToggleSidebar()
		r.Advance(duration)
		if now := control(); now.ID != start.ID || !r.Focused("切换侧栏") {
			t.Fatalf("fold lost the control or focus: %+v", now)
		}
	}
	if b := control().Bounds; b.X < railWidth || b.X > railWidth+20 {
		t.Errorf("toggle detached from rail: %v", b)
	}
	for i, p := range places {
		a, ok := r.AccessByRole(ui.RoleButton, p.label)
		if !ok || a.Bounds.X+a.Bounds.W/2 != railWidth/2 || (a.Current == ui.CurrentPage) != (i == 0) {
			t.Errorf("rail item %s: %+v", p.label, a)
		}
	}
	r.SetPreferences(ui.Preferences{ReduceMotion: true, HighContrast: true})
	r.desk.ToggleSidebar()
	r.Frame()
	if b := control().Bounds; b != start.Bounds {
		t.Errorf("reduced motion still folds: %v to %v", b, start.Bounds)
	}
}

func TestLongSearchKeepsRecoveryVisible(t *testing.T) {
	r := newRig(t, "星间邮递员")
	r.see("最近添加")
	r.Resize(900, 600)
	r.press("追番")
	r.see("全部")
	r.rest()
	r.press("搜索")
	q := strings.Repeat("未命名的旅程", 60)
	r.Type(q)
	r.see("没有找到“" + q + "”")
	r.rest()
	a, ok := r.AccessByRole(ui.RoleButton, "清除搜索")
	if !ok || a.Bounds.W+.01 < a.UnclippedBounds.W || a.Bounds.H+.01 < a.UnclippedBounds.H || a.Bounds.Y < pageTop+choicesH || a.Bounds.Y+a.Bounds.H > 600 {
		t.Fatalf("a long query pushed Clear off the page: %+v", a)
	}
	if !r.Focused("搜索") {
		t.Error("no results stole focus")
	}
	r.Key(0, ui.KeyEscape)
	r.see("星间邮递员")
}

func TestClearSearchRestoresTyping(t *testing.T) {
	r := newRig(t, "海雾与口琴")
	r.see("新添加")
	r.desk.Find()
	r.Type("别的番")
	r.see("没有找到“别的番”")
	r.rest()
	r.Key(0, ui.KeyTab)
	r.Key(0, ui.KeyEnter)
	r.rest()
	r.Type("海")
	r.see("海雾与口琴")
	r.rest()
	r.press("清除搜索")
	r.Type("琴")
	if got := r.desk.query.Peek(); got != "琴" || !r.Focused("搜索") {
		t.Fatalf("lost search focus after clearing: %q", got)
	}
}
