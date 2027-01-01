package desktop

import (
	"slices"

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
