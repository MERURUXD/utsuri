// Package mpv implements playback.Backend using the dynamically loaded client API.
package mpv

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"

	"utsuri/internal/domain"
)

const (
	formatString = 1
	formatFlag   = 3
	formatInt64  = 4
	formatDouble = 5
	formatMap    = 8
)

// The first eight bytes of a 64-bit mpv_node hold a tagged union.
// For maps, decode the borrowed list pointer before free_node_contents.
type node struct {
	Value  int64
	Format int32
	_      int32
}

type event struct {
	ID, Error int32
	Userdata  uint64
	Data      unsafe.Pointer
}

type property struct {
	Name   *byte
	Format int32
	Data   unsafe.Pointer
}

type endFile struct {
	Reason, Error int32
	ID, InsertID  int64
	Count         int32
}

type logMessage struct {
	Prefix, Level, Text *byte
	Severity            int32
}

type api struct {
	lib        uintptr
	version    func() uint32
	create     func() uintptr
	initialize func(uintptr) int32
	option     func(uintptr, string, string) int32
	command    func(uintptr, **byte, *node) int32
	async      func(uintptr, uint64, **byte) int32
	freeNode   func(*node)
	get        func(uintptr, string, int32, unsafe.Pointer) int32
	set        func(uintptr, string, string) int32
	observe    func(uintptr, uint64, string, int32) int32
	log        func(uintptr, string) int32
	wait       func(uintptr, float64) *event
	wake       func(uintptr)
	destroy    func(uintptr)
	free       func(*byte)
	message    func(int32) string

	renderCreate   func(*uintptr, uintptr, *renderParam) int32
	renderCallback func(uintptr, uintptr, uintptr)
	renderUpdate   func(uintptr) uint64
	renderDraw     func(uintptr, *renderParam) int32
	renderSwap     func(uintptr)
	renderFree     func(uintptr)
}

func setLocale(h uintptr, category int32) error {
	ptr, err := symbol(h, "setlocale")
	if err != nil {
		return err
	}
	var set func(int32, string) uintptr
	purego.RegisterFunc(&set, ptr)
	// Writing the locale is unsafe while other native threads read it, so leave
	// it alone when an earlier engine or the host already chose "C". The second
	// form queries without changing anything.
	var query func(int32, uintptr) *byte
	purego.RegisterFunc(&query, ptr)
	if cstring(query(category, 0)) == "C" {
		return nil
	}
	if set(category, "C") == 0 {
		return errors.New("cannot set LC_NUMERIC")
	}
	return nil
}

func candidates(path string) []string {
	exe, _ := os.Executable()
	return libraryPaths(path, exe, runtime.GOOS)
}

func libraryPaths(path, exe, platform string) []string {
	if path != "" {
		return []string{path}
	}
	var paths []string
	if v := os.Getenv("UTSURI_LIBMPV"); v != "" {
		paths = append(paths, v)
	}
	names := []string{"libmpv.so.2", "libmpv.so"}
	switch platform {
	case "darwin":
		names = []string{"libmpv.2.dylib", "libmpv.dylib"}
	case "windows":
		names = []string{"mpv-2.dll", "libmpv-2.dll", "mpv.dll"}
	}
	add := func(dir string) {
		for _, n := range names {
			paths = append(paths, filepath.Join(dir, n))
		}
	}
	if exe != "" {
		dir := filepath.Dir(exe)
		if platform == "darwin" && filepath.Base(dir) == "MacOS" && filepath.Base(filepath.Dir(dir)) == "Contents" {
			add(filepath.Join(dir, "..", "Resources", "playback"))
		}
		add(filepath.Join(dir, "..", "Frameworks"))
		add(dir)
	}
	if platform == "darwin" {
		add("/opt/homebrew/lib")
		add("/usr/local/lib")
	}
	return append(paths, names...)
}

