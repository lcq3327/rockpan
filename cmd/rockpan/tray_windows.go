//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/version"
	webview "github.com/webview/webview_go"
)

const (
	prefKeyMinimizeToTray = "desktop_minimize_to_tray"

	wmNull         = 0x0000
	wmClose        = 0x0010
	wmContextMenu  = 0x007B
	wmLButtonUp    = 0x0202
	wmLButtonDbl   = 0x0203
	wmRButtonUp    = 0x0205
	wmApp          = 0x8000
	wmTrayIcon     = wmApp + 1
	wmAppShutdown  = wmApp + 2

	swHide    = 0
	swShow    = 5
	swRestore = 9

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton  = 0x0002
	tpmBottomAlign  = 0x0020
	tpmNonotify     = 0x0080
	tpmReturnCmd    = 0x0100

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpShowWindow = 0x0040

	hwndTopmost   = ^uintptr(0)
	hwndNoTopmost = ^uintptr(1)
	gwlpWndProc   = ^uintptr(3)

	idiApplication = 32512

	cmdShowMain        = 1001
	cmdToggleMini      = 1002
	cmdToggleMinToTray = 1003
	cmdQuit            = 1004
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassExW     = user32.NewProc("RegisterClassExW")
	procCreateWindowExW      = user32.NewProc("CreateWindowExW")
	procDestroyWindow        = user32.NewProc("DestroyWindow")
	procDefWindowProcW       = user32.NewProc("DefWindowProcW")
	procGetMessageW          = user32.NewProc("GetMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessageW     = user32.NewProc("DispatchMessageW")
	procPostMessageW         = user32.NewProc("PostMessageW")
	procPostQuitMessage      = user32.NewProc("PostQuitMessage")
	procShowWindow           = user32.NewProc("ShowWindow")
	procSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	procSetWindowPos         = user32.NewProc("SetWindowPos")
	procSetWindowLongPtrW    = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW      = user32.NewProc("CallWindowProcW")
	procLoadIconW            = user32.NewProc("LoadIconW")
	procCreatePopupMenu      = user32.NewProc("CreatePopupMenu")
	procAppendMenuW          = user32.NewProc("AppendMenuW")
	procTrackPopupMenu       = user32.NewProc("TrackPopupMenu")
	procDestroyMenu          = user32.NewProc("DestroyMenu")
	procGetCursorPos         = user32.NewProc("GetCursorPos")
	procRegisterWindowMsgW   = user32.NewProc("RegisterWindowMessageW")
	procShellNotifyIconW     = shell32.NewProc("Shell_NotifyIconW")
	procExtractIconW         = shell32.NewProc("ExtractIconW")
	procGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winPoint struct {
	x int32
	y int32
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
}

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         winGUID
	hBalloonIcon     uintptr
}

type desktopShellState struct {
	MiniMode       bool `json:"mini_mode"`
	MinimizeToTray bool `json:"minimize_to_tray"`
	TrayReady      bool `json:"tray_ready"`
}

var (
	desktopStoreMu sync.RWMutex
	desktopStore   *store.Store

	activeTrayMu sync.RWMutex
	activeTray   *desktopTray

	callbackInitOnce    sync.Once
	mainWndProcCallback uintptr
	trayWndProcCallback uintptr
)

func configureDesktopHost(st *store.Store) {
	desktopStoreMu.Lock()
	desktopStore = st
	desktopStoreMu.Unlock()
}

func currentDesktopStore() *store.Store {
	desktopStoreMu.RLock()
	st := desktopStore
	desktopStoreMu.RUnlock()
	return st
}

func initWin32Callbacks() {
	callbackInitOnce.Do(func() {
		mainWndProcCallback = syscall.NewCallback(mainWindowSubclassProc)
		trayWndProcCallback = syscall.NewCallback(trayWindowProc)
	})
}

type desktopTray struct {
	w               webview.WebView
	mainHWND        uintptr
	prevMainWndProc uintptr

	trayMu            sync.Mutex
	trayHWND          uintptr
	trayIcon          uintptr
	taskbarCreatedMsg uint32

	miniMode       atomic.Bool
	minimizeToTray atomic.Bool
	forceQuit      atomic.Bool
	trayReady      atomic.Bool
	closed         atomic.Bool

	doneCh    chan struct{}
	closeOnce sync.Once
}

func attachDesktopTray(w webview.WebView) *desktopTray {
	initWin32Callbacks()

	t := &desktopTray{
		w:        w,
		mainHWND: uintptr(w.Window()),
		doneCh:   make(chan struct{}),
	}

	if st := currentDesktopStore(); st != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		val, err := st.GetPref(ctx, prefKeyMinimizeToTray)
		cancel()
		if err == nil && val == "1" {
			t.minimizeToTray.Store(true)
		}
	}

	activeTrayMu.Lock()
	activeTray = t
	activeTrayMu.Unlock()

	if t.mainHWND != 0 {
		prev, _, _ := procSetWindowLongPtrW.Call(t.mainHWND, gwlpWndProc, mainWndProcCallback)
		t.prevMainWndProc = prev
	}

	go t.runTrayLoop()
	return t
}

