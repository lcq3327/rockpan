//go:build !windows

package main

import (
	"errors"

	"github.com/lcq3327/rockpan/core/api"
)

func desktopSelfUpdateSupported() bool {
	return false
}

func checkCurrentExeDirWritable() error {
	return nil
}

func applyDesktopSelfUpdate(_, _ string, _ api.SelfUpdateApplyRequest) error {
	return errors.New("便携版应用内自更新仅支持 Windows 桌面端")
}
