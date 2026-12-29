//go:build !windows

package api

import (
	"errors"
	"runtime"
)

type otherWinFspOps struct{}

func defaultWinFspOps() WinFspOps {
	return otherWinFspOps{}
}

func (otherWinFspOps) OS() string {
	return runtime.GOOS
}

func (otherWinFspOps) Arch() string {
	return runtime.GOARCH
}

func (otherWinFspOps) HasWinget() bool {
	return false
}

func (otherWinFspOps) LaunchWingetInstall() error {
	return errors.New("WinFsp 一键安装仅支持 Windows 桌面端")
}

func (otherWinFspOps) LaunchMSIInstaller(_ string) error {
	return errors.New("WinFsp MSI 安装向导仅支持 Windows 桌面端")
}
