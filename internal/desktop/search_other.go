//go:build !darwin

package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (*desk) nativeSearch(*ui.Signal[string], string, s.Attr) func() { return nil }
