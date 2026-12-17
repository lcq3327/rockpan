//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"

	webview "github.com/webview/webview_go"
)

// hideWindowCaptionTextAndIcon 通过 uxtheme SetWindowThemeAttribute 隐藏原生顶栏标题与图标，
// 同时完整保留原生窗口边框、拖拽与最小化/最大化/关闭按钮。
func hideWindowCaptionTextAndIcon(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	uxtheme := syscall.NewLazyDLL("uxtheme.dll")
	proc := uxtheme.NewProc("SetWindowThemeAttribute")
	if err := proc.Find(); err != nil {
		return
	}
	type wtaOptions struct {
		Flags uint32
		Mask  uint32
	}
	const (
		wtaNonClient    = 1
		wtncaNoCaption  = 0x00000001
		wtncaNoDrawIcon = 0x00000002
	)
	opts := wtaOptions{
		Flags: wtncaNoCaption | wtncaNoDrawIcon,
		Mask:  wtncaNoCaption | wtncaNoDrawIcon,
	}
	_, _, _ = proc.Call(
		uintptr(hwnd),
		uintptr(wtaNonClient),
		uintptr(unsafe.Pointer(&opts)),
		unsafe.Sizeof(opts),
	)
}

func runDesktopWebView(title, targetURL string) error {
	w := webview.New(false)
	if w == nil {
		return errors.New("无法初始化 Windows WebView2 运行时窗口，请确认系统已安装 Microsoft Edge WebView2 Runtime")
	}
	defer w.Destroy()
	w.SetTitle(title)
	w.SetSize(1240, 760, webview.HintNone)
	hideWindowCaptionTextAndIcon(w.Window())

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
