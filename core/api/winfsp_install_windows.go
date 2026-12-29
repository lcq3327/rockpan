//go:build windows

package api

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

type windowsWinFspOps struct{}

func defaultWinFspOps() WinFspOps {
	return windowsWinFspOps{}
}

func (windowsWinFspOps) OS() string {
	return runtime.GOOS
}

func (windowsWinFspOps) Arch() string {
	return runtime.GOARCH
}

func (windowsWinFspOps) HasWinget() bool {
	_, err := exec.LookPath("winget.exe")
	return err == nil
}

func (windowsWinFspOps) LaunchWingetInstall() error {
	verbPtr, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	exePtr, err := syscall.UTF16PtrFromString("powershell.exe")
	if err != nil {
		return err
	}
	psCmd := "Write-Host '正在通过 WinGet 安装 WinFsp 挂载驱动，请在弹出的系统确认窗口中允许安装...' -ForegroundColor Cyan; " +
		winfspWingetCommand + "; " +
		"if ($LASTEXITCODE -eq 0) { Write-Host '`nWinFsp 安装完成！请返回 RockPan 点击「我已完成安装，重新检测」。' -ForegroundColor Green } " +
		"else { Write-Host \"`nWinFsp 安装未完成（退出码：$LASTEXITCODE），也可尝试在向导中改用官方 MSI 安装包。\" -ForegroundColor Yellow }; " +
		"Read-Host '按回车键关闭此窗口'"
	args := fmt.Sprintf(`-NoProfile -ExecutionPolicy Bypass -Command "%s"`, strings.ReplaceAll(psCmd, `"`, `\"`))
	argsPtr, err := syscall.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(exePtr)),
		uintptr(unsafe.Pointer(argsPtr)),
		0,
		swShowNormalArg,
	)
	if ret <= 32 {
		if callErr != nil && !errors.Is(callErr, syscall.Errno(0)) {
			return fmt.Errorf("启动 WinGet 安装窗口失败 (code=%d): %w", ret, callErr)
		}
		return fmt.Errorf("启动 WinGet 安装窗口失败 (code=%d)", ret)
	}
	return nil
}

func (windowsWinFspOps) LaunchMSIInstaller(msiPath string) error {
	clean := strings.TrimSpace(msiPath)
	if clean == "" {
		return errors.New("MSI 安装包路径为空")
	}
	if !strings.EqualFold(filepath.Ext(clean), ".msi") {
		return errors.New("仅允许启动 .msi 官方安装程序")
	}
	absPath, err := filepath.Abs(clean)
	if err != nil {
		return fmt.Errorf("解析 MSI 路径失败: %w", err)
	}
	fi, err := os.Stat(absPath)
	if err != nil || fi.IsDir() {
		return errors.New("未找到待启动的 MSI 安装包文件")
	}

	verbPtr, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	exePtr, err := syscall.UTF16PtrFromString("msiexec.exe")
	if err != nil {
		return err
	}
	argsPtr, err := syscall.UTF16PtrFromString(fmt.Sprintf(`/i "%s"`, absPath))
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(exePtr)),
		uintptr(unsafe.Pointer(argsPtr)),
		0,
		swShowNormalArg,
	)
	if ret <= 32 {
		if callErr != nil && !errors.Is(callErr, syscall.Errno(0)) {
			return fmt.Errorf("启动 Windows Installer 失败 (code=%d): %w", ret, callErr)
		}
		return fmt.Errorf("启动 Windows Installer 失败 (code=%d)", ret)
	}
	return nil
}
