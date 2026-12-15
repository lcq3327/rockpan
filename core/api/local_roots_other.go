//go:build !windows

package api

import "os"

func discoverLocalDrives(_ map[byte]bool) []LocalFSRoot {
	roots := make([]LocalFSRoot, 0, 2)
	candidates := []struct {
		label string
		path  string
	}{
		{"系统根目录 (/)", "/"},
		{"共享存储 (/storage/emulated/0)", "/storage/emulated/0"},
	}
	for _, item := range candidates {
		if fi, err := os.Stat(item.path); err == nil && fi.IsDir() {
			roots = append(roots, LocalFSRoot{
				Label:    item.label,
				Path:     item.path,
				Category: "drive",
			})
		}
	}
	return roots
}
