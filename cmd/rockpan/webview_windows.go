//go:build windows

package main

import (
	"errors"

	webview "github.com/webview/webview_go"
)

func runDesktopWebView(title, targetURL string) error {
	w := webview.New(false)
	if w == nil {
		return errors.New("无法初始化 Windows WebView2 运行时窗口，请确认系统已安装 Microsoft Edge WebView2 Runtime")
	}
	defer w.Destroy()
	w.SetTitle(title)
	w.SetSize(1120, 740, webview.HintNone)
	w.Navigate(targetURL)
	w.Run()
	return nil
}
