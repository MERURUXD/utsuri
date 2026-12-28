//go:build !darwin

package main

import "github.com/egoist/mygo/ui"

// Engines have no surface here yet, so no picture comes.
func wrap(uintptr) ui.VideoPicture { return ui.VideoPicture{} }
