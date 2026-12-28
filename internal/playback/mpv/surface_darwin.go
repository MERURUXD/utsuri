package mpv

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The library's render API draws with OpenGL. Its target here is a texture on
// an IOSurface, which Metal can sample in place, so pixels never leave the GPU.

// Enough buffers that none is drawn into while the host's GPU may still read it.
const ringSize = 5

const (
	glTextureRectangle = 0x84F5
	glFramebuffer      = 0x8D40
	glColorAttachment0 = 0x8CE0
	glFramebufferOK    = 0x8CD5
	glRGBA8            = 0x8058
	glBGRA             = 0x80E1
	glUint8888Rev      = 0x8367
	pixelBGRA          = 0x42475241 // 'BGRA'
	utf8Encoding       = 0x08000100
)

type gpu struct {
	choosePixelFormat  func(*int32, *uintptr, *int32) int32
	destroyPixelFormat func(uintptr) int32
	createContext      func(uintptr, uintptr, *uintptr) int32
	destroyContext     func(uintptr) int32
	setCurrent         func(uintptr) int32
	texImage           func(ctx uintptr, target, internal uint32, w, h int32, format, kind uint32, surface uintptr, plane uint32) int32

	genTextures     func(int32, *uint32)
	deleteTextures  func(int32, *uint32)
	bindTexture     func(uint32, uint32)
	genFramebuffers func(int32, *uint32)
	deleteFBs       func(int32, *uint32)
	bindFramebuffer func(uint32, uint32)
	attach          func(target, attachment, texTarget, texture uint32, level int32)
	fbStatus        func(uint32) uint32
	flush           func()

	bufferCreate  func(alloc uintptr, w, h uint, format uint32, attrs uintptr, out *uintptr) int32
	bufferSurface func(uintptr) uintptr
	release       func(uintptr)
	stringNew     func(uintptr, string, uint32) uintptr
	dictNew       func(alloc uintptr, keys, values *uintptr, n int, kcb, vcb uintptr) uintptr
	kcb, vcb      uintptr
	trueValue     uintptr
	framework     uintptr // where the player's function lookups go
}

var loadGPU = sync.OnceValues(func() (g *gpu, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("graphics binding: %v", r)
		}
	}()
	open := func(name string) uintptr {
		h, e := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if e != nil {
			panic(e)
		}
		return h
	}
	gl, cv, cf := open("OpenGL"), open("CoreVideo"), open("CoreFoundation")
	g = &gpu{framework: gl}
	for name, f := range map[string]any{
		"CGLChoosePixelFormat": &g.choosePixelFormat, "CGLDestroyPixelFormat": &g.destroyPixelFormat,
		"CGLCreateContext": &g.createContext, "CGLDestroyContext": &g.destroyContext,
		"CGLSetCurrentContext": &g.setCurrent, "CGLTexImageIOSurface2D": &g.texImage,
		"glGenTextures": &g.genTextures, "glDeleteTextures": &g.deleteTextures, "glBindTexture": &g.bindTexture,
		"glGenFramebuffers": &g.genFramebuffers, "glDeleteFramebuffers": &g.deleteFBs,
		"glBindFramebuffer": &g.bindFramebuffer, "glFramebufferTexture2D": &g.attach,
		"glCheckFramebufferStatus": &g.fbStatus, "glFlush": &g.flush,
	} {
		purego.RegisterLibFunc(f, gl, name)
	}
	purego.RegisterLibFunc(&g.bufferCreate, cv, "CVPixelBufferCreate")
	purego.RegisterLibFunc(&g.bufferSurface, cv, "CVPixelBufferGetIOSurface")
	purego.RegisterLibFunc(&g.release, cf, "CFRelease")
	purego.RegisterLibFunc(&g.stringNew, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&g.dictNew, cf, "CFDictionaryCreate")
	address := func(name string) uintptr {
		p, e := purego.Dlsym(cf, name)
		if e != nil {
			panic(e)
		}
		return p
	}
	g.kcb, g.vcb = address("kCFTypeDictionaryKeyCallBacks"), address("kCFTypeDictionaryValueCallBacks")
	yes := address("kCFBooleanTrue") // the address of a variable holding the reference
	g.trueValue = **(**uintptr)(unsafe.Pointer(&yes))
	return g, nil
})

