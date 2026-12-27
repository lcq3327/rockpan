//go:build windows

package main

import (
	"strings"
	"syscall"
	"unsafe"

	"github.com/lcq3327/rockpan/internal/brandicon"
	"golang.org/x/sys/windows/registry"
)

const (
	dpiAwarenessCtxPerMonitorV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
	processPerMonitorDPIAware   = 2
	dwmwaUseImmersiveDarkOld    = 19
	dwmwaUseImmersiveDark       = 20
	imageIcon                   = 1
	iconSmall                   = 0
	iconBig                     = 1
	dibRGBColors                = 0
)

var (
	shcore = syscall.NewLazyDLL("shcore.dll")
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")
	gdi32  = syscall.NewLazyDLL("gdi32.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwareness        = shcore.NewProc("SetProcessDpiAwareness")
	procDwmSetWindowAttribute         = dwmapi.NewProc("DwmSetWindowAttribute")
	procCreateDIBSection              = gdi32.NewProc("CreateDIBSection")
	procCreateBitmap                  = gdi32.NewProc("CreateBitmap")
	procDeleteObject                  = gdi32.NewProc("DeleteObject")
)

type winIconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

func ptrFromUintptr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

func enableHighDPI() {
	if err := procSetProcessDpiAwarenessContext.Find(); err == nil {
		if ret, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessCtxPerMonitorV2); ret != 0 {
			return
		}
	}
	if err := procSetProcessDpiAwareness.Find(); err == nil {
		if ret, _, _ := procSetProcessDpiAwareness.Call(processPerMonitorDPIAware); ret == 0 {
			return
		}
	}
	if err := procSetProcessDPIAware.Find(); err == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

func detectWindowsSystemDark() bool {
	k, err := registry.OpenKey(
		registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`,
		registry.QUERY_VALUE,
	)
	if err != nil {
		return false
	}
	defer k.Close()

	val, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return false
	}
	return val == 0
}

func applyWindowDarkMode(hwnd uintptr, dark bool) {
	if hwnd == 0 {
		return
	}
	if err := procDwmSetWindowAttribute.Find(); err != nil {
		return
	}
	var enabled int32
	if dark {
		enabled = 1
	}
	hr, _, _ := procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaUseImmersiveDark,
		uintptr(unsafe.Pointer(&enabled)),
		unsafe.Sizeof(enabled),
	)
	if hr != 0 {
		_, _, _ = procDwmSetWindowAttribute.Call(
			hwnd,
			dwmwaUseImmersiveDarkOld,
			uintptr(unsafe.Pointer(&enabled)),
			unsafe.Sizeof(enabled),
		)
	}
}

func getWindowDPI(hwnd uintptr) uint32 {
	if hwnd == 0 {
		return 96
	}
	if err := procGetDpiForWindow.Find(); err == nil {
		dpi, _, _ := procGetDpiForWindow.Call(hwnd)
		if dpi >= 96 && dpi <= 480 {
			return uint32(dpi)
		}
	}
	return 96
}

func createBrandHICON(hInst uintptr, size int) (hIcon uintptr, owned bool) {
	if size <= 0 {
		size = 32
	}
	// 优先读取由 tools/release 嵌入的 PE 图标资源（ID=1）。
	if hInst != 0 && procLoadImageW.Find() == nil {
		resIcon, _, _ := procLoadImageW.Call(hInst, 1, imageIcon, uintptr(size), uintptr(size), 0)
		if resIcon != 0 {
			return resIcon, true
		}
	}

	// 运行时回退：由纯 Go brandicon 栅格化生成 32-bit BGRA HICON。
	if procCreateDIBSection.Find() == nil && procCreateBitmap.Find() == nil && procCreateIconIndirect.Find() == nil {
		img := brandicon.RenderRGBA(size)
		w := img.Bounds().Dx()
		h := img.Bounds().Dy()
		bi := bitmapInfo{
			bmiHeader: bitmapInfoHeader{
				biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
				biWidth:       int32(w),
				biHeight:      -int32(h), // top-down DIB
				biPlanes:      1,
				biBitCount:    32,
				biCompression: 0, // BI_RGB
			},
		}
		var bitsPtr unsafe.Pointer
		hbmColor, _, _ := procCreateDIBSection.Call(
			0,
			uintptr(unsafe.Pointer(&bi)),
			dibRGBColors,
			uintptr(unsafe.Pointer(&bitsPtr)),
			0,
			0,
		)
		if hbmColor != 0 && bitsPtr != nil {
			buf := unsafe.Slice((*byte)(bitsPtr), w*h*4)
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					c := img.RGBAAt(x, y)
					idx := (y*w + x) * 4
					buf[idx] = c.B
					buf[idx+1] = c.G
					buf[idx+2] = c.R
					buf[idx+3] = c.A
				}
			}
			maskStride := ((w + 31) / 32) * 4
			maskData := make([]byte, maskStride*h)
			hbmMask, _, _ := procCreateBitmap.Call(
				uintptr(w),
				uintptr(h),
				1,
				1,
				uintptr(unsafe.Pointer(&maskData[0])),
			)
			if hbmMask != 0 {
				ii := winIconInfo{
					fIcon:    1,
					hbmMask:  hbmMask,
					hbmColor: hbmColor,
				}
				created, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
				_, _, _ = procDeleteObject.Call(hbmMask)
				_, _, _ = procDeleteObject.Call(hbmColor)
				if created != 0 {
					return created, true
				}
			} else {
				_, _, _ = procDeleteObject.Call(hbmColor)
			}
		}
	}

	hDefault, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return hDefault, false
}

func applyWindowIcons(hwnd uintptr) (bigIcon, smallIcon uintptr, bigOwned, smallOwned bool) {
	if hwnd == 0 {
		return 0, 0, false, false
	}
	hInst, _, _ := procGetModuleHandleW.Call(0)
	dpi := getWindowDPI(hwnd)
	bigSize := int(scaleWindowDIP(48, dpi))
	smallSize := int(scaleWindowDIP(16, dpi))
	bigIcon, bigOwned = createBrandHICON(hInst, bigSize)
	smallIcon, smallOwned = createBrandHICON(hInst, smallSize)
	if bigIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconBig, bigIcon)
	}
	if smallIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, smallIcon)
	}
	return bigIcon, smallIcon, bigOwned, smallOwned
}

func openDriveInExplorer(letter string) {
	s := strings.TrimSpace(strings.TrimSuffix(letter, `\`))
	if s == "" {
		return
	}
	if !strings.HasSuffix(s, ":") {
		s += ":"
	}
	root := s + `\`
	openPtr, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return
	}
	rootPtr, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	_, _, _ = procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(openPtr)),
		uintptr(unsafe.Pointer(rootPtr)),
		0,
		0,
		swShowNormal,
	)
}

func openLocalFolderInExplorer(dir string) {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return
	}
	openPtr, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return
	}
	dirPtr, err := syscall.UTF16PtrFromString(clean)
	if err != nil {
		return
	}
	_, _, _ = procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(openPtr)),
		uintptr(unsafe.Pointer(dirPtr)),
		0,
		0,
		swShowNormal,
	)
}

func applyWindowAlwaysOnTop(hwnd uintptr, enable bool) {
	if hwnd == 0 {
		return
	}
	zOrder := hwndNoTopmost
	if enable {
		zOrder = hwndTopmost
	}
	_, _, _ = procSetWindowPos.Call(hwnd, zOrder, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}
