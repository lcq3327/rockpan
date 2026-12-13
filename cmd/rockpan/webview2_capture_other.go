//go:build !windows

package main

import (
	"errors"

	"github.com/lcq3327/rockpan/core/api"
)

func runNativeWebView2Capture(_ api.LoginHelperSpec) error {
	return errors.New("native WebView2 COM capture is only supported on Windows desktop builds")
}
