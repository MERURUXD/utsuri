//go:build !windows

package mpv

import (
	"runtime"

	"github.com/ebitengine/purego"
)

func load(path string) (uintptr, error) {
	return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
}

func unload(h uintptr) error                         { return purego.Dlclose(h) }
func symbol(h uintptr, name string) (uintptr, error) { return purego.Dlsym(h, name) }
func numericLocale() error {
	n := int32(1)
	if runtime.GOOS == "darwin" {
		n = 4
	}
	return setLocale(purego.RTLD_DEFAULT, n)
}
