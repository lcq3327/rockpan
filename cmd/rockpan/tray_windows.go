//go:build windows

package main

import (
	"context"
	"encoding/json"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/lcq3327/rockpan/core/version"
	webview "github.com/webview/webview_go"
)

const (
	prefKeyMinimizeToTray = "desktop_minimize_to_tray"
	prefKeyAlwaysOnTop    = "desktop_always_on_top"

	wmNull            = 0x0000
	wmSize            = 0x0005
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmGetMinMaxInfo   = 0x0024
	wmContextMenu     = 0x007B
	wmSetIcon         = 0x0080
	wmLButtonUp       = 0x0202
	wmLButtonDbl      = 0x0203
	wmRButtonUp       = 0x0205
	wmExitSizeMove    = 0x0232
	wmApp             = 0x8000
	wmTrayIcon        = wmApp + 1
	wmAppShutdown     = wmApp + 2
	wmAppActivate     = wmApp + 3
	wmAppUpload       = wmApp + 4

	swHide          = 0
	swShowNormal    = 1
	swShowMaximized = 3
	swShow          = 5
	swRestore       = 9

	sizeRestored  = 0
	sizeMinimized = 1
	sizeMaximized = 2

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfDisabled  = 0x00000002
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmNonotify    = 0x0080
	tpmReturnCmd   = 0x0100

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	swpShowWindow = 0x0040

	hwndTopmost   = ^uintptr(0)
	hwndNoTopmost = ^uintptr(1)
	gwlpWndProc   = ^uintptr(3)

	monitorDefaultToNearest = 0x00000002
	idiApplication          = 32512

	cmdShowMain          = 1001
	cmdToggleMini        = 1002
	cmdToggleMinToTray   = 1003
	cmdQuit              = 1004
	cmdToggleAutoStart   = 1005
	cmdOpenTransfers     = 1006
	cmdMountAll          = 1007
	cmdUnmountAll        = 1008
	cmdOpenDataDir       = 1009
	cmdToggleAlwaysOnTop = 1010
	cmdHealAll           = 1011
	cmdOpenAlerts        = 1012
	cmdOpenDriveBase     = 2000
	maxTrayDrives        = 16
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procFindWindowW              = user32.NewProc("FindWindowW")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procSendMessageW             = user32.NewProc("SendMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procSetWindowLongPtrW        = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW          = user32.NewProc("CallWindowProcW")
	procLoadIconW                = user32.NewProc("LoadIconW")
	procLoadImageW               = user32.NewProc("LoadImageW")
	procDestroyIcon              = user32.NewProc("DestroyIcon")
	procCreateIconIndirect       = user32.NewProc("CreateIconIndirect")
	procCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	procAppendMenuW              = user32.NewProc("AppendMenuW")
	procTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	procDestroyMenu              = user32.NewProc("DestroyMenu")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procRegisterWindowMsgW       = user32.NewProc("RegisterWindowMessageW")
	procGetWindowPlacement       = user32.NewProc("GetWindowPlacement")
	procMonitorFromRect          = user32.NewProc("MonitorFromRect")
	procMonitorFromWindow        = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW          = user32.NewProc("GetMonitorInfoW")
	procIsIconic                 = user32.NewProc("IsIconic")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	procShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW            = shell32.NewProc("ShellExecuteW")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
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

type winRect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

type winMinMaxInfo struct {
	ptReserved     winPoint
	ptMaxSize      winPoint
	ptMaxPosition  winPoint
	ptMinTrackSize winPoint
	ptMaxTrackSize winPoint
}

type winWindowPlacement struct {
	length           uint32
	flags            uint32
	showCmd          uint32
	ptMinPosition    winPoint
	ptMaxPosition    winPoint
	rcNormalPosition winRect
}

type winMonitorInfo struct {
	cbSize    uint32
	rcMonitor winRect
	rcWork    winRect
	dwFlags   uint32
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

var (
	activeTrayMu sync.RWMutex
	activeTray   *desktopTray

	callbackInitOnce    sync.Once
	mainWndProcCallback uintptr
	trayWndProcCallback uintptr
)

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
	trayIconOwned     bool
	trayWindowTitle   string
	lastTooltip       string
	taskbarCreatedMsg uint32

	winBigIcon    uintptr
	winSmallIcon  uintptr
	winBigOwned   bool
	winSmallOwned bool

	boundsMu       sync.Mutex
	savedBounds    windowBounds
	hasSavedBounds bool
	saveTimer      *time.Timer

	miniMode       atomic.Bool
	minimizeToTray atomic.Bool
	autoStart      atomic.Bool
	alwaysOnTop    atomic.Bool
	explorerMenu   atomic.Bool
	forceQuit      atomic.Bool
	trayReady      atomic.Bool
	closed         atomic.Bool

	doneCh    chan struct{}
	closeOnce sync.Once
}

func attachDesktopTray(w webview.WebView, startMinimized bool) *desktopTray {
	initWin32Callbacks()
	deps := currentDesktopHost()
	_, trayTitle := singleInstanceKeys(deps.DataDir)

	t := &desktopTray{
		w:               w,
		mainHWND:        uintptr(w.Window()),
		trayWindowTitle: trayTitle,
		doneCh:          make(chan struct{}),
	}

	if deps.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if val, err := deps.Store.GetPref(ctx, prefKeyMinimizeToTray); err == nil && val == "1" {
			t.minimizeToTray.Store(true)
		}
		if val, err := deps.Store.GetPref(ctx, prefKeyAlwaysOnTop); err == nil && val == "1" {
			t.alwaysOnTop.Store(true)
		}
		if rawBounds, err := deps.Store.GetPref(ctx, prefKeyWindowBounds); err == nil {
			if parsed, ok := parseWindowBounds(rawBounds); ok {
				t.savedBounds = parsed
				t.hasSavedBounds = true
			}
		}
		cancel()
	}
	t.autoStart.Store(isAutoStartEnabled())
	t.explorerMenu.Store(isExplorerContextMenuEnabled())

	activeTrayMu.Lock()
	activeTray = t
	activeTrayMu.Unlock()

	if t.mainHWND != 0 {
		t.winBigIcon, t.winSmallIcon, t.winBigOwned, t.winSmallOwned = applyWindowIcons(t.mainHWND)
		applyWindowDarkMode(t.mainHWND, detectWindowsSystemDark())
		t.applyInitialWindowBounds(t.mainHWND, startMinimized)
		if t.alwaysOnTop.Load() {
			applyWindowAlwaysOnTop(t.mainHWND, true)
		}
		prev, _, _ := procSetWindowLongPtrW.Call(t.mainHWND, gwlpWndProc, mainWndProcCallback)
		t.prevMainWndProc = prev
	}

	go t.runTrayLoop()
	go t.runTooltipLoop()
	return t
}

func getActiveTray() *desktopTray {
	activeTrayMu.RLock()
	t := activeTray
	activeTrayMu.RUnlock()
	return t
}

func requestDesktopQuit() {
	if t := getActiveTray(); t != nil {
		t.RequestQuit()
	}
}

func getMonitorWorkAreaForRect(r winRect) (rect32, bool) {
	hMon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNearest)
	if hMon == 0 {
		return rect32{}, false
	}
	return monitorWorkArea(hMon)
}

