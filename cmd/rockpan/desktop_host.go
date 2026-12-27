package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/version"
)

type desktopShellState struct {
	MiniMode            bool `json:"mini_mode"`
	MinimizeToTray      bool `json:"minimize_to_tray"`
	AutoStart           bool `json:"auto_start"`
	AlwaysOnTop         bool `json:"always_on_top"`
	ExplorerContextMenu bool `json:"explorer_context_menu"`
	TrayReady           bool `json:"tray_ready"`
}

type trayMountItem struct {
	Letter  string
	Label   string
	Backend string
}

type trayTransferStats struct {
	ActiveCount int
	DownloadBPS int64
	UploadBPS   int64
}

type desktopHostDeps struct {
	Store            *store.Store
	DataDir          string
	ListActiveMounts func() []trayMountItem
	GetTransferStats func() trayTransferStats
	MountAll         func() (succeeded, failed int)
	UnmountAll       func() int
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

func formatCompactRate(bps int64) string {
	if bps <= 0 {
		return "0 B/s"
	}
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	idx := 0
	val := float64(bps)
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if idx <= 1 {
		return fmt.Sprintf("%.0f %s", val, units[idx])
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

func formatTrayTooltipWithStats(ver string, mountedCount int, stats trayTransferStats) string {
	trimmedVer := strings.TrimSpace(ver)
	prefix := "RockPan"
	if trimmedVer != "" && !strings.EqualFold(trimmedVer, "dev") {
		prefix = "RockPan " + trimmedVer
	}
	var tip string
	hasXfer := stats.ActiveCount > 0 || stats.DownloadBPS > 0 || stats.UploadBPS > 0
	if hasXfer {
		tip = fmt.Sprintf(
			"%s — %d 盘 · 传输(%d) ↓%s ↑%s",
			prefix,
			mountedCount,
			stats.ActiveCount,
			formatCompactRate(stats.DownloadBPS),
			formatCompactRate(stats.UploadBPS),
		)
	} else if mountedCount > 0 {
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

func formatTrayTooltip(ver string, mountedCount int) string {
	return formatTrayTooltipWithStats(ver, mountedCount, trayTransferStats{})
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
