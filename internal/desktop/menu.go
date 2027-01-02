package desktop

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type presentMenu func([]*mygo.MenuItem)

// Element.Menu covers ordinary commands. Versions need the native second
// line, and playback needs to know when even a cancelled menu closes.
func (d *desk) popupButton(b ui.Element, prepare func(presentMenu)) *ui.Signal[bool] {
	open, _ := d.popupAt(b, b.Bounds, prepare)
	return open
}

// For an AppKit button its frame comes from the native event. A focus
// target in the window still owns the key that dismissed the menu.
func (d *desk) popupAt(b ui.Element, bounds func() ui.Rect, prepare func(presentMenu)) (*ui.Signal[bool], func()) {
	open := ui.NewSignal(false)
	var dismissed time.Time
	show := func(items []*mygo.MenuItem) {
		if !b.Focused() || open.Peek() || len(items) == 0 {
			return
		}
		open.Set(true)
		r := bounds()
		d.PopupMenu(items, ui.Point{X: r.X, Y: r.Y + r.H}, func() {
			dismissed = d.c.Now()
			open.Set(false)
		})
	}
	press := func() {
		if !open.Peek() {
			b.Focus(ui.FocusOptions{PreventScroll: true})
			prepare(show)
		}
	}
	b.Role(ui.RoleMenuButton).HasPopup(ui.PopupMenu).Expanded(open).OnClick(press).OnKey(func(k ui.KeyEvent) bool {
		// Window shortcuts must not also act on keys sent to the menu.
		if open.Peek() {
			return true
		}
		// With accessibility input, AppKit can end tracking just before
		// delivery of Escape to the focused button. Consume that key once.
		last := dismissed
		dismissed = time.Time{}
		if k.Key == ui.KeyEscape && k.Mods == 0 && !last.IsZero() && d.c.Now().Sub(last) < 100*time.Millisecond {
			return true
		}
		if k.Mods != 0 || (k.Key != ui.KeyDown && k.Key != ui.KeyUp) {
			return false
		}
		press()
		return true
	})
	return open, press
}

func (d *desk) menuItem(label string, action func()) *mygo.MenuItem {
	return &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) { d.c.Post(action) }}
}

func (d *desk) radioItem(label string, on bool, action func()) *mygo.MenuItem {
	item := d.menuItem(label, action)
	item.Type, item.Checked = mygo.MenuItemRadio, on
	return item
}

func (p *player) choiceMenu(b ui.Element, prepare func(presentMenu)) {
	open := p.popupButton(b, prepare)
	b.TooltipPlacement(aboveTimeline).Style(s.When(open.Get, s.Background(picked)))
	p.keepWhileOpen(open)
}

func (p *player) keepWhileOpen(open *ui.Signal[bool]) {
	ui.Watch(open.Get, func(on, was bool) {
		if on != was && !p.leaving {
			p.keep(on)
		}
	})
}

// The system tracks a popup outside the window, where the window's
// tooltip manager cannot tell that its trigger is in use.
func (p *player) menuTip(b ui.Element, label string) ui.Element {
	ui.TooltipBase(b, label, func(tip ui.Element) {
		tip.Hidden(func() bool { return p.hold.Get() > 0 })
	})
	return b
}

// selectMenu reads the options when opened. A different release group,
// for example, can change both the available resolutions and languages.
func selectMenu(selected *ui.Signal[string], options func() []string, name func(string) string) ui.Element {
	return valueMenu(selected, options, name, selected.Set)
}

// The caption and the checkmark follow the accepted value. Choosing an
// option can fail, in which case the same option must still be selectable.
func valueMenu(selected ui.Reader[string], options func() []string, name func(string) string, choose func(string)) ui.Element {
	value := func() string { return name(selected.Get()) }
	b := ui.ButtonBase().Role(ui.RolePopUpButton).Value(value).Style(
		s.Height(26), s.MinWidth(76), s.Justify(s.SpaceBetween), s.Padding(0, 7, 0, 10), s.Gap(7),
		s.FontSize(13), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(ink),
		s.Radius(7), s.Background(picked), fadeColors, s.Hover(s.Background(raisedUp)), s.Pressed(s.Background(washDown)))
	b.Children(func() {
		ui.Text(value).Style(cut, s.MinWidth(0))
		glyph(iconChevronDown, 12).Style(s.TextColor(soft), s.NoShrink(true))
	})
	return b.Menu(func(m *ui.Menu) {
		current := selected.Peek()
		for _, v := range options() {
			m.Item(name(v)).Radio(v == current).OnClick(func() {
				if !b.Valid() || selected.Peek() == v {
					return
				}
				choose(v)
				if b.Valid() && selected.Peek() == v {
					b.SetChanged()
				}
			})
		}
	})
}

