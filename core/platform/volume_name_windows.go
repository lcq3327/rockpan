//go:build windows

package platform

import (
	"strings"
	"unsafe"

	xwindows "golang.org/x/sys/windows"
)

const (
	codePageGB18030   = 54936
	codePageACP       = 0
	mbErrInvalidChars = 0x00000008
)

var (
	modKernel32WinVol       = xwindows.NewLazySystemDLL("kernel32.dll")
	procMultiByteToWideChar = modKernel32WinVol.NewProc("MultiByteToWideChar")
)

func decodeMultiByteStrict(data []byte, codePage uint32) (string, bool) {
	if len(data) == 0 {
		return "", true
	}
	if procMultiByteToWideChar.Find() != nil {
		return "", false
	}
	needed, _, _ := procMultiByteToWideChar.Call(
		uintptr(codePage),
		uintptr(mbErrInvalidChars),
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)),
		0,
		0,
	)
	if needed == 0 {
		return "", false
	}
	buf := make([]uint16, needed)
	written, _, _ := procMultiByteToWideChar.Call(
		uintptr(codePage),
		uintptr(mbErrInvalidChars),
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if written == 0 {
		return "", false
	}
	return xwindows.UTF16ToString(buf[:written]), true
}

func decodeLegacyNonUTF8(raw string) string {
	data := []byte(raw)
	if s, ok := decodeMultiByteStrict(data, codePageGB18030); ok {
		return s
	}
	if s, ok := decodeMultiByteStrict(data, codePageACP); ok {
		return s
	}
	return strings.ToValidUTF8(raw, "")
}
