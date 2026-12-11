//go:build windows

package node

import (
	"syscall"

	"golang.org/x/sys/windows"
)

func diskFreeTotal(dir string) (free int64, total int64, err error) {
	ptr, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	var availBytes, totalBytes, freeBytes uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &availBytes, &totalBytes, &freeBytes); err != nil {
		return 0, 0, err
	}
	return int64(availBytes), int64(totalBytes), nil
}
