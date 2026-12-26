package mpv

import (
	"runtime"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// RunMain runs fn while the main thread serves AppKit, which mpv's own window
// requires on macOS. Call it from the main goroutine, after locking that
// goroutine to the main thread in an init function. A host with its own
// NSApplication must not use it.
func RunMain(fn func()) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		return err
	}
	app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
	app.Send(objc.RegisterName("setActivationPolicy:"), 0) // regular: Dock icon and key window
	// Launching may run queued work before the loop counts as running. A stop
	// request handled there would be lost, so finish launching first.
	app.Send(objc.RegisterName("finishLaunching"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer stopApp(app)
		fn()
	}()
	app.Send(objc.RegisterName("run"))
	<-done
	return nil
}

// stopApp ends -[NSApplication run]. The flag set by stop: is only examined
// after an event, so one must be posted.
func stopApp(app objc.ID) {
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	app.Send(objc.RegisterName("performSelectorOnMainThread:withObject:waitUntilDone:"), objc.RegisterName("stop:"), objc.ID(0), true)
	type point struct{ X, Y float64 }
	const applicationDefined = 15
	event := objc.Send[objc.ID](objc.ID(objc.GetClass("NSEvent")),
		objc.RegisterName("otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:"),
		uint(applicationDefined), point{}, uint(0), float64(0), 0, objc.ID(0), int16(0), 0, 0)
	app.Send(objc.RegisterName("postEvent:atStart:"), event, true)
}
