//go:build !windows

package main

import "errors"

func runDesktopWebView(_, _ string, _ bool) error {
	return errors.New("桌面 WebView 壳当前切片仅启用 Windows 端，Linux 无头版请使用 rockpan-cli / rockpan-core")
}
