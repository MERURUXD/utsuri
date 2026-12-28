//go:build darwin || linux || freebsd

package download

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func freeSpace(dir string) (uint64, error) {
	var s unix.Statfs_t
	err := unix.Statfs(dir, &s)
	return uint64(s.Bavail) * uint64(s.Bsize), err
}

func identity(f *os.File) (fileID, error) {
	st, err := f.Stat()
	if err != nil {
		return fileID{}, err
	}
	s := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() && s.Nlink != 1 {
		return fileID{}, conflict()
	}
	return fileID{uint64(s.Ino), birth(f, s)}, nil
}
