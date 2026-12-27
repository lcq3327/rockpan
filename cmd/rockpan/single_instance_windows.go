//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"

	xwindows "golang.org/x/sys/windows"
)

const allowSetForegroundAny = ^uintptr(0)

func notifyExistingInstance(trayWindowTitle string, hasUpload bool) {
	classPtr, err := syscall.UTF16PtrFromString("RockPanTrayHiddenWnd")
	if err != nil {
		return
	}
	titlePtr, err := syscall.UTF16PtrFromString(trayWindowTitle)
	if err != nil {
		return
	}
	_, _, _ = procAllowSetForegroundWindow.Call(allowSetForegroundAny)
	hwnd, _, _ := procFindWindowW.Call(
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
	)
	if hwnd != 0 {
		msg := uintptr(wmAppActivate)
		if hasUpload {
			msg = uintptr(wmAppUpload)
		}
		_, _, _ = procPostMessageW.Call(hwnd, msg, 0, 0)
	}
}

func acquireSingleInstance(dataDir string, hasUpload bool) (release func(), alreadyRunning bool, err error) {
	mutexName, trayTitle := singleInstanceKeys(dataDir)
	namePtr, err := xwindows.UTF16PtrFromString(mutexName)
	if err != nil {
		return func() {}, false, err
	}
	h, err := xwindows.CreateMutex(nil, false, namePtr)
	if err != nil {
		if errors.Is(err, xwindows.ERROR_ALREADY_EXISTS) {
			if h != 0 {
				_ = xwindows.CloseHandle(h)
			}
			notifyExistingInstance(trayTitle, hasUpload)
			return func() {}, true, nil
		}
		return func() {}, false, err
	}
	return func() {
		_ = xwindows.CloseHandle(h)
	}, false, nil
}
