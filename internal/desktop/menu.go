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
	value := func() string { return name(selected.Get()) }
	b := ui.Button("").Role(ui.RolePopUpButton).Value(value).Style(s.Justify(s.SpaceBetween))
	b.Children(func() {
		ui.Text(value).Style(cut, s.MinWidth(0))
		glyph(iconChevronDown, 14).Style(s.TextColor(muted))
	})
	return b.Menu(func(m *ui.Menu) {
		for _, v := range options() {
			m.Item(name(v)).Radio(v == selected.Peek()).OnClick(func() {
				if b.Valid() && selected.Peek() != v {
					selected.Set(v)
					b.SetChanged()
				}
			})
		}
	})
}
