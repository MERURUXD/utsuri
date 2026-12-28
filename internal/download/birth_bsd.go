//go:build darwin || freebsd

package download

import (
	"os"
	"syscall"
)

func birth(_ *os.File, s *syscall.Stat_t) int64 { return s.Birthtimespec.Nano() }
