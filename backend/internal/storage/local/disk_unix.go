//go:build !windows

package local

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// diskFreeBytes 返回 path 所在文件系统的容量与可用空间（statfs）。
func diskFreeBytes(path string) (total int64, free int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, fmt.Errorf("读取磁盘容量: %w", err)
	}
	bsize := uint64(st.Bsize)
	return int64(uint64(st.Blocks) * bsize), int64(uint64(st.Bavail) * bsize), nil
}
