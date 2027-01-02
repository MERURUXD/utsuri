package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (r *rig) chooseMenu(label string) {
	r.Helper()
	if err := r.ChooseMenuItem(label); err != nil {
		r.Fatal(err, r.Menu())
	}
}

func (r *rig) menuHas(label string) bool { return slices.Contains(r.Menu(), label) }

// The Tester handles Element.Menu. For a host popup, stand in for the
// window's native tracking loop, including dismissal without selection.
type testPopup struct {
	items []*mygo.MenuItem
	close func()
}

func (r *rig) showPopup(items []*mygo.MenuItem, at ui.Point, closed func()) {
	r.Helper()
	if r.popup.close != nil || at.X < 0 || at.Y <= 0 {
		r.Fatalf("unexpected popup at %v, already open: %t", at, r.popup.close != nil)
	}
	r.popup = testPopup{items, closed}
}

func (r *rig) openPopup(button string) {
	r.Helper()
	r.press(button)
	r.until(button+" menu", func() bool { return r.popup.close != nil })
}

func (r *rig) popupItem(label string) *mygo.MenuItem {
	r.Helper()
	var labels []string
	for _, item := range r.popup.items {
		if item.Label == label {
			return item
		}
		labels = append(labels, item.Label)
	}
	r.Fatalf("missing %q in %q", label, labels)
	return nil
}

func (r *rig) closePopup() {
	r.Helper()
	if r.popup.close == nil {
		r.Fatal("no popup to close")
	}
	r.popup.close()
	r.popup = testPopup{}
	r.Frame()
}

func (r *rig) choosePopup(label string) {
	r.Helper()
	item := r.popupItem(label)
	if item.Disabled || item.Click == nil {
		r.Fatalf("cannot choose %q", label)
	}
	item.Click(item, nil)
	if !item.KeepOpen {
		r.closePopup()
	} else {
		r.Frame()
	}
}

func TestNativeActionMenu(t *testing.T) {
	r := newRig(t, "星海")
	r.see("开始播放")
	var actions actionMenu
	selected := 0
	actions.submenu("收藏状态", func(m *actionMenu) {
		m.choice("想看", true, false, func() { selected = 1 })
		m.choice("在看", false, false, func() { selected = 2 })
	}).note = "想看"
	actions.separator()
	actions.add("弹幕来源…", nil).note = "未关联条目"
	actions.command("合并到其他番剧…", true, func() { t.Error("disabled command ran") })
	items := actions.native(r.desk.desk)
	if len(items) != 4 || items[0].Badge != "想看" || items[1].Type != mygo.MenuItemSeparator ||
		!items[2].Disabled || items[2].Badge != "未关联条目" || items[2].Click != nil || !items[3].Disabled {
		t.Fatal("native menu lost its order, annotations or disabled state")
	}
	sub := items[0].Submenu
	if len(sub) != 2 || sub[0].Type != mygo.MenuItemRadio || !sub[0].Checked || sub[1].Checked {
		t.Fatal("native submenu lost its radio selection")
	}
	sub[1].Click(sub[1], nil)
	r.until("selected action", func() bool { return selected == 2 })
}
