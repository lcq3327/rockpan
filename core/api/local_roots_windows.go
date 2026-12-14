//go:build windows

package api

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	winDriveRemovable = 2
	winDriveFixed     = 3
	winDriveRemote    = 4
	winDriveCDROM     = 5
	winDriveRAMDisk   = 6
)

var (
	localKernel32DLL   = syscall.NewLazyDLL("kernel32.dll")
	procGetLogicalDrv  = localKernel32DLL.NewProc("GetLogicalDrives")
	procGetDriveTypeW  = localKernel32DLL.NewProc("GetDriveTypeW")
	removableProbeWait = 150 * time.Millisecond
)

func discoverLocalDrives(excludeLetters map[byte]bool) []LocalFSRoot {
	maskRet, _, _ := procGetLogicalDrv.Call()
	mask := uint32(maskRet)
	if mask == 0 {
		return nil
	}

	roots := make([]LocalFSRoot, 0, 8)
	appendDriveOrder := make([]byte, 0, 26)
	for ch := byte('C'); ch <= 'Z'; ch++ {
		appendDriveOrder = append(appendDriveOrder, ch)
	}
	for ch := byte('A'); ch <= 'B'; ch++ {
		appendDriveOrder = append(appendDriveOrder, ch)
	}

	for _, ch := range appendDriveOrder {
		bit := uint32(1) << (ch - 'A')
		if mask&bit == 0 {
			continue
		}
		if excludeLetters != nil && excludeLetters[ch] {
			continue
		}

		drivePath := string(ch) + `:\`
		rootPtr, err := syscall.UTF16PtrFromString(drivePath)
		if err != nil {
			continue
		}
		dtRet, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rootPtr)))
		dt := uint32(dtRet)

		switch dt {
		case winDriveFixed, winDriveRAMDisk:
			roots = append(roots, LocalFSRoot{
				Label:    "本地磁盘 (" + string(ch) + ":)",
				Path:     drivePath,
				Category: "drive",
			})
		case winDriveRemovable:
			if ch == 'A' || ch == 'B' {
				continue
			}
			if probeDirReadyWithTimeout(drivePath, removableProbeWait) {
				roots = append(roots, LocalFSRoot{
					Label:    "可移动磁盘 (" + string(ch) + ":)",
					Path:     drivePath,
					Category: "drive",
				})
			}
		case winDriveRemote, winDriveCDROM:
			// 跳过网络/WebDAV 映射盘与光驱，防止无盘或离线网络卷拖慢整机目录选择器。
			continue
		default:
			continue
		}
	}
	return roots
}

func probeDirReadyWithTimeout(dirPath string, timeout time.Duration) bool {
	done := make(chan bool, 1)
	go func() {
		fi, err := os.Stat(dirPath)
		done <- (err == nil && fi.IsDir())
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ok := <-done:
		return ok
	case <-timer.C:
		return false
	}
}
