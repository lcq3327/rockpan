//go:build windows

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	autoStartRegKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartRegValueName = "RockPan"
)

func isAutoStartEnabled() bool {
	exePath, err := os.Executable()
	if err != nil || exePath == "" {
		return false
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, autoStartRegKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()

	val, _, err := k.GetStringValue(autoStartRegValueName)
	if err != nil {
		return false
	}
	return matchesAutoStartCommand(val, exePath)
}

func setAutoStartEnabled(enable bool) error {
	if enable {
		exePath, err := os.Executable()
		if err != nil {
			return err
		}
		cmd := formatAutoStartCommand(exePath)
		if cmd == "" {
			return errors.New("无法解析当前可执行文件路径")
		}
		k, _, err := registry.CreateKey(registry.CURRENT_USER, autoStartRegKeyPath, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		return k.SetStringValue(autoStartRegValueName, cmd)
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, autoStartRegKeyPath, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(autoStartRegValueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
