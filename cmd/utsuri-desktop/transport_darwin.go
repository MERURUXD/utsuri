package main

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/egoist/mygo/ffi"
	"github.com/egoist/mygo/ui"

	"utsuri/internal/desktop"
	"utsuri/internal/playback"
)

// The C callback uses only integer arguments, in points and nanoseconds.
// No NSView or Go pointer crosses the bridge in an input event.
type barCallback func(int32, uint64, int64, int32, int32, int32, int32, uint64)

type barAPI struct {
	Create  func(window uintptr, send barCallback) uintptr         `ffi:"utsuri_bar_create_v2"`
	Display func(handle uintptr, state string) bool                `ffi:"utsuri_bar_display"`
	Popover func(handle uintptr, state string) bool                `ffi:"utsuri_bar_popover"`
	SetTime func(handle uintptr, position, duration, actual int64) `ffi:"utsuri_bar_time"`
	Focus   func(handle uintptr, action int32)                     `ffi:"utsuri_bar_focus"`
	Detach  func(handle uintptr)                                   `ffi:"utsuri_bar_detach"`
	Release func(handle uintptr)                                   `ffi:"utsuri_bar_release"`
}

type nativeBar struct {
	api    barAPI
	log    *slog.Logger
	handle uintptr
	send   func(desktop.BarEvent)
}

// FFI callback slots live for the process. Register once per main window,
// detach between players and clear the reference to the departed session.
func newTransport(w *windows) desktop.TransportFactory {
	lib := ffi.New("UtsuriTransport", nil)
	b := &nativeBar{log: w.log}
	return func(send func(desktop.BarEvent)) desktop.Transport {
		if b.handle == 0 {
			if err := lib.Bind(&b.api); err != nil {
				b.log.Warn("native playback bar unavailable", "error", err)
				return nil
			}
			b.handle = b.api.Create(w.main.NativeHandle(), b.event)
			if b.handle == 0 {
				b.log.Warn("could not attach native playback bar")
				return nil
			}
			w.main.OnClosed(func() {
				b.send = nil
				b.api.Release(b.handle)
				b.handle = 0
			})
		}
		b.send = send
		return b
	}
}

func (b *nativeBar) event(action int32, generation uint64, value int64, x, y, w, h int32, popover uint64) {
	if b.send != nil {
		b.send(desktop.BarEvent{
			Action: desktop.BarAction(action), Generation: playback.Generation(generation), Value: value,
			Frame: ui.Rect{X: float32(x), Y: float32(y), W: float32(w), H: float32(h)}, Popover: popover,
		})
	}
}

func (b *nativeBar) Display(v desktop.BarState) {
	if b.handle != 0 {
		data, err := json.Marshal(v)
		if err != nil || !b.api.Display(b.handle, string(data)) {
			b.log.Error("invalid playback bar state", "error", err)
		}
	}
}

func (b *nativeBar) Popover(v desktop.BarPopover) bool {
	if b.handle == 0 {
		return false
	}
	data, err := json.Marshal(v)
	if err != nil {
		b.log.Error("invalid playback popover state", "error", err)
		return false
	}
	return b.api.Popover(b.handle, string(data))
}

func (b *nativeBar) SetTime(position, duration, actual time.Duration) {
	if b.handle != 0 {
		b.api.SetTime(b.handle, int64(position), int64(duration), int64(actual))
	}
}

func (b *nativeBar) Focus(action desktop.BarAction) {
	if b.handle != 0 {
		b.api.Focus(b.handle, int32(action))
	}
}

func (b *nativeBar) Close() {
	b.send = nil
	if b.handle != 0 {
		b.api.Detach(b.handle)
	}
}