func getMonitorWorkAreaForWindow(hwnd uintptr) (rect32, bool) {
	hMon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	if hMon == 0 {
		return rect32{}, false
	}
	return monitorWorkArea(hMon)
}

func monitorWorkArea(hMon uintptr) (rect32, bool) {
	var mi winMonitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	ret, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	if ret == 0 {
		return rect32{}, false
	}
	return rect32{
		Left:   mi.rcWork.left,
		Top:    mi.rcWork.top,
		Right:  mi.rcWork.right,
		Bottom: mi.rcWork.bottom,
	}, true
}

func (t *desktopTray) captureNormalBounds(hwnd uintptr) (windowBounds, bool) {
	if hwnd == 0 {
		return windowBounds{}, false
	}
	var wp winWindowPlacement
	wp.length = uint32(unsafe.Sizeof(wp))
	ret, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
	if ret == 0 {
		return windowBounds{}, false
	}
	r := wp.rcNormalPosition
	w := r.right - r.left
	h := r.bottom - r.top
	if w <= 0 || h <= 0 {
		return windowBounds{}, false
	}
	b := windowBounds{
		X:         r.left,
		Y:         r.top,
		Width:     w,
		Height:    h,
		HasPos:    true,
		Maximized: wp.showCmd == swShowMaximized,
	}
	t.boundsMu.Lock()
	t.savedBounds = b
	t.hasSavedBounds = true
	t.boundsMu.Unlock()
	return b, true
}

