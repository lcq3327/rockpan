//go:build !windows

package main

import "errors"

func runLoginHelperWindow() error {
	return errors.New("login-helper webview window is only supported on Windows desktop builds")
}
