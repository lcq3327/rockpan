//go:build !cgo

package main

import androidplat "github.com/lcq3327/rockpan/core/platform/android"

func invokeStartForTest(cfgJSON string) string {
	return androidplat.ProcessStartJSON(cfgJSON)
}

func invokeCallForTest(reqJSON string) string {
	return androidplat.ProcessCallJSON(reqJSON)
}

func invokeStopForTest() string {
	return androidplat.ProcessStopJSON()
}

func main() {}
