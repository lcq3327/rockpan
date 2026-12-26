//go:build !windows

package main

func isAutoStartEnabled() bool {
	return false
}

func setAutoStartEnabled(_ bool) error {
	return nil
}
