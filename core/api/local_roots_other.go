//go:build !windows

package api

import "os"

func discoverLocalDrives(_ map[byte]bool) []LocalFSRoot {
	roots := discoverAndroidQuickRoots("/storage/emulated/0", os.Getenv("ROCKPAN_ANDROID_DOWNLOADS_DIR"))
	if fi, err := os.Stat("/"); err == nil && fi.IsDir() {
		roots = append(roots, LocalFSRoot{
			Label:    "系统根目录 (/)",
			Path:     "/",
			Category: "drive",
		})
	}
	return roots
}
