package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (d *desk) searchChanged(text *ui.Signal[string]) {
	if text == d.query {
		if text.Peek() != "" && d.at.Peek().page != pageLibrary {
			d.open(route{page: pageLibrary})
		}
	} else if text.Peek() == "" {
		d.explore.seek("")
	}
}

func (d *desk) mountSearch(text *ui.Signal[string], placeholder string, width s.Attr) {
	focus := d.nativeSearch(text, placeholder, width)
	if focus == nil {
		focus = d.fallbackSearch(text, placeholder, width)
	}
	// DynamicOn may mount the replacement before disposing the old field.
	ui.OnCleanup(func() { focus = nil })
	d.find = func() {
		if focus != nil && d.player.Peek() == nil && !d.drop.Peek() && !d.c.FocusInOverlay() {
			focus()
		}
	}
}

func (d *desk) fallbackSearch(text *ui.Signal[string], placeholder string, width s.Attr) func() {
	var in ui.Element
	change := func() { d.searchChanged(text) }
	clear := func() {
		text.Set("")
		change()
		in.Focus()
	}
	searchBox().Style(width).Children(func() {
		glyph(iconSearch, 16).Style(s.TextColor(soft))
		f := ui.TextInputBase(text).Placeholder(placeholder).OnChange(change)
		f.Label("搜索").Ref(&in).FocusRing(false).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(ink), s.PlaceholderColor(soft), s.Height(barHeight))
		f.OnKey(func(e ui.KeyEvent) bool {
			if e.Key == ui.KeyEscape && text.Peek() != "" {
				clear()
				return true
			}
			return false
		})
		ui.Show(func() bool { return text.Get() != "" }, func() {
			iconButton("清除搜索", iconClose, 24, clear)
		})
	})
	return func() { in.Focus() }
}
