//go:build windows

package main

import (
	"errors"
	"os"
	"syscall"
	"unsafe"

	webview "github.com/webview/webview_go"
)

// hideWindowCaptionTextAndIcon 通过 uxtheme SetWindowThemeAttribute 隐藏原生顶栏标题与图标，
// 同时完整保留原生窗口边框、拖拽与最小化/最大化/关闭按钮（任务栏/Alt+Tab 仍显示非空标题）。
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

func runDesktopWebView(title, targetURL string, startMinimized bool) error {
	userDataDir, extraArgs := resolveWebView2Env(
		currentDesktopHost().DataDir,
		os.Getenv("WEBVIEW2_USER_DATA_FOLDER"),
		os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"),
	)
	if userDataDir != "" {
		_ = os.MkdirAll(userDataDir, 0o700)
		_ = os.Setenv("WEBVIEW2_USER_DATA_FOLDER", userDataDir)
	}
	if extraArgs != "" {
		_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", extraArgs)
	}

	w := webview.New(false)
	if w == nil {
		return errors.New("无法初始化 Windows WebView2 运行时窗口，请确认系统已安装 Microsoft Edge WebView2 Runtime")
	}
	defer w.Destroy()
	w.SetTitle(title)
	w.SetSize(int(defaultWindowWidth), int(defaultWindowHeight), webview.HintNone)
	hideWindowCaptionTextAndIcon(w.Window())

	tray := attachDesktopTray(w, startMinimized)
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
	_ = w.Bind("__rockpanDesktopSetAutoStart", func(enable bool) desktopShellState {
		return tray.SetAutoStart(enable)
	})
	_ = w.Bind("__rockpanDesktopSetAlwaysOnTop", func(enable bool) desktopShellState {
		return tray.SetAlwaysOnTop(enable)
	})
	_ = w.Bind("__rockpanDesktopSetExplorerContextMenu", func(enable bool) desktopShellState {
		return tray.SetExplorerContextMenu(enable)
	})
	_ = w.Bind("__rockpanDesktopOpenDataDir", func() {
		tray.OpenDataDir()
	})
	_ = w.Bind("__rockpanDesktopOpenDriveLetter", func(letter string) {
		tray.OpenDriveLetter(letter)
	})
	_ = w.Bind("__rockpanDesktopConsumePendingUploads", func() []string {
		return tray.ConsumePendingUploads()
	})
	_ = w.Bind("__rockpanDesktopSetThemeDark", func(dark bool) {
		tray.SetThemeDark(dark)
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
		setAutoStart: (enable) => window.__rockpanDesktopSetAutoStart(Boolean(enable)),
		setAlwaysOnTop: (enable) => window.__rockpanDesktopSetAlwaysOnTop(Boolean(enable)),
		setExplorerContextMenu: (enable) => window.__rockpanDesktopSetExplorerContextMenu(Boolean(enable)),
		openDataDir: () => window.__rockpanDesktopOpenDataDir(),
		openDriveLetter: (letter) => window.__rockpanDesktopOpenDriveLetter(String(letter || '')),
		consumePendingUploads: () => window.__rockpanDesktopConsumePendingUploads(),
		setThemeDark: (dark) => window.__rockpanDesktopSetThemeDark(Boolean(dark)),
		hideToTray: () => window.__rockpanDesktopHideToTray(),
		quit: () => window.__rockpanDesktopQuit()
	};`)

	w.Navigate(targetURL)
	if startMinimized && w.Window() != nil {
		_, _, _ = procShowWindow.Call(uintptr(w.Window()), swHide)
	}
	w.Run()
	return nil
}
