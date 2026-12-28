//go:build !darwin && !linux && !freebsd && !windows

package download

import "os"

func freeSpace(string) (uint64, error)  { return 0, os.ErrInvalid }
func identity(*os.File) (fileID, error) { return fileID{}, os.ErrInvalid }
