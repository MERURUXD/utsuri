//go:build !darwin

package mpv

// RunMain runs fn. Only macOS needs the main thread for mpv's own window.
func RunMain(fn func()) error {
	fn()
	return nil
}
