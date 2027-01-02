package desktop

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/domain"
)

func TestToolbarWallNativeMenu(t *testing.T) {
	r := wallRig(t, []wallShow{{name: "甲", ago: 1}})
	open := ui.NewSignal(false)
	reopen := func() {
		var m actionMenu
		r.desk.wallActions(&m, open)
		r.popup.items = m.native(r.desk.desk)
	}
	reopen()
	if heading := r.popupItem("同一季按"); !heading.Disabled || heading.Click != nil {
		t.Fatal("sort heading is actionable")
	}
	toggle := r.popupItem("显示搁置和抛弃")
	if toggle.Type != mygo.MenuItemCheckbox || toggle.Checked {
		t.Fatal("unexpected initial visibility option")
	}
	toggle.Click(toggle, nil)
	r.until("hidden titles enabled", r.desk.showHidden.Peek)
	reopen()
	title := r.popupItem("番名")
	title.Click(title, nil)
	r.until("sorted by title", func() bool { return r.desk.sort.Peek() == domain.SortTitle })
	reopen()
	if !r.popupItem("显示搁置和抛弃").Checked || !r.popupItem("番名").Checked || r.popupItem("最近观看").Checked || r.popupItem("最近添加").Checked {
		t.Fatal("menu reopened with stale checks")
	}
	size := r.popupItem("海报大小…")
	size.Click(size, nil)
	r.until("poster size panel requested", open.Peek)
}