// Callbacks are never freed, so there is one of each kind for the process,
// routed by an id rather than a Go pointer.
var (
	surfaces      sync.Map // uintptr -> *Surface
	surfaceID     atomic.Uintptr
	updateCB      = sync.OnceValue(func() uintptr { return purego.NewCallback(surfaceUpdate) })
	procAddressCB = sync.OnceValue(func() uintptr { return purego.NewCallback(procAddress) })
)

// surfaceUpdate runs on the player's threads, which must not call back into it.
func surfaceUpdate(id uintptr) uintptr {
	if s, ok := surfaces.Load(id); ok {
		s.(*Surface).notify()
	}
	return 0
}

func procAddress(framework uintptr, name *byte) uintptr {
	p, _ := purego.Dlsym(framework, cstring(name))
	return p
}

type target struct {
	buffer       uintptr
	texture, fbo uint32
}

type renderer struct {
	b       *Backend
	s       *Surface
	g       *gpu
	id      uintptr
	context uintptr
	render  uintptr
	ring    []target
	next    int
	w, h    int
}

// startSurface makes the render context before any file opens, since a file
// opened without one plays without video.
func (b *Backend) startSurface() error {
	g, err := loadGPU()
	if err != nil {
		return err
	}
	r := &renderer{b: b, s: newSurface(), g: g, id: surfaceID.Add(1)}
	started := make(chan error, 1)
	go r.run(started)
	if err = <-started; err != nil {
		<-r.s.done
		return err
	}
	b.surface = r.s
	return nil
}

// run owns the OpenGL context, which is current on one thread at a time.
func (r *renderer) run(started chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(r.s.done)
	defer r.close()
	if err := r.open(); err != nil {
		started <- err
		return
	}
	started <- nil
	for {
		select {
		case <-r.s.stop:
			return
		case <-r.s.kick:
			fresh := r.b.a.renderUpdate(r.render)&updateFrame != 0
			w, h := r.s.wanted()
			if resized := w != r.w || h != r.h; !fresh && !resized {
				continue
			} else if resized {
				if err := r.resize(w, h); err != nil {
					if log := r.b.options.LogFunc; log != nil {
						log("surface: " + err.Error())
					}
					continue
				}
			}
			r.draw()
		}
	}
}

func (r *renderer) open() error {
	g := r.g
	const (
		profile, core32    = 99, 0x3200
		accelerated        = 73
		allowOffline       = 96
		automaticSwitching = 101
	)
	var format uintptr
	var n int32
	attributes := []int32{profile, core32, accelerated, allowOffline, automaticSwitching, 0}
	if rc := g.choosePixelFormat(&attributes[0], &format, &n); rc != 0 || format == 0 {
		return fmt.Errorf("no OpenGL pixel format (%d)", rc)
	}
	rc := g.createContext(format, 0, &r.context)
	g.destroyPixelFormat(format)
	if rc != 0 {
		return fmt.Errorf("no OpenGL context (%d)", rc)
	}
	g.setCurrent(r.context)
	init := struct{ get, ctx uintptr }{procAddressCB(), g.framework}
	kind := []byte("opengl\x00")
	params := []renderParam{
		{Kind: paramAPIType, Data: unsafe.Pointer(&kind[0])},
		{Kind: paramGLInit, Data: unsafe.Pointer(&init)},
		{},
	}
	code := r.b.a.renderCreate(&r.render, r.b.h, &params[0])
	runtime.KeepAlive(kind)
	if err := r.b.check(code, "render context"); err != nil {
		return err
	}
	surfaces.Store(r.id, r.s)
	r.b.a.renderCallback(r.render, updateCB(), r.id)
	return nil
}

