//go:build cgo

// Package main 提供 Android 端 -buildmode=c-shared 动态库导出入口（librockpan.so），
// 通过紧凑 JSON 协议向 Kotlin JNI 与 DocumentsProvider 暴露完整 Go 核心能力，不重复编写业务逻辑。
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"unsafe"

	androidplat "github.com/lcq3327/rockpan/core/platform/android"
)

//export RockPanStart
func RockPanStart(cfgJSON *C.char) *C.char {
	var in string
	if cfgJSON != nil {
		in = C.GoString(cfgJSON)
	}
	return C.CString(androidplat.ProcessStartJSON(in))
}

//export RockPanCall
func RockPanCall(reqJSON *C.char) *C.char {
	var in string
	if reqJSON != nil {
		in = C.GoString(reqJSON)
	}
	return C.CString(androidplat.ProcessCallJSON(in))
}

//export RockPanStop
func RockPanStop() *C.char {
	return C.CString(androidplat.ProcessStopJSON())
}

//export RockPanFreeString
func RockPanFreeString(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}

func invokeStartForTest(cfgJSON string) string {
	cIn := C.CString(cfgJSON)
	defer C.free(unsafe.Pointer(cIn))
	cOut := RockPanStart(cIn)
	defer RockPanFreeString(cOut)
	return C.GoString(cOut)
}

func invokeCallForTest(reqJSON string) string {
	cIn := C.CString(reqJSON)
	defer C.free(unsafe.Pointer(cIn))
	cOut := RockPanCall(cIn)
	defer RockPanFreeString(cOut)
	return C.GoString(cOut)
}

func invokeStopForTest() string {
	cOut := RockPanStop()
	defer RockPanFreeString(cOut)
	return C.GoString(cOut)
}

func main() {}
