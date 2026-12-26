package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/version"
)

type desktopShellState struct {
	MiniMode       bool `json:"mini_mode"`
	MinimizeToTray bool `json:"minimize_to_tray"`
	AutoStart      bool `json:"auto_start"`
	TrayReady      bool `json:"tray_ready"`
}

type trayMountItem struct {
	Letter  string
	Label   string
	Backend string
}

type desktopHostDeps struct {
	Store            *store.Store
	DataDir          string
	ListActiveMounts func() []trayMountItem
}

var (
	desktopHostMu sync.RWMutex
	desktopHost   desktopHostDeps
)

func configureDesktopHost(deps desktopHostDeps) {
	desktopHostMu.Lock()
	desktopHost = deps
	desktopHostMu.Unlock()
}

func currentDesktopHost() desktopHostDeps {
	desktopHostMu.RLock()
	deps := desktopHost
	desktopHostMu.RUnlock()
	return deps
}

func desktopWindowTitle() string {
	ver := strings.TrimSpace(version.Current().Version)
	if ver == "" || strings.EqualFold(ver, "dev") {
		return "RockPan"
	}
	return "RockPan " + ver
}

func formatTrayTooltip(ver string, mountedCount int) string {
	trimmedVer := strings.TrimSpace(ver)
	prefix := "RockPan"
	if trimmedVer != "" && !strings.EqualFold(trimmedVer, "dev") {
		prefix = "RockPan " + trimmedVer
	}
	var tip string
	if mountedCount > 0 {
		tip = fmt.Sprintf("%s — 已挂载 %d 个盘符", prefix, mountedCount)
	} else {
		tip = prefix + " — 统一网盘挂载客户端"
	}
	runes := []rune(tip)
	if len(runes) > 120 {
		return string(runes[:120])
	}
	return tip
}

func formatTrayDriveMenuLabel(item trayMountItem) string {
	letter := strings.TrimSpace(strings.TrimSuffix(item.Letter, `\`))
	if letter != "" && !strings.HasSuffix(letter, ":") {
		letter += ":"
	}
	label := strings.TrimSpace(item.Label)
	if label != "" {
		return fmt.Sprintf("打开盘符 %s (%s)", letter, label)
	}
	return fmt.Sprintf("打开盘符 %s", letter)
}
