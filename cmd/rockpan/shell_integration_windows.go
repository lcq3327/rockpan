//go:build windows

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	shellMenuLabel      = "使用 RockPan 上传"
	shellFileKeyPath    = `Software\Classes\*\shell\RockPanUpload`
	shellDirKeyPath     = `Software\Classes\Directory\shell\RockPanUpload`
)

func matchesShellKey(keyPath, exePath string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, keyPath+`\command`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue("")
	if err != nil {
		return false
	}
	return matchesShellUploadCommand(val, exePath)
}

func isExplorerContextMenuEnabled() bool {
	exePath, err := os.Executable()
	if err != nil || exePath == "" {
		return false
	}
	return matchesShellKey(shellFileKeyPath, exePath) && matchesShellKey(shellDirKeyPath, exePath)
}

func writeShellUploadKey(keyPath, exePath string) error {
	cmd := formatShellUploadCommand(exePath)
	if cmd == "" {
		return errors.New("无法解析当前可执行文件路径")
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	if err := k.SetStringValue("", shellMenuLabel); err != nil {
		_ = k.Close()
		return err
	}
	if err := k.SetStringValue("Icon", exePath+",0"); err != nil {
		_ = k.Close()
		return err
	}
	_ = k.Close()

	ck, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath+`\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer ck.Close()
	return ck.SetStringValue("", cmd)
}

func removeShellUploadKey(keyPath string) error {
	if err := registry.DeleteKey(registry.CURRENT_USER, keyPath+`\command`); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, keyPath); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

func setExplorerContextMenuEnabled(enable bool) error {
	if enable {
		exePath, err := os.Executable()
		if err != nil {
			return err
		}
		if err := writeShellUploadKey(shellFileKeyPath, exePath); err != nil {
			return err
		}
		return writeShellUploadKey(shellDirKeyPath, exePath)
	}
	err1 := removeShellUploadKey(shellFileKeyPath)
	err2 := removeShellUploadKey(shellDirKeyPath)
	if err1 != nil {
		return err1
	}
	return err2
}
