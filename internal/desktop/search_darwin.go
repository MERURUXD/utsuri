package desktop

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ffi"
	_ "github.com/egoist/mygo/native" // installs MyGo's platform view host
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type searchAPI struct {
	Lookup  func(uintptr) uintptr                                   `ffi:"utsuri_search_lookup"`
	Create  func(uintptr, func(uint64)) uintptr                     `ffi:"utsuri_search_create"`
	Mount   func(uintptr) uint64                                    `ffi:"utsuri_search_mount"`
	Sync    func(uintptr, uint64, string, string, bool, bool, bool) `ffi:"utsuri_search_sync"`
	Current func(uintptr, uint64) bool                              `ffi:"utsuri_search_current"`
	Text    func(uintptr) string                                    `ffi:"utsuri_search_text"`
	Focus   func(uintptr)                                           `ffi:"utsuri_search_focus"`
	Detach  func(uintptr, uint64)                                   `ffi:"utsuri_search_detach"`
}

var bindSearch = sync.OnceValue(func() *searchAPI {
	var api searchAPI
	if ffi.New("UtsuriTransport", nil).Bind(&api) != nil {
		return nil
	}
	return &api
})

type searchView uintptr

func (v searchView) NativeView() uintptr { return uintptr(v) }

// The host retains embedded NSViews and FFI retains callback slots. Reuse
// both across toolbar rebuilds, dropping the Go receiver on window close.
func (d *desk) windowSearch(w *mygo.Window, api *searchAPI) uintptr {
	window := w.NativeHandle()
	if window == 0 {
		return 0
	}
	if h := api.Lookup(window); h != 0 {
		return h
	}
	var h uintptr
	h = api.Create(window, func(revision uint64) {
		if d == nil || h == 0 {
			return
		}
		page := d.at.Peek().page
		d.c.Post(func() {
			if d == nil || !api.Current(h, revision) || d.at.Peek().page != page ||
				d.player.Peek() != nil || d.drop.Peek() || d.c.FocusInOverlay() {
				return
			}
			text := d.query
			if p := d.prefs.Peek(); page == pageExplore && p.Schedule && p.Explore {
				text = d.explore.text
			}
			text.Set(api.Text(h))
			d.searchChanged(text)
		})
	})
	if h == 0 {
		d = nil
		return 0
	}
	w.OnClosed(func() { d = nil })
	return h
}

func (d *desk) nativeSearch(text *ui.Signal[string], placeholder string, width s.Attr) func() {
	w := mygo.CurrentWindow()
	if w == nil {
		return nil
	}
	api := bindSearch()
	if api == nil {
		return nil
	}
	h := d.windowSearch(w, api)
	if h == 0 {
		return nil
	}
	mount := api.Mount(h)
	ui.OnCleanup(func() { api.Detach(h, mount) })
	field := ui.NativeViewAbove(searchView(h)).FocusRing(false).Style(width, s.MinWidth(150), s.Height(barHeight))
	type state struct {
		page          pageKind
		value         string
		covered, dark bool
	}
	ui.Watch(func() state {
		return state{d.at.Get().page, text.Get(), d.pageCovered(), d.barTheme().Dark}
	}, func(v, prev state) {
		// Typing the first character opens the library in place.
		reset := v.page != prev.page && !(v.page == pageLibrary && v.value != "")
		api.Sync(h, mount, placeholder, v.value, v.covered, v.dark, reset)
	})
	return func() {
		field.Focus()
		api.Focus(h)
	}
}
