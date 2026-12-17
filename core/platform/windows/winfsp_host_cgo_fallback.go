//go:build windows && cgo && !winfsp

package windows

import (
	"context"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
)

// winfspCompiledIn 返回当前二进制是否已真正编入 WinFsp 运行后端（当前为 cgo 无 SDK 桩构建）。
func winfspCompiledIn() bool {
	return false
}

// startWinFspMount 在未启用 `-tags winfsp`（构建机无 WinFsp C SDK 头文件）的 cgo 构建下返回可识别错误，
// 由 Manager.Mount 在 auto 模式下无缝回退至内置 DAV Class 2 + WNet 盘符后端。
func startWinFspMount(_ context.Context, _ string, _ platform.MountRequest) (func() error, error) {
	if ok, _ := detectWinFsp(); !ok {
		return nil, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"windows",
			"mount_winfsp",
			"winfsp_not_installed",
			"当前系统未安装 WinFsp 驱动，已自动使用内置 WebDAV 盘符后端",
			nil,
		)
	}
	return nil, errs.WrapWithDetail(
		errs.ErrNotSupported,
		"windows",
		"mount_winfsp",
		"winfsp_sdk_tag_disabled",
		"当前桌面二进制未开启 -tags winfsp 编译，自动回退内置 WebDAV 盘符后端",
		nil,
	)
}
