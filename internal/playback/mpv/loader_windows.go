package mpv

import "syscall"

func load(path string) (uintptr, error) { h, e := syscall.LoadLibrary(path); return uintptr(h), e }
func unload(h uintptr) error            { return syscall.FreeLibrary(syscall.Handle(h)) }
func symbol(h uintptr, name string) (uintptr, error) {
	return syscall.GetProcAddress(syscall.Handle(h), name)
}

func numericLocale() error {
	h, err := load("ucrtbase.dll")
	if err != nil {
		return err
	}
	defer unload(h)
	return setLocale(h, 4)
}
