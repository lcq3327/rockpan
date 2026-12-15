//go:build windows

package api

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

var (
	shell32DLL      = syscall.NewLazyDLL("shell32.dll")
	procShellExecW  = shell32DLL.NewProc("ShellExecuteW")
	swShowNormalArg = uintptr(1)
)

func defaultOpenBrowser(targetURL string) error {
	clean := strings.TrimSpace(targetURL)
	if !strings.HasPrefix(clean, "https://") {
		return errors.New("仅允许在系统浏览器打开 https:// 认证链接")
	}
	verbPtr, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	urlPtr, err := syscall.UTF16PtrFromString(clean)
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(urlPtr)),
		0,
		0,
		swShowNormalArg,
	)
	if ret <= 32 {
		if callErr != nil && !errors.Is(callErr, syscall.Errno(0)) {
			return fmt.Errorf("ShellExecuteW 启动浏览器失败 (code=%d): %w", ret, callErr)
		}
		return fmt.Errorf("ShellExecuteW 启动浏览器失败 (code=%d)", ret)
	}
	return nil
}