// The same actions appear on a card's context menu and its AppKit button.
// Build a fresh snapshot on each press so both use the current selection.
type actionMenu []actionEntry

type actionEntry struct {
	label, note       string
	run               func()
	kind              mygo.MenuItemType
	disabled, checked bool
	children          actionMenu
}

func (m *actionMenu) add(label string, run func()) *actionEntry {
	*m = append(*m, actionEntry{label: label, run: run, disabled: run == nil})
	return &(*m)[len(*m)-1]
}

func (m *actionMenu) command(label string, disabled bool, run func()) {
	m.add(label, run).disabled = disabled
}

func (m *actionMenu) choice(label string, checked, disabled bool, run func()) {
	a := m.add(label, run)
	a.kind, a.checked, a.disabled = mygo.MenuItemRadio, checked, disabled
}

func (m *actionMenu) checkbox(label string, checked bool, run func()) {
	a := m.add(label, run)
	a.kind, a.checked = mygo.MenuItemCheckbox, checked
}

func (m *actionMenu) separator() { *m = append(*m, actionEntry{}) }

func (m *actionMenu) submenu(label string, build func(*actionMenu)) *actionEntry {
	a := m.add(label, nil)
	build(&a.children)
	a.disabled = len(a.children) == 0
	return a
}

func (m actionMenu) appendTo(menu *ui.Menu) {
	for _, a := range m {
		if a.label == "" {
			menu.Separator()
			continue
		}
		if len(a.children) > 0 {
			menu.Submenu(a.label, a.children.appendTo).Trailing(a.note)
			continue
		}
		item := menu.Item(a.label).Disabled(a.disabled).Trailing(a.note)
		if a.kind == mygo.MenuItemRadio {
			item.Radio(a.checked)
		} else if a.kind == mygo.MenuItemCheckbox {
			item.Checked(a.checked)
		}
		if a.run != nil {
			item.OnClick(a.run)
		}
	}
}

func (m actionMenu) native(d *desk) []*mygo.MenuItem {
	items := make([]*mygo.MenuItem, 0, len(m))
	for _, a := range m {
		var item *mygo.MenuItem
		switch {
		case a.label == "":
			item = mygo.Separator()
		case len(a.children) > 0:
			item = &mygo.MenuItem{Label: a.label, Submenu: a.children.native(d)}
		case a.kind == mygo.MenuItemRadio:
			item = d.radioItem(a.label, a.checked, a.run)
		case a.kind == mygo.MenuItemCheckbox:
			item = d.menuItem(a.label, a.run)
			item.Type, item.Checked = mygo.MenuItemCheckbox, a.checked
		case a.run == nil:
			item = &mygo.MenuItem{Label: a.label}
		default:
			item = d.menuItem(a.label, a.run)
		}
		item.Disabled, item.Badge = a.disabled, a.note
		items = append(items, item)
	}
	return items
}

func (d *desk) heroMenu(label string, icon *mark, build func(*actionMenu)) ui.Element {
	if d.PopupMenu == nil || !systemControlsAvailable() {
		return heroIcon(label, icon, nil).Menu(func(menu *ui.Menu) {
			var actions actionMenu
			build(&actions)
			actions.appendTo(menu)
		})
	}
	// AppKit receives the click. Route it through the same anchor as keyboard input.
	var press func()
	b := heroIcon(label, icon, func() { press() }).Label(label)
	_, press = d.popupAt(b, b.Bounds, func(show presentMenu) {
		var actions actionMenu
		build(&actions)
		show(actions.native(d))
	})
	return b
}
