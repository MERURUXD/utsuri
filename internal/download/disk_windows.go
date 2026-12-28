package download

import (
	"os"

	"golang.org/x/sys/windows"
)

func freeSpace(dir string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64
	err = windows.GetDiskFreeSpaceEx(p, &free, nil, nil)
	return free, err
}

func identity(f *os.File) (fileID, error) {
	var s windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &s); err != nil {
		return fileID{}, err
	}
	if s.NumberOfLinks != 1 && s.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return fileID{}, conflict()
	}
	return fileID{uint64(s.FileIndexHigh)<<32 | uint64(s.FileIndexLow), s.CreationTime.Nanoseconds()}, nil
}
