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
	w.SetSize(1240, 760, webview.HintNone)

	tray := attachDesktopTray(w)
	defer tray.Close()

	_ = w.Bind("__rockpanDesktopGetState", func() desktopShellState {
		return tray.State()
	})
	_ = w.Bind("__rockpanDesktopSetMiniMode", func(enable bool) desktopShellState {
		return tray.SetMiniMode(enable)
	})
	_ = w.Bind("__rockpanDesktopSetMinimizeToTray", func(enable bool) desktopShellState {
		return tray.SetMinimizeToTray(enable)
	})
	_ = w.Bind("__rockpanDesktopHideToTray", func() {
		tray.HideToTray()
	})
	_ = w.Bind("__rockpanDesktopQuit", func() {
		tray.RequestQuit()
	})

	w.Init(`window.RockPanDesktop = {
		getState: () => window.__rockpanDesktopGetState(),
		setMiniMode: (enable) => window.__rockpanDesktopSetMiniMode(Boolean(enable)),
		setMinimizeToTray: (enable) => window.__rockpanDesktopSetMinimizeToTray(Boolean(enable)),
		hideToTray: () => window.__rockpanDesktopHideToTray(),
		quit: () => window.__rockpanDesktopQuit()
	};`)

	w.Navigate(targetURL)
	w.Run()
	return nil
}