func (t *desktopTray) persistBoundsNow(b windowBounds) {
	st := currentDesktopHost().Store
	if st == nil {
		return
	}
	raw := marshalWindowBounds(b)
	if raw == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = st.SetPref(ctx, prefKeyWindowBounds, raw)
	cancel()
}

func (t *desktopTray) scheduleBoundsSave() {
	t.boundsMu.Lock()
	if t.closed.Load() {
		t.boundsMu.Unlock()
		return
	}
	if t.saveTimer != nil {
		t.saveTimer.Stop()
	}
	t.saveTimer = time.AfterFunc(400*time.Millisecond, func() {
		if t.closed.Load() {
			return
		}
		t.boundsMu.Lock()
		has := t.hasSavedBounds
		b := t.savedBounds
		t.boundsMu.Unlock()
		if has {
			t.persistBoundsNow(b)
		}
	})
	t.boundsMu.Unlock()
}

func (t *desktopTray) applyInitialWindowBounds(hwnd uintptr, startMinimized bool) {
	dpi := getWindowDPI(hwnd)
	t.boundsMu.Lock()
	has := t.hasSavedBounds
	b := t.savedBounds
	t.boundsMu.Unlock()

	if !has {
		b = windowBounds{
			Width:  scaleWindowDIP(defaultWindowWidth, dpi),
			Height: scaleWindowDIP(defaultWindowHeight, dpi),
			HasPos: false,
		}
	}

	var (
		work rect32
		ok   bool
	)
	if b.HasPos {
		work, ok = getMonitorWorkAreaForRect(winRect{
			left:   b.X,
			top:    b.Y,
			right:  b.X + b.Width,
			bottom: b.Y + b.Height,
		})
	}
	if !ok {
		work, ok = getMonitorWorkAreaForWindow(hwnd)
	}
	if ok {
		b = clampWindowBounds(b, work)
	}

	t.boundsMu.Lock()
	t.savedBounds = b
	t.hasSavedBounds = true
	t.boundsMu.Unlock()

	flags := uintptr(swpNoZOrder | swpNoActivate)
	if !startMinimized {
		flags |= swpShowWindow
	}
	_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(b.X), uintptr(b.Y), uintptr(b.Width), uintptr(b.Height), flags)
	if startMinimized {
		_, _, _ = procShowWindow.Call(hwnd, swHide)
	} else if b.Maximized {
		_, _, _ = procShowWindow.Call(hwnd, swShowMaximized)
	}
}

func mainWindowSubclassProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	t := getActiveTray()
	if t != nil {
		switch msg {
		case wmClose:
			if !t.forceQuit.Load() && t.minimizeToTray.Load() {
				if !t.miniMode.Load() {
					if b, ok := t.captureNormalBounds(hwnd); ok {
						go t.persistBoundsNow(b)
					}
				}
				_, _, _ = procShowWindow.Call(hwnd, swHide)
				return 0
			}
		case wmQueryEndSession:
			return 1
		case wmEndSession:
			if wParam != 0 {
				if !t.miniMode.Load() {
					if b, ok := t.captureNormalBounds(hwnd); ok {
						t.persistBoundsNow(b)
					}
				}
				t.RequestQuit()
				return 0
			}
		case wmGetMinMaxInfo:
			if lParam != 0 {
				mmi := (*winMinMaxInfo)(ptrFromUintptr(lParam))
				dpi := getWindowDPI(hwnd)
				if t.miniMode.Load() {
					mmi.ptMinTrackSize.x = scaleWindowDIP(300, dpi)
					mmi.ptMinTrackSize.y = scaleWindowDIP(150, dpi)
				} else {
					mmi.ptMinTrackSize.x = scaleWindowDIP(minWindowWidth, dpi)
					mmi.ptMinTrackSize.y = scaleWindowDIP(minWindowHeight, dpi)
				}
				return 0
			}
		case wmExitSizeMove:
			if !t.miniMode.Load() {
				if _, ok := t.captureNormalBounds(hwnd); ok {
					t.scheduleBoundsSave()
				}
			}
		case wmSize:
			if !t.miniMode.Load() && (wParam == sizeRestored || wParam == sizeMaximized) {
				if _, ok := t.captureNormalBounds(hwnd); ok {
					t.scheduleBoundsSave()
				}
			}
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

	switch msg {
	case wmAppShutdown:
		t.removeNotifyIcon()
		_, _, _ = procDestroyWindow.Call(hwnd)
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	case wmQueryEndSession:
		return 1
	case wmEndSession:
		if wParam != 0 {
			t.RequestQuit()
			return 0
		}
	case wmAppActivate:
		t.ShowMainWindow()
		return 0
	case wmAppUpload:
		t.ShowMainWindow()
		t.dispatchPendingUploads()
		return 0
	}

	if t.taskbarCreatedMsg != 0 && msg == t.taskbarCreatedMsg {
		t.addOrModifyNotifyIcon(nimAdd, t.buildTooltip())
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
	wndTitle, _ := syscall.UTF16PtrFromString(t.trayWindowTitle)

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
	icon, owned := createBrandHICON(hInst, 32)

	t.trayMu.Lock()
	t.trayHWND = hwnd
	t.taskbarCreatedMsg = uint32(tbMsg)
	t.trayIcon = icon
	t.trayIconOwned = owned
	t.trayMu.Unlock()

	tip := t.buildTooltip()
	if t.addOrModifyNotifyIcon(nimAdd, tip) {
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

func (t *desktopTray) runTooltipLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-t.doneCh:
			return
		case <-ticker.C:
			if t.trayReady.Load() && !t.closed.Load() {
				t.refreshTooltip()
			}
		}
	}
}

func (t *desktopTray) buildTooltip() string {
	deps := currentDesktopHost()
	var mountedCount int
	if deps.ListActiveMounts != nil {
		mountedCount = len(deps.ListActiveMounts())
	}
	var stats trayTransferStats
	if deps.GetTransferStats != nil {
		stats = deps.GetTransferStats()
	}
	var health trayHealthStats
	if deps.GetHealthStats != nil {
		health = deps.GetHealthStats()
	}
	return formatTrayTooltipWithHealth(version.Current().Version, mountedCount, stats, health)
}

func (t *desktopTray) refreshTooltip() {
	tip := t.buildTooltip()
	t.trayMu.Lock()
	unchanged := tip == t.lastTooltip
	t.trayMu.Unlock()
	if unchanged {
		return
	}
	t.addOrModifyNotifyIcon(nimModify, tip)
}

func (t *desktopTray) addOrModifyNotifyIcon(action uint32, tipText string) bool {
	t.trayMu.Lock()
	hwnd := t.trayHWND
	hIcon := t.trayIcon
	if hwnd == 0 {
		t.trayMu.Unlock()
		return false
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayIcon
	nid.hIcon = hIcon
	if tip, err := syscall.UTF16FromString(tipText); err == nil {
		copy(nid.szTip[:len(nid.szTip)-1], tip)
	}

	ret, _, _ := procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
	if ret != 0 {
		t.lastTooltip = tipText
	}
	t.trayMu.Unlock()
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
	t.refreshTooltip()

	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	deps := currentDesktopHost()
	var mounts []trayMountItem
	if deps.ListActiveMounts != nil {
		mounts = deps.ListActiveMounts()
	}
	var stats trayTransferStats
	if deps.GetTransferStats != nil {
		stats = deps.GetTransferStats()
	}
	var health trayHealthStats
	if deps.GetHealthStats != nil {
		health = deps.GetHealthStats()
	}

	appendMenuItem(menu, mfString|mfGrayed|mfDisabled, 0, formatTrayStatusMenuSummary(len(mounts), stats, health))
	_, _, _ = procAppendMenuW.Call(menu, uintptr(mfSeparator), 0, 0)

	appendMenuItem(menu, mfString, cmdShowMain, "显示主窗口")
	appendMenuItem(menu, mfString, cmdOpenTransfers, "打开传输队列")
	if !health.VaultLocked && (health.AlertCount > 0 || health.ExpiringSoonCount > 0) {
		appendMenuItem(menu, mfString, cmdOpenAlerts, "处理异常 / 即将到期网盘")
	}
	if !health.VaultLocked && deps.HealAll != nil && health.TotalAccounts > 0 {
		appendMenuItem(menu, mfString, cmdHealAll, formatTrayHealMenuLabel(health))
	}

	_, _, _ = procAppendMenuW.Call(menu, uintptr(mfSeparator), 0, 0)
	if len(mounts) > maxTrayDrives {
		mounts = mounts[:maxTrayDrives]
	}
	if len(mounts) == 0 {
		appendMenuItem(menu, mfString|mfGrayed|mfDisabled, 0, "当前无已挂载盘符")
	} else {
		for i, m := range mounts {
			appendMenuItem(menu, mfString, uintptr(cmdOpenDriveBase+i), formatTrayDriveMenuLabel(m))
		}
	}
	if deps.MountAll != nil {
		appendMenuItem(menu, mfString, cmdMountAll, "一键挂载全部自动挂载盘")
	}
	if deps.UnmountAll != nil && len(mounts) > 0 {
		appendMenuItem(menu, mfString, cmdUnmountAll, "一键断开全部盘符")
	}

	_, _, _ = procAppendMenuW.Call(menu, uintptr(mfSeparator), 0, 0)
	if deps.DataDir != "" {
		appendMenuItem(menu, mfString, cmdOpenDataDir, "打开本地数据目录")
	}
	topFlags := uintptr(mfString)
	if t.alwaysOnTop.Load() {
		topFlags |= mfChecked
	}
	appendMenuItem(menu, topFlags, cmdToggleAlwaysOnTop, "主窗口始终置顶")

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

	autoStartFlags := uintptr(mfString)
	if t.autoStart.Load() {
		autoStartFlags |= mfChecked
	}
	appendMenuItem(menu, autoStartFlags, cmdToggleAutoStart, "开机自动启动")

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

	switch {
	case cmd == cmdShowMain:
		t.ShowMainWindow()
	case cmd == cmdOpenTransfers:
		t.ShowMainWindow()
		t.pushNavigateToWebView("transfers")
	case cmd == cmdOpenAlerts:
		t.ShowMainWindow()
		t.pushActionToWebView("open-health")
	case cmd == cmdHealAll:
		if deps.HealAll != nil {
			go func() {
				_, _ = deps.HealAll()
				t.refreshTooltip()
				t.pushDrivesChangedToWebView()
			}()
		}
	case cmd == cmdMountAll:
		if deps.MountAll != nil {
			go func() {
				_, _ = deps.MountAll()
				t.refreshTooltip()
				t.pushDrivesChangedToWebView()
			}()
		}
	case cmd == cmdUnmountAll:
		if deps.UnmountAll != nil {
			go func() {
				_ = deps.UnmountAll()
				t.refreshTooltip()
				t.pushDrivesChangedToWebView()
			}()
		}
	case cmd == cmdOpenDataDir:
		t.OpenDataDir()
	case cmd == cmdToggleAlwaysOnTop:
		t.SetAlwaysOnTop(!t.alwaysOnTop.Load())
	case cmd == cmdToggleMini:
		t.SetMiniMode(!t.miniMode.Load())
	case cmd == cmdToggleMinToTray:
		t.SetMinimizeToTray(!t.minimizeToTray.Load())
	case cmd == cmdToggleAutoStart:
		t.SetAutoStart(!t.autoStart.Load())
	case cmd == cmdQuit:
		t.RequestQuit()
	case cmd >= cmdOpenDriveBase && cmd < uintptr(cmdOpenDriveBase+len(mounts)):
		idx := int(cmd - cmdOpenDriveBase)
		openDriveInExplorer(mounts[idx].Letter)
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
		MiniMode:            t.miniMode.Load(),
		MinimizeToTray:      t.minimizeToTray.Load(),
		AutoStart:           t.autoStart.Load(),
		AlwaysOnTop:         t.alwaysOnTop.Load(),
		ExplorerContextMenu: t.explorerMenu.Load(),
		TrayReady:           t.trayReady.Load(),
	}
}

func (t *desktopTray) ShowMainWindow() {
	if t.closed.Load() || t.w == nil {
		return
	}
	t.w.Dispatch(func() {
		if t.mainHWND != 0 {
			iconic, _, _ := procIsIconic.Call(t.mainHWND)
			visible, _, _ := procIsWindowVisible.Call(t.mainHWND)
			t.boundsMu.Lock()
			wantMax := !t.miniMode.Load() && t.hasSavedBounds && t.savedBounds.Maximized
			t.boundsMu.Unlock()
			if iconic != 0 || visible == 0 {
				if wantMax {
					_, _, _ = procShowWindow.Call(t.mainHWND, swShowMaximized)
				} else {
					_, _, _ = procShowWindow.Call(t.mainHWND, swRestore)
				}
			}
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
			if !t.miniMode.Load() {
				if b, ok := t.captureNormalBounds(t.mainHWND); ok {
					go t.persistBoundsNow(b)
				}
			}
			_, _, _ = procShowWindow.Call(t.mainHWND, swHide)
		}
	})
}

func (t *desktopTray) SetMiniMode(enable bool) desktopShellState {
	prev := t.miniMode.Swap(enable)
	if !t.closed.Load() && t.w != nil {
		t.w.Dispatch(func() {
			if t.mainHWND == 0 {
				return
			}
			dpi := getWindowDPI(t.mainHWND)
			if enable {
				if !prev {
					if b, ok := t.captureNormalBounds(t.mainHWND); ok {
						go t.persistBoundsNow(b)
					}
				}
				_, _, _ = procShowWindow.Call(t.mainHWND, swRestore)
				miniW := scaleWindowDIP(miniWindowWidth, dpi)
				miniH := scaleWindowDIP(miniWindowHeight, dpi)
				margin := scaleWindowDIP(24, dpi)
				work, ok := getMonitorWorkAreaForWindow(t.mainHWND)
				x, y := int32(0), int32(0)
				flags := uintptr(swpShowWindow)
				if ok {
					x = work.Right - miniW - margin
					y = work.Bottom - miniH - margin
					if x < work.Left {
						x = work.Left
					}
					if y < work.Top {
						y = work.Top
					}
				} else {
					flags |= swpNoMove
				}
				_, _, _ = procSetWindowPos.Call(t.mainHWND, hwndTopmost, uintptr(x), uintptr(y), uintptr(miniW), uintptr(miniH), flags)
				_, _, _ = procShowWindow.Call(t.mainHWND, swShow)
				_, _, _ = procSetForegroundWindow.Call(t.mainHWND)
			} else {
				t.boundsMu.Lock()
				has := t.hasSavedBounds
				b := t.savedBounds
				t.boundsMu.Unlock()
				if !has {
					b = windowBounds{
						Width:  scaleWindowDIP(defaultWindowWidth, dpi),
						Height: scaleWindowDIP(defaultWindowHeight, dpi),
					}
				}
				work, ok := getMonitorWorkAreaForWindow(t.mainHWND)
				if b.HasPos {
					if rw, rok := getMonitorWorkAreaForRect(winRect{left: b.X, top: b.Y, right: b.X + b.Width, bottom: b.Y + b.Height}); rok {
						work = rw
						ok = true
					}
				}
				if ok {
					b = clampWindowBounds(b, work)
				}
				restoreZ := hwndNoTopmost
				if t.alwaysOnTop.Load() {
					restoreZ = hwndTopmost
				}
				_, _, _ = procSetWindowPos.Call(t.mainHWND, restoreZ, uintptr(b.X), uintptr(b.Y), uintptr(b.Width), uintptr(b.Height), swpShowWindow)
				if b.Maximized {
					_, _, _ = procShowWindow.Call(t.mainHWND, swShowMaximized)
				} else {
					_, _, _ = procShowWindow.Call(t.mainHWND, swRestore)
					_, _, _ = procShowWindow.Call(t.mainHWND, swShow)
				}
				_, _, _ = procSetForegroundWindow.Call(t.mainHWND)
			}
		})
		t.pushStateToWebView()
	}
	return t.State()
}

func (t *desktopTray) SetMinimizeToTray(enable bool) desktopShellState {
	t.minimizeToTray.Store(enable)
	if st := currentDesktopHost().Store; st != nil {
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

func (t *desktopTray) SetAutoStart(enable bool) desktopShellState {
	_ = setAutoStartEnabled(enable)
	t.autoStart.Store(isAutoStartEnabled())
	t.pushStateToWebView()
	return t.State()
}

func (t *desktopTray) SetAlwaysOnTop(enable bool) desktopShellState {
	t.alwaysOnTop.Store(enable)
	if st := currentDesktopHost().Store; st != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		val := "0"
		if enable {
			val = "1"
		}
		_ = st.SetPref(ctx, prefKeyAlwaysOnTop, val)
		cancel()
	}
	if !t.closed.Load() && t.w != nil && !t.miniMode.Load() {
		t.w.Dispatch(func() {
			applyWindowAlwaysOnTop(t.mainHWND, enable)
		})
	}
	t.pushStateToWebView()
	return t.State()
}

func (t *desktopTray) SetExplorerContextMenu(enable bool) desktopShellState {
	_ = setExplorerContextMenuEnabled(enable)
	t.explorerMenu.Store(isExplorerContextMenuEnabled())
	t.pushStateToWebView()
	return t.State()
}

func (t *desktopTray) OpenDataDir() {
	if dir := currentDesktopHost().DataDir; dir != "" {
		openLocalFolderInExplorer(dir)
	}
}

func (t *desktopTray) OpenDriveLetter(letter string) {
	openDriveInExplorer(letter)
}

func (t *desktopTray) ConsumePendingUploads() []string {
	return drainPendingUploadPaths(currentDesktopHost().DataDir, defaultUploadIPCMaxAge)
}

func (t *desktopTray) dispatchPendingUploads() {
	if t.closed.Load() || t.w == nil {
		return
	}
	paths := t.ConsumePendingUploads()
	if len(paths) == 0 {
		return
	}
	raw, err := json.Marshal(struct {
		Paths []string `json:"paths"`
	}{Paths: paths})
	if err != nil {
		return
	}
	script := `window.dispatchEvent(new CustomEvent('rockpan:desktop-upload-paths',{detail:` + string(raw) + `}));`
	t.w.Dispatch(func() {
		t.w.Eval(script)
	})
}

func (t *desktopTray) pushNavigateToWebView(nav string) {
	if t.closed.Load() || t.w == nil {
		return
	}
	raw, err := json.Marshal(struct {
		Nav string `json:"nav"`
	}{Nav: nav})
	if err != nil {
		return
	}
	script := `window.dispatchEvent(new CustomEvent('rockpan:desktop-navigate',{detail:` + string(raw) + `}));`
	t.w.Dispatch(func() {
		t.w.Eval(script)
	})
}

func (t *desktopTray) pushActionToWebView(action string) {
	if t.closed.Load() || t.w == nil {
		return
	}
	raw, err := json.Marshal(struct {
		Action string `json:"action"`
	}{Action: action})
	if err != nil {
		return
	}
	script := `window.dispatchEvent(new CustomEvent('rockpan:desktop-action',{detail:` + string(raw) + `}));`
	t.w.Dispatch(func() {
		t.w.Eval(script)
	})
}

func (t *desktopTray) pushDrivesChangedToWebView() {
	if t.closed.Load() || t.w == nil {
		return
	}
	t.w.Dispatch(func() {
		t.w.Eval(`window.dispatchEvent(new CustomEvent('rockpan:desktop-drives-changed'));`)
	})
}

func (t *desktopTray) SetThemeDark(dark bool) {
	if t.closed.Load() || t.w == nil {
		return
	}
	t.w.Dispatch(func() {
		applyWindowDarkMode(t.mainHWND, dark)
	})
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

		t.boundsMu.Lock()
		if t.saveTimer != nil {
			t.saveTimer.Stop()
			t.saveTimer = nil
		}
		t.boundsMu.Unlock()

		if t.mainHWND != 0 && !t.miniMode.Load() {
			if b, ok := t.captureNormalBounds(t.mainHWND); ok {
				t.persistBoundsNow(b)
			}
		}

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

		t.trayMu.Lock()
		if t.trayIconOwned && t.trayIcon != 0 {
			_, _, _ = procDestroyIcon.Call(t.trayIcon)
			t.trayIcon = 0
			t.trayIconOwned = false
		}
		t.trayMu.Unlock()

		if t.winBigOwned && t.winBigIcon != 0 {
			_, _, _ = procDestroyIcon.Call(t.winBigIcon)
			t.winBigIcon = 0
			t.winBigOwned = false
		}
		if t.winSmallOwned && t.winSmallIcon != 0 {
			_, _, _ = procDestroyIcon.Call(t.winSmallIcon)
			t.winSmallIcon = 0
			t.winSmallOwned = false
		}

		activeTrayMu.Lock()
		if activeTray == t {
			activeTray = nil
		}
		activeTrayMu.Unlock()
	})
}
