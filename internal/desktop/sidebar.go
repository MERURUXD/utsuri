package desktop

import (
	"runtime"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ffi"
	_ "github.com/egoist/mygo/native" // register the platform view host
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (d *desk) openSidebar(i int) {
	if i < 0 || i >= len(places) {
		return
	}
	r := route{page: places[i].page}
	if r.page == pageLibrary {
		if d.at.Peek().page == pageLibrary {
			d.query.Set("")
		}
		r.filter = d.filter
	}
	d.open(r)
}

type sidebarView uintptr

func (v sidebarView) NativeView() uintptr { return uintptr(v) }

type sidebarAPI struct {
	Lookup   func(uintptr) uintptr                                                            `ffi:"utsuri_sidebar_lookup"`
	Create   func(uintptr, func(int32, uint64)) uintptr                                       `ffi:"utsuri_sidebar_create"`
	Settings func(uintptr) uintptr                                                            `ffi:"utsuri_sidebar_settings"`
	Display  func(view uintptr, selected, active int32, words float64, dark bool, rgb uint32) `ffi:"utsuri_sidebar_display"`
	Current  func(uintptr, uint64) bool                                                       `ffi:"utsuri_sidebar_current"`
	Detach   func(uintptr)                                                                    `ffi:"utsuri_sidebar_detach"`
}

var bindSidebar = sync.OnceValue(func() *sidebarAPI {
	var api sidebarAPI
	if ffi.New("UtsuriTransport", nil).Bind(&api) != nil {
		return nil
	}
	return &api
})

// MyGo retains embedded views and FFI callback slots live for the process.
// Keep one pair of views per window and invalidate queued clicks on unmount.
func (d *desk) windowSidebar(w *mygo.Window, api *sidebarAPI) uintptr {
	window := w.NativeHandle()
	if window == 0 {
		return 0
	}
	if view := api.Lookup(window); view != 0 {
		return view
	}
	var view uintptr
	view = api.Create(window, func(i int32, generation uint64) {
		if d == nil || view == 0 {
			return
		}
		d.c.Post(func() {
			if d == nil || !api.Current(view, generation) {
				return
			}
			d.sidebarAction(int(i))
		})
	})
	if view == 0 {
		d = nil
		return 0
	}
	w.OnClosed(func() { d = nil })
	return view
}

func (d *desk) sidebarAction(i int) {
	if d.player.Peek() != nil || d.drop.Peek() || d.under.Peek() || d.c.FocusInOverlay() {
		return
	}
	if i == -1 {
		d.OpenSettings()
		return
	}
	d.openSidebar(i)
}

func (d *desk) nativeSidebar(at func() int, pad, words func() float32) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	w := mygo.CurrentWindow()
	if w == nil {
		return false
	}
	api := bindSidebar()
	if api == nil {
		return false
	}
	view := d.windowSidebar(w, api)
	if view == 0 {
		return false
	}
	settings := api.Settings(view)
	ui.OnCleanup(func() { api.Detach(view) })
	// Keep the title bar, the scan note and the draggable gap in MyGo.
	margin := func() s.Length { return s.Px(pad() - sidePad) }
	frame := s.Of(s.Position(s.Absolute), s.Left(margin), s.Right(margin), s.Invisible(d.pageCovered))
	ui.NativeViewAbove(sidebarView(view)).Style(frame, s.Top(firstGroup-2), s.Height(secondGroup-firstGroup+3*sideStep))
	ui.NativeViewAbove(sidebarView(settings)).Style(frame, s.Bottom(sidePad), s.Height(sideRow))
	ui.Effect(func() {
		active := 0
		if d.App.DownloadsAvailable() {
			active = d.downloads.list.Get().active
		}
		t := d.c.Theme()
		a := t.Accent
		api.Display(view, int32(at()), int32(active), float64(words()), t.Dark, uint32(a.R)<<16|uint32(a.G)<<8|uint32(a.B))
	})
	return true
}
