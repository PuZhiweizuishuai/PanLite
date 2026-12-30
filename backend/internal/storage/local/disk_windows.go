//go:build windows

package local

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// diskFreeBytes 返回 path 所在卷的容量与可用空间（Windows GetDiskFreeSpaceEx）。
func diskFreeBytes(path string) (total int64, free int64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var freeAvailable, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvailable, &totalBytes, &totalFree); err != nil {
		return 0, 0, fmt.Errorf("读取磁盘容量: %w", err)
	}
	return int64(totalBytes), int64(freeAvailable), nil
}
