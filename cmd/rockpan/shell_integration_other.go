//go:build !windows

package main

func isExplorerContextMenuEnabled() bool {
	return false
}

func setExplorerContextMenuEnabled(_ bool) error {
	return nil
}
