//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"

	xwindows "golang.org/x/sys/windows"
)

const allowSetForegroundAny = ^uintptr(0)

func notifyExistingInstance(trayWindowTitle string) {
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
		_, _, _ = procPostMessageW.Call(hwnd, wmAppActivate, 0, 0)
	}
}

func acquireSingleInstance(dataDir string) (release func(), alreadyRunning bool, err error) {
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
			notifyExistingInstance(trayTitle)
			return func() {}, true, nil
		}
		return func() {}, false, err
	}
	return func() {
		_ = xwindows.CloseHandle(h)
	}, false, nil
}
