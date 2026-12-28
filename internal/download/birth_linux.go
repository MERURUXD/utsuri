package download

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func birth(f *os.File, _ *syscall.Stat_t) int64 {
	var s unix.Statx_t
	if unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &s) != nil {
		return 0
	}
	return s.Btime.Sec*1e9 + int64(s.Btime.Nsec)
}
