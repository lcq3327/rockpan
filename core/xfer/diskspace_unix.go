//go:build !windows

package xfer

import "golang.org/x/sys/unix"

func availableDiskSpace(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	// Bavail 可能因保留块或只读挂载为 0；Bsize 在极少数虚拟文件系统上可能非正数，须前置保护防止无符号溢出。
	if st.Bavail == 0 || st.Bsize <= 0 {
		return 0, nil
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