func bind(path string) (a *api, err error) {
	if strings.ContainsRune(path, 0) {
		return nil, errors.New("invalid library path")
	}
	h, err := load(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("binding: %v", r)
		}
		if err != nil {
			// Only a library that was never used may go. mpv registers
			// Objective-C classes and leaves system threads behind, which crash
			// once its code is gone, so a bound library stays loaded.
			unload(h)
		}
	}()
	a = &api{lib: h}
	for name, dst := range map[string]any{
		"client_api_version": &a.version, "create": &a.create, "initialize": &a.initialize,
		"set_option_string": &a.option, "command_ret": &a.command, "command_async": &a.async, "free_node_contents": &a.freeNode,
		"get_property": &a.get, "set_property_string": &a.set, "observe_property": &a.observe,
		"request_log_messages": &a.log, "wait_event": &a.wait, "wakeup": &a.wake,
		"render_context_create": &a.renderCreate, "render_context_set_update_callback": &a.renderCallback,
		"render_context_update": &a.renderUpdate, "render_context_render": &a.renderDraw,
		"render_context_report_swap": &a.renderSwap, "render_context_free": &a.renderFree,
		"terminate_destroy": &a.destroy, "free": &a.free, "error_string": &a.message,
	} {
		ptr, e := symbol(h, "mpv_"+name)
		if e != nil || ptr == 0 {
			return nil, fmt.Errorf("missing mpv_%s: %v", name, e)
		}
		purego.RegisterFunc(dst, ptr)
	}
	if v := a.version(); v>>16 != 2 {
		return nil, fmt.Errorf("unsupported client API %d.%d", v>>16, v&65535)
	}
	return a, nil
}

func lookup(path string) (*api, string, error) {
	var failures []error
	for _, candidate := range candidates(path) {
		a, err := bind(candidate)
		if err == nil {
			return a, candidate, nil
		}
		failures = append(failures, fmt.Errorf("%s: %w", candidate, err))
	}
	return nil, "", domain.E(domain.CodeBackendUnavailable, "load library", errors.Join(failures...))
}

func cstring(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

func (b *Backend) check(code int32, op string) error {
	if code < 0 {
		return domain.E(domain.CodeOpenFailed, op, errors.New(b.a.message(code)))
	}
	return nil
}

func (b *Backend) setOption(name, value string) error {
	code := b.a.option(b.h, name, value)
	// A build without scripting omits these switches altogether. There is
	// then nothing to turn off. Still reject a failure to set a known one.
	const optionNotFound = -5 // MPV_ERROR_OPTION_NOT_FOUND
	if code == optionNotFound && value == "no" && (name == "osc" || name == "ytdl" || name == "load-scripts") {
		return nil
	}
	return b.check(code, name)
}

func vector(args []string) ([]*byte, error) {
	argv := make([]*byte, len(args)+1)
	for i, arg := range args {
		if strings.ContainsRune(arg, 0) {
			return nil, domain.E(domain.CodeInvalidArgument, args[0], nil)
		}
		argv[i] = &[]byte(arg + "\x00")[0]
	}
	return argv, nil
}

// commandAsync replies with a COMMAND_REPLY event carrying id.
func (b *Backend) commandAsync(id uint64, args ...string) error {
	argv, err := vector(args)
	if err != nil {
		return err
	}
	rc := b.a.async(b.h, id, &argv[0])
	runtime.KeepAlive(argv)
	return b.check(rc, args[0])
}

func (b *Backend) command(args ...string) (node, error) {
	argv, err := vector(args)
	if err != nil {
		return node{}, err
	}
	var result node
	rc := b.a.command(b.h, &argv[0], &result)
	runtime.KeepAlive(argv)
	if err := b.check(rc, args[0]); err != nil {
		return node{}, err
	}
	v := result
	if result.Format == formatMap {
		type list struct {
			Count  int32
			Values *node
			Keys   **byte
		}
		m := *(**list)(unsafe.Pointer(&result.Value))
		for i, key := range unsafe.Slice(m.Keys, m.Count) {
			if cstring(key) == "playlist_entry_id" {
				v = unsafe.Slice(m.Values, m.Count)[i]
				break
			}
		}
	}
	b.a.freeNode(&result)
	return v, nil
}

func (b *Backend) str(name string) string {
	var p *byte
	if b.a.get(b.h, name, formatString, unsafe.Pointer(&p)) < 0 {
		return ""
	}
	defer b.a.free(p)
	return cstring(p)
}

func (b *Backend) number(name string) float64 {
	var v float64
	b.a.get(b.h, name, formatDouble, unsafe.Pointer(&v))
	return v
}