func (r *renderer) resize(w, h int) error {
	ring := make([]target, 0, ringSize)
	for range ringSize {
		t, err := r.g.newTarget(r.context, w, h)
		if err != nil {
			r.g.free(ring)
			return err
		}
		ring = append(ring, t)
	}
	// The host retains the buffers it still shows, but must not take one now.
	r.s.withdraw()
	r.g.free(r.ring)
	r.ring, r.next, r.w, r.h = ring, 0, w, h
	return nil
}

func (r *renderer) draw() {
	t := r.ring[r.next]
	r.next = (r.next + 1) % len(r.ring)
	fbo := struct{ fbo, w, h, format int32 }{int32(t.fbo), int32(r.w), int32(r.h), glRGBA8}
	var flip, block int32
	params := []renderParam{
		{Kind: paramGLFBO, Data: unsafe.Pointer(&fbo)},
		{Kind: paramFlipY, Data: unsafe.Pointer(&flip)},
		// The host's display paces pictures. Waiting here would stall a locked screen.
		{Kind: paramBlock, Data: unsafe.Pointer(&block)},
		{},
	}
	if r.b.a.renderDraw(r.render, &params[0]) < 0 {
		return
	}
	r.g.flush()
	r.b.a.renderSwap(r.render)
	r.s.publish(Picture{Buffer: t.buffer, Width: r.w, Height: r.h})
}

func (r *renderer) close() {
	surfaces.Delete(r.id)
	r.s.retire()
	if r.render != 0 {
		r.b.a.renderCallback(r.render, 0, 0)
		r.b.a.renderFree(r.render)
	}
	if r.context != 0 {
		r.g.free(r.ring)
		r.g.setCurrent(0)
		r.g.destroyContext(r.context)
	}
}

func (g *gpu) newTarget(context uintptr, w, h int) (t target, err error) {
	str := func(v string) uintptr { return g.stringNew(0, v, utf8Encoding) }
	keys := []uintptr{str("IOSurfaceProperties"), str("MetalCompatibility"), str("OpenGLCompatibility")}
	empty := g.dictNew(0, nil, nil, 0, g.kcb, g.vcb)
	values := []uintptr{empty, g.trueValue, g.trueValue}
	attrs := g.dictNew(0, &keys[0], &values[0], len(keys), g.kcb, g.vcb)
	rc := g.bufferCreate(0, uint(w), uint(h), pixelBGRA, attrs, &t.buffer)
	for _, v := range append(keys, empty, attrs) {
		g.release(v)
	}
	if rc != 0 || t.buffer == 0 {
		return target{}, fmt.Errorf("pixel buffer %dx%d (%d)", w, h, rc)
	}
	g.genTextures(1, &t.texture)
	g.bindTexture(glTextureRectangle, t.texture)
	if rc = g.texImage(context, glTextureRectangle, glRGBA8, int32(w), int32(h), glBGRA, glUint8888Rev, g.bufferSurface(t.buffer), 0); rc != 0 {
		g.free([]target{t})
		return target{}, fmt.Errorf("IOSurface texture (%d)", rc)
	}
	g.genFramebuffers(1, &t.fbo)
	g.bindFramebuffer(glFramebuffer, t.fbo)
	g.attach(glFramebuffer, glColorAttachment0, glTextureRectangle, t.texture, 0)
	status := g.fbStatus(glFramebuffer)
	g.bindFramebuffer(glFramebuffer, 0)
	if status != glFramebufferOK {
		g.free([]target{t})
		return target{}, errors.New("incomplete framebuffer")
	}
	return t, nil
}

func (g *gpu) free(ring []target) {
	for _, t := range ring {
		if t.fbo != 0 {
			g.deleteFBs(1, &t.fbo)
		}
		if t.texture != 0 {
			g.deleteTextures(1, &t.texture)
		}
		if t.buffer != 0 {
			g.release(t.buffer)
		}
	}
}
