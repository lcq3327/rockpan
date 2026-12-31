//go:build !linux && !android

package main

import (
	"errors"
	"os"
)

func runFuseMount(_ DaemonConfig, _ *DAVClient, _ *StageManager, _ <-chan os.Signal) error {
	return errors.New("rockpan-fuse 仅支持 Linux 与 Android 系统")
}