func getActiveTray() *desktopTray {
	activeTrayMu.RLock()
	t := activeTray
	activeTrayMu.RUnlock()
	return t
}

func mainWindowSubclassProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	t := getActiveTray()
	if t != nil && msg == wmClose {
		if !t.forceQuit.Load() && t.minimizeToTray.Load() {
			_, _, _ = procShowWindow.Call(hwnd, swHide)
			return 0
		}
	}
	if t != nil && t.prevMainWndProc != 0 {
		ret, _, _ := procCallWindowProcW.Call(t.prevMainWndProc, hwnd, uintptr(msg), wParam, lParam)
		return ret
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func trayWindowProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	t := getActiveTray()
	if t == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}

	if msg == wmAppShutdown {
		t.removeNotifyIcon()
		_, _, _ = procDestroyWindow.Call(hwnd)
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	if t.taskbarCreatedMsg != 0 && msg == t.taskbarCreatedMsg {
		t.addOrModifyNotifyIcon(nimAdd)
		return 0
	}

	if msg == wmTrayIcon {
		ev := uint32(lParam & 0xFFFF)
		switch ev {
		case wmLButtonUp, wmLButtonDbl:
			t.ShowMainWindow()
		case wmRButtonUp, wmContextMenu:
			t.showContextMenu(hwnd)
		}
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func (t *desktopTray) runTrayLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.doneCh)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("RockPanTrayHiddenWnd")
	wndTitle, _ := syscall.UTF16PtrFromString("RockPanTray")

	wcx := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   trayWndProcCallback,
		hInstance:     hInst,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcx)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(wndTitle)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}

	taskbarMsgName, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	tbMsg, _, _ := procRegisterWindowMsgW.Call(uintptr(unsafe.Pointer(taskbarMsgName)))

	t.trayMu.Lock()
	t.trayHWND = hwnd
	t.taskbarCreatedMsg = uint32(tbMsg)
	t.trayIcon = loadAppTrayIcon(hInst)
	t.trayMu.Unlock()

	if t.addOrModifyNotifyIcon(nimAdd) {
		t.trayReady.Store(true)
		t.pushStateToWebView()
	}

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	t.removeNotifyIcon()
}

func loadAppTrayIcon(hInst uintptr) uintptr {
	if exePath, err := os.Executable(); err == nil {
		if exePtr, pErr := syscall.UTF16PtrFromString(exePath); pErr == nil {
			hIcon, _, _ := procExtractIconW.Call(hInst, uintptr(unsafe.Pointer(exePtr)), 0)
			if hIcon > 1 {
				return hIcon
			}
		}
	}
	hDefault, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return hDefault
}

func (t *desktopTray) addOrModifyNotifyIcon(action uint32) bool {
	t.trayMu.Lock()
	hwnd := t.trayHWND
	hIcon := t.trayIcon
	t.trayMu.Unlock()

	if hwnd == 0 {
		return false
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayIcon
	nid.hIcon = hIcon
	tipText := "RockPan — 统一网盘挂载客户端"
	if ver := strings.TrimSpace(version.Current().Version); ver != "" && ver != "dev" {
		tipText = fmt.Sprintf("RockPan %s — 统一网盘挂载客户端", ver)
	}
	if tip, err := syscall.UTF16FromString(tipText); err == nil {
		copy(nid.szTip[:len(nid.szTip)-1], tip)
	}

	ret, _, _ := procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
	return ret != 0
}

func (t *desktopTray) removeNotifyIcon() {
	t.trayMu.Lock()
	hwnd := t.trayHWND
	t.trayHWND = 0
	t.trayMu.Unlock()

	if hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	_, _, _ = procShellNotifyIconW.Call(uintptr(nimDelete), uintptr(unsafe.Pointer(&nid)))
	t.trayReady.Store(false)
}

func (t *desktopTray) showContextMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	appendMenuItem(menu, mfString, cmdShowMain, "显示主窗口")

	miniFlags := uintptr(mfString)
	if t.miniMode.Load() {
		miniFlags |= mfChecked
	}
	appendMenuItem(menu, miniFlags, cmdToggleMini, "切换迷你网速窗")

	minTrayFlags := uintptr(mfString)
	if t.minimizeToTray.Load() {
		minTrayFlags |= mfChecked
	}
	appendMenuItem(menu, minTrayFlags, cmdToggleMinToTray, "关闭按钮最小化到托盘")

	_, _, _ = procAppendMenuW.Call(menu, uintptr(mfSeparator), 0, 0)
	appendMenuItem(menu, mfString, cmdQuit, "退出 RockPan")

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)

	cmd, _, _ := procTrackPopupMenu.Call(
		menu,
		uintptr(tpmRightButton|tpmBottomAlign|tpmNonotify|tpmReturnCmd),
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)

	switch cmd {
	case cmdShowMain:
		t.ShowMainWindow()
	case cmdToggleMini:
		t.SetMiniMode(!t.miniMode.Load())
	case cmdToggleMinToTray:
		t.SetMinimizeToTray(!t.minimizeToTray.Load())
	case cmdQuit:
		t.RequestQuit()
	}
}

