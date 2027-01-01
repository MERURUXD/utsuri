package main

import (
	"math"

	"github.com/egoist/mygo/ffi"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop"
)

type yearAPI struct {
	Create  func(window uintptr, done func(int32)) uintptr                     `ffi:"utsuri_year_create"`
	Show    func(handle uintptr, x, y, w, h, first, last, selected int32) bool `ffi:"utsuri_year_show"`
	Close   func(handle uintptr)                                               `ffi:"utsuri_year_close"`
	Release func(handle uintptr)                                               `ffi:"utsuri_year_release"`
}

// Keep one callback slot for the window. A page being replaced can cancel
// its own picker, including a choice still queued for the next frame.
func newYearPicker(w *windows) desktop.YearPicker {
	var api yearAPI
	if err := ffi.New("UtsuriTransport", nil).Bind(&api); err != nil {
		return nil
	}
	var handle uintptr
	var pending *func(int)
	finish := func(year int32) {
		call := pending
		if call != nil {
			w.main.Update(func() {
				if pending == call {
					pending = nil
					(*call)(int(year))
				}
			})
		}
	}
	point := func(x float32) int32 { return int32(math.Round(float64(x))) }
	return func(r ui.Rect, first, last, selected int, done func(int)) func() {
		if handle == 0 {
			handle = api.Create(w.main.NativeHandle(), finish)
			if handle != 0 {
				w.main.OnClosed(func() {
					pending = nil
					api.Release(handle)
					handle = 0
				})
			}
		}
		pending = &done
		if handle == 0 || !api.Show(handle, point(r.X), point(r.Y), point(r.W), point(r.H), int32(first), int32(last), int32(selected)) {
			finish(0)
		}
		return func() {
			if pending == &done {
				pending = nil
				if handle != 0 {
					api.Close(handle)
				}
			}
		}
	}
}
