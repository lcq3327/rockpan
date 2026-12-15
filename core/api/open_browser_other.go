//go:build !windows

package api

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"
)

func defaultOpenBrowser(targetURL string) error {
	clean := strings.TrimSpace(targetURL)
	if !strings.HasPrefix(clean, "https://") {
		return errors.New("仅允许在系统浏览器打开 https:// 认证链接")
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", clean).Start()
	case "linux", "android":
		return exec.Command("xdg-open", clean).Start()
	default:
		return errors.New("unsupported platform browser launcher")
	}
}