func appendMenuItem(menu, flags, id uintptr, text string) {
	ptr, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(ptr)))
}

func (t *desktopTray) State() desktopShellState {
	return desktopShellState{
		MiniMode:       t.miniMode.Load(),
		MinimizeToTray: t.minimizeToTray.Load(),
		TrayReady:      t.trayReady.Load(),
	}
}

func (t *desktopTray) ShowMainWindow() {
	if t.closed.Load() || t.w == nil {
		return
	}
	t.w.Dispatch(func() {
		if t.mainHWND != 0 {
			_, _, _ = procShowWindow.Call(t.mainHWND, swRestore)
			_, _, _ = procShowWindow.Call(t.mainHWND, swShow)
			_, _, _ = procSetForegroundWindow.Call(t.mainHWND)
		}
	})
}

func (t *desktopTray) HideToTray() {
	if t.closed.Load() || t.w == nil {
		return
	}
	t.w.Dispatch(func() {
		if t.mainHWND != 0 {
			_, _, _ = procShowWindow.Call(t.mainHWND, swHide)
		}
	})
}

func (t *desktopTray) SetMiniMode(enable bool) desktopShellState {
	t.miniMode.Store(enable)
	if !t.closed.Load() && t.w != nil {
		t.w.Dispatch(func() {
			if enable {
				t.w.SetSize(356, 176, webview.HintNone)
				if t.mainHWND != 0 {
					_, _, _ = procSetWindowPos.Call(t.mainHWND, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpShowWindow)
					_, _, _ = procShowWindow.Call(t.mainHWND, swShow)
					_, _, _ = procSetForegroundWindow.Call(t.mainHWND)
				}
			} else {
				t.w.SetSize(1240, 760, webview.HintNone)
				if t.mainHWND != 0 {
					_, _, _ = procSetWindowPos.Call(t.mainHWND, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpShowWindow)
					_, _, _ = procShowWindow.Call(t.mainHWND, swRestore)
					_, _, _ = procShowWindow.Call(t.mainHWND, swShow)
					_, _, _ = procSetForegroundWindow.Call(t.mainHWND)
				}
			}
		})
		t.pushStateToWebView()
	}
	return t.State()
}

func (t *desktopTray) SetMinimizeToTray(enable bool) desktopShellState {
	t.minimizeToTray.Store(enable)
	if st := currentDesktopStore(); st != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		val := "0"
		if enable {
			val = "1"
		}
		_ = st.SetPref(ctx, prefKeyMinimizeToTray, val)
		cancel()
	}
	t.pushStateToWebView()
	return t.State()
}

func (t *desktopTray) RequestQuit() {
	t.forceQuit.Store(true)
	if !t.closed.Load() && t.w != nil {
		t.w.Dispatch(func() {
			t.w.Terminate()
		})
	}
}

func (t *desktopTray) pushStateToWebView() {
	if t.closed.Load() || t.w == nil {
		return
	}
	raw, err := json.Marshal(t.State())
	if err != nil {
		return
	}
	script := `window.dispatchEvent(new CustomEvent('rockpan:desktop-state',{detail:` + string(raw) + `}));`
	t.w.Dispatch(func() {
		t.w.Eval(script)
	})
}

func (t *desktopTray) Close() {
	t.closeOnce.Do(func() {
		t.closed.Store(true)
		t.forceQuit.Store(true)

		if t.mainHWND != 0 && t.prevMainWndProc != 0 {
			_, _, _ = procSetWindowLongPtrW.Call(t.mainHWND, gwlpWndProc, t.prevMainWndProc)
			t.prevMainWndProc = 0
		}

		t.trayMu.Lock()
		hwnd := t.trayHWND
		t.trayMu.Unlock()

		if hwnd != 0 {
			_, _, _ = procPostMessageW.Call(hwnd, wmAppShutdown, 0, 0)
		}

		select {
		case <-t.doneCh:
		case <-time.After(2 * time.Second):
		}

		activeTrayMu.Lock()
		if activeTray == t {
			activeTray = nil
		}
		activeTrayMu.Unlock()
	})
}
